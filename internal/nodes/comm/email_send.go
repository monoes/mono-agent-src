package comm

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/monoes/mono-agent/internal/apipkg"
	"github.com/monoes/mono-agent/internal/fsconfine"
	"github.com/monoes/mono-agent/internal/workflow"
)

// EmailSendNode sends an email via SMTP with optional attachments.
// Type: "comm.email_send"
//
// Config fields:
//
//	"smtp_host"  (string, required): SMTP server hostname
//	"smtp_port"  (int, default 587): SMTP server port
//	"username"   (string): SMTP auth username
//	"password"   (string): SMTP auth password
//	"from"       (string, required): sender address
//	"to"         (string or []string, required): recipient(s); a string may
//	             be comma/semicolon-separated for multiple addresses
//	"cc"         (string or []string): CC recipients
//	"bcc"        (string or []string): BCC recipients
//	"subject"    (string, required): email subject
//	"body"       (string, required): email body
//	"body_type"  (string): "text" (default) or "html"
//	"attachments" ([]string): file paths to attach
//	"in_reply_to" (string): original message's Message-ID header (from
//	              comm.email_read), to thread this as a reply instead of a
//	              new message; auto-prefixes subject with "Re: "
//	"references" (string): thread's References header chain; defaults to
//	              in_reply_to when omitted
type EmailSendNode struct{}

func (n *EmailSendNode) Type() string { return "comm.email_send" }

// CredentialDestinationKeys: the relay the connection's password goes to
// (workflow.CheckCredentialDestinations).
func (n *EmailSendNode) CredentialDestinationKeys() [][]string {
	return [][]string{{"smtp_host"}, {"smtp_port"}}
}

func (n *EmailSendNode) Execute(ctx context.Context, input workflow.NodeInput, config map[string]interface{}) ([]workflow.NodeOutput, error) {
	if extensionOwns("comm.email_send", config) {
		return apipkg.ExecuteExtension(ctx, "comm.email_send", input, config)
	}
	smtpHost, _ := config["smtp_host"].(string)
	if smtpHost == "" {
		return nil, fmt.Errorf("comm.email_send: smtp_host is required")
	}

	smtpPort := 587
	if p, ok := config["smtp_port"]; ok {
		switch v := p.(type) {
		case int:
			smtpPort = v
		case float64:
			smtpPort = int(v)
		}
	}

	username, _ := config["username"].(string)
	password, _ := config["password"].(string)
	from, _ := config["from"].(string)
	if from == "" {
		return nil, fmt.Errorf("comm.email_send: from is required")
	}

	toAddrs := toStringSlice(config["to"])
	if len(toAddrs) == 0 {
		return nil, fmt.Errorf("comm.email_send: to is required")
	}

	ccAddrs := toStringSlice(config["cc"])
	bccAddrs := toStringSlice(config["bcc"])

	subject, _ := config["subject"].(string)
	if subject == "" {
		return nil, fmt.Errorf("comm.email_send: subject is required")
	}

	body, _ := config["body"].(string)
	if body == "" {
		return nil, fmt.Errorf("comm.email_send: body is required")
	}

	bodyType := "text"
	if bt, ok := config["body_type"].(string); ok && bt != "" {
		bodyType = bt
	} else if html, ok := config["html"].(bool); ok && html {
		bodyType = "html"
	}

	var attachmentPaths []string
	if ap, ok := config["attachments"]; ok {
		switch v := ap.(type) {
		case []string:
			attachmentPaths = v
		case []interface{}:
			for _, a := range v {
				if s, ok := a.(string); ok {
					attachmentPaths = append(attachmentPaths, s)
				}
			}
		}
	}
	// C-46: attachments are local files sent away; confine them to the org
	// workdir when a role's grant started this run.
	attachmentPaths, err := fsconfine.Paths(ctx, attachmentPaths)
	if err != nil {
		return nil, fmt.Errorf("comm.email_send: attachments: %w", err)
	}

	// Optional threading: pass the original message's Message-ID header (get
	// it from comm.email_read) as in_reply_to to make this a reply on the
	// same thread instead of a disconnected new message.
	inReplyTo, _ := config["in_reply_to"].(string)
	references, _ := config["references"].(string)
	if references == "" {
		references = inReplyTo
	}
	if inReplyTo != "" {
		subject = prefixReplySubject(subject)
	}

	// Build all recipients for the SMTP envelope.
	allRecipients := make([]string, 0, len(toAddrs)+len(ccAddrs)+len(bccAddrs))
	allRecipients = append(allRecipients, toAddrs...)
	allRecipients = append(allRecipients, ccAddrs...)
	allRecipients = append(allRecipients, bccAddrs...)

	// Build message.
	msgBytes, err := buildMIMEMessage(from, toAddrs, ccAddrs, subject, body, bodyType, attachmentPaths, inReplyTo, references)
	if err != nil {
		return nil, fmt.Errorf("comm.email_send: build message: %w", err)
	}

	var auth smtp.Auth
	if username != "" {
		auth = smtp.PlainAuth("", username, password, smtpHost)
	}

	if err := sendMailContext(ctx, smtpHost, smtpPort, auth, from, allRecipients, msgBytes); err != nil {
		return nil, fmt.Errorf("comm.email_send: send: %w", err)
	}

	result := workflow.NewItem(map[string]interface{}{
		"sent": true,
		"to":   toStringInterfaceSlice(toAddrs),
	})
	return []workflow.NodeOutput{{Handle: "main", Items: []workflow.Item{result}}}, nil
}

const smtpDefaultTimeout = 60 * time.Second

// ctxRoundTripper attaches a context to every outgoing HTTP request made by
// libraries (like go-telegram-bot-api) that do not take a context parameter.
type ctxRoundTripper struct {
	ctx  context.Context
	base http.RoundTripper
}

func (t *ctxRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(req.Clone(t.ctx))
}

// sendMailContext sends msg over SMTP while honoring ctx cancellation and a
// per-send deadline. Port 465 uses implicit TLS; other ports upgrade via
// STARTTLS when advertised by the server.
func sendMailContext(ctx context.Context, host string, port int, auth smtp.Auth, from string, to []string, msg []byte) error {
	sendCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		sendCtx, cancel = context.WithTimeout(ctx, smtpDefaultTimeout)
		defer cancel()
	}

	addr := net.JoinHostPort(host, strconv.Itoa(port))
	dialer := &net.Dialer{Timeout: 30 * time.Second}
	conn, err := dialer.DialContext(sendCtx, "tcp", addr)
	if err != nil {
		return err
	}
	if deadline, ok := sendCtx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	done := make(chan struct{})
	go func() {
		select {
		case <-sendCtx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()
	defer func() {
		close(done)
		_ = conn.Close()
	}()

	tlsCfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if port == 465 {
		tlsConn := tls.Client(conn, tlsCfg)
		if err := tlsConn.HandshakeContext(sendCtx); err != nil {
			if sendCtx.Err() != nil {
				return sendCtx.Err()
			}
			return err
		}
		conn = tlsConn
	}

	c, err := smtp.NewClient(conn, host)
	if err != nil {
		if sendCtx.Err() != nil {
			return sendCtx.Err()
		}
		return err
	}
	defer c.Close()

	if port != 465 {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(tlsCfg); err != nil {
				return err
			}
		}
	}
	if auth != nil {
		if ok, _ := c.Extension("AUTH"); ok {
			if err := c.Auth(auth); err != nil {
				return err
			}
		}
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	for _, rcpt := range to {
		if err := c.Rcpt(rcpt); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

// MIMEOptions describes an outgoing email message built by BuildMIMEMessage.
type MIMEOptions struct {
	From                    string
	To                      string
	Cc                      string
	Bcc                     string
	Subject                 string
	Body                    string
	BodyType                string
	Attachments             []string
	InReplyTo               string
	References              string
	IncludeDateAndMessageID bool
}

// BuildMIMEMessage constructs an RFC 2822 / MIME email message with RFC 2047
// Q-encoded non-ASCII headers, quoted-printable UTF-8 body, optional
// Date/Message-ID headers (for SMTP), and optional base64 attachments.
func BuildMIMEMessage(opts MIMEOptions) ([]byte, error) {
	var buf bytes.Buffer

	if opts.From != "" {
		buf.WriteString("From: " + formatAddressHeader(opts.From) + "\r\n")
	}
	if opts.To != "" {
		buf.WriteString("To: " + formatAddressHeader(opts.To) + "\r\n")
	}
	if opts.Cc != "" {
		buf.WriteString("Cc: " + formatAddressHeader(opts.Cc) + "\r\n")
	}
	if opts.Bcc != "" {
		buf.WriteString("Bcc: " + formatAddressHeader(opts.Bcc) + "\r\n")
	}
	if opts.Subject != "" || opts.IncludeDateAndMessageID {
		buf.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", sanitizeHeader(opts.Subject)) + "\r\n")
	}
	if opts.IncludeDateAndMessageID {
		buf.WriteString("Date: " + time.Now().UTC().Format(time.RFC1123Z) + "\r\n")
		buf.WriteString("Message-ID: " + generateMessageID(opts.From) + "\r\n")
	}
	if opts.InReplyTo != "" {
		buf.WriteString("In-Reply-To: " + sanitizeHeader(opts.InReplyTo) + "\r\n")
	}
	if opts.References != "" {
		buf.WriteString("References: " + sanitizeHeader(opts.References) + "\r\n")
	}
	buf.WriteString("MIME-Version: 1.0\r\n")

	contentType := "text/plain"
	if opts.BodyType == "html" {
		contentType = "text/html"
	}

	if len(opts.Attachments) == 0 {
		buf.WriteString("Content-Type: " + contentType + "; charset=\"UTF-8\"\r\n")
		buf.WriteString("Content-Transfer-Encoding: quoted-printable\r\n")
		buf.WriteString("\r\n")
		qw := quotedprintable.NewWriter(&buf)
		if _, err := qw.Write([]byte(opts.Body)); err != nil {
			return nil, err
		}
		if err := qw.Close(); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}

	// Multipart message with attachments.
	mw := multipart.NewWriter(&buf)
	buf.WriteString("Content-Type: multipart/mixed; boundary=\"" + mw.Boundary() + "\"\r\n")
	buf.WriteString("\r\n")

	bh := textproto.MIMEHeader{}
	bh.Set("Content-Type", contentType+`; charset="UTF-8"`)
	bh.Set("Content-Transfer-Encoding", "quoted-printable")
	bw, err := mw.CreatePart(bh)
	if err != nil {
		return nil, err
	}
	qw := quotedprintable.NewWriter(bw)
	if _, err := qw.Write([]byte(opts.Body)); err != nil {
		return nil, err
	}
	if err := qw.Close(); err != nil {
		return nil, err
	}

	for _, path := range opts.Attachments {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read attachment %q: %w", path, err)
		}
		ah := textproto.MIMEHeader{}
		ah.Set("Content-Type", "application/octet-stream")
		ah.Set("Content-Transfer-Encoding", "base64")
		ah.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(path)))
		aw, err := mw.CreatePart(ah)
		if err != nil {
			return nil, err
		}
		encoded := base64.StdEncoding.EncodeToString(data)
		for i := 0; i < len(encoded); i += 76 {
			end := i + 76
			if end > len(encoded) {
				end = len(encoded)
			}
			if _, err := aw.Write([]byte(encoded[i:end] + "\r\n")); err != nil {
				return nil, err
			}
		}
	}

	if err := mw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func hasNonASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return true
		}
	}
	return false
}

// formatAddressHeader strips CR/LF and RFC 2047-encodes non-ASCII display names.
func formatAddressHeader(raw string) string {
	clean := sanitizeHeader(raw)
	if !hasNonASCII(clean) {
		return clean
	}
	if list, err := mail.ParseAddressList(clean); err == nil && len(list) > 0 {
		parts := make([]string, len(list))
		for i, a := range list {
			parts[i] = a.String()
		}
		return strings.Join(parts, ", ")
	}
	return mime.QEncoding.Encode("utf-8", clean)
}

func generateMessageID(from string) string {
	domain := "localhost"
	if a, err := mail.ParseAddress(sanitizeHeader(from)); err == nil {
		if at := strings.LastIndex(a.Address, "@"); at >= 0 && at+1 < len(a.Address) {
			domain = a.Address[at+1:]
		}
	} else if at := strings.LastIndex(from, "@"); at >= 0 && at+1 < len(from) {
		d := strings.Trim(sanitizeHeader(from[at+1:]), " <>\"'")
		if d != "" {
			domain = d
		}
	}
	return fmt.Sprintf("<%s@%s>", uuid.New().String(), domain)
}

// buildMIMEMessage constructs a MIME email message with optional HTML body
// and file attachments for SMTP delivery.
func buildMIMEMessage(from string, to, cc []string, subject, body, bodyType string, attachments []string, inReplyTo, references string) ([]byte, error) {
	return BuildMIMEMessage(MIMEOptions{
		From:                    from,
		To:                      strings.Join(to, ", "),
		Cc:                      strings.Join(cc, ", "),
		Subject:                 subject,
		Body:                    body,
		BodyType:                bodyType,
		Attachments:             attachments,
		InReplyTo:               inReplyTo,
		References:              references,
		IncludeDateAndMessageID: true,
	})
}

// sanitizeHeader strips CR and LF characters so untrusted values cannot inject
// additional SMTP headers or a second message body.
func sanitizeHeader(s string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(s)
}

// toStringSlice coerces a config value (string or []string or []interface{})
// to []string. A string is split on commas/semicolons so
// "a@x.com,b@x.com" becomes two recipients instead of one malformed
// envelope address.
func toStringSlice(v interface{}) []string {
	if v == nil {
		return nil
	}
	switch val := v.(type) {
	case string:
		return splitAddressList(val)
	case []string:
		out := make([]string, 0, len(val))
		for _, s := range val {
			out = append(out, splitAddressList(s)...)
		}
		return out
	case []interface{}:
		out := make([]string, 0, len(val))
		for _, item := range val {
			if s, ok := item.(string); ok {
				out = append(out, splitAddressList(s)...)
			}
		}
		return out
	}
	return nil
}

// splitAddressList splits a comma/semicolon-separated address string into
// trimmed, non-empty addresses. A single address with no separators works
// too — it comes back as a one-element slice.
func splitAddressList(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' })
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		addr := strings.TrimSpace(p)
		if addr != "" {
			out = append(out, addr)
		}
	}
	return out
}

// prefixReplySubject adds a "Re: " prefix unless the subject already has one,
// mirroring standard mail client behavior for replies.
func prefixReplySubject(subject string) string {
	if subject == "" || strings.HasPrefix(strings.ToLower(subject), "re:") {
		return subject
	}
	return "Re: " + subject
}

func toStringInterfaceSlice(ss []string) []interface{} {
	out := make([]interface{}, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}
