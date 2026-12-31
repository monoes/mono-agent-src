package vmbox

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"
)

const (
	maxConns    = 64
	dialTimeout = 15 * time.Second
	tunnelLife  = time.Hour
)

// Proxy is the only way out of the VM: HTTP on port 80 and CONNECT to port 443,
// for listed domains that resolve to public addresses only. It dials the very
// address it checked, so a second DNS answer changes nothing. It does not look
// inside TLS.
type Proxy struct {
	Allow Allow
	// Clients is the VM network; other peers are refused.
	Clients netip.Prefix
	// Resolve and Dial replace the system's in tests.
	Resolve func(ctx context.Context, host string) ([]netip.Addr, error)
	Dial    func(ctx context.Context, network, address string) (net.Conn, error)

	once      sync.Once
	slots     chan struct{}
	transport *http.Transport
}

func (p *Proxy) init() {
	p.slots = make(chan struct{}, maxConns)
	// No Proxy field: the host's environment never redirects guest traffic.
	p.transport = &http.Transport{
		DialContext:           func(ctx context.Context, _, address string) (net.Conn, error) { return p.dial(ctx, address) },
		DisableKeepAlives:     true,
		ResponseHeaderTimeout: time.Minute,
	}
}

// dial refuses unless the host is listed and every address it resolves to is
// public, then connects to a checked address.
func (p *Proxy) dial(ctx context.Context, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || !p.Allow.Match(host) {
		return nil, errBlocked
	}
	resolve := p.Resolve
	if resolve == nil {
		resolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	addrs, err := resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	own := ownAddrs()
	for _, a := range addrs {
		if !Public(a) || own[a.Unmap()] {
			return nil, errBlocked
		}
	}
	dial := p.Dial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	err = errBlocked
	for _, a := range addrs {
		var c net.Conn
		if c, err = dial(ctx, "tcp", net.JoinHostPort(a.Unmap().String(), port)); err == nil {
			return c, nil
		}
	}
	return nil, err
}

// ownAddrs are this machine's addresses: a public one is still the host.
func ownAddrs() map[netip.Addr]bool {
	out := map[netip.Addr]bool{}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok {
				out[ip.Unmap()] = true
			}
		}
	}
	return out
}

func refuse(w http.ResponseWriter) {
	http.Error(w, "blocked by the desktop VM's egress rules", http.StatusForbidden)
}

// ServeHTTP implements http.Handler.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.once.Do(p.init)
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !p.Clients.Contains(peer.Addr().Unmap()) {
		refuse(w)
		return
	}
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	default:
		http.Error(w, "too many connections", http.StatusServiceUnavailable)
		return
	}
	if r.Method == http.MethodConnect {
		p.connect(w, r)
		return
	}
	p.forward(w, r)
}

func (p *Proxy) forward(w http.ResponseWriter, r *http.Request) {
	port := r.URL.Port()
	if r.URL.Scheme != "http" || r.URL.User != nil || (port != "" && port != "80") || !p.Allow.Match(r.URL.Hostname()) {
		refuse(w)
		return
	}
	out := r.Clone(r.Context())
	// The Host header follows the URL that was checked.
	out.RequestURI, out.Host = "", r.URL.Host
	if port == "" {
		out.URL.Host = net.JoinHostPort(r.URL.Hostname(), "80")
	}
	for _, h := range []string{"Proxy-Authorization", "Proxy-Connection", "Connection", "Keep-Alive", "Te", "Trailer", "Upgrade"} {
		out.Header.Del(h)
	}
	res, err := p.transport.RoundTrip(out)
	if err != nil {
		refuse(w)
		return
	}
	defer res.Body.Close()
	for k, v := range res.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(res.StatusCode)
	_, _ = io.Copy(w, res.Body)
}

func (p *Proxy) connect(w http.ResponseWriter, r *http.Request) {
	if _, port, err := net.SplitHostPort(r.Host); err != nil || port != "443" {
		refuse(w)
		return
	}
	up, err := p.dial(r.Context(), r.Host)
	if err != nil {
		refuse(w)
		return
	}
	defer up.Close()
	hj, ok := w.(http.Hijacker)
	if !ok {
		refuse(w)
		return
	}
	down, buf, err := hj.Hijack()
	if err != nil {
		return
	}
	defer down.Close()
	deadline := time.Now().Add(tunnelLife)
	_ = up.SetDeadline(deadline)
	_ = down.SetDeadline(deadline)
	if _, err := io.WriteString(down, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(up, buf); done <- struct{}{} }()
	go func() { _, _ = io.Copy(down, up); done <- struct{}{} }()
	<-done
}
