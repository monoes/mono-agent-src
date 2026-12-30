package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"sync"
)

// MarshalJSON writes an image block as MCP defines it, and a text block as
// before (its text is there even when empty).
func (c toolContent) MarshalJSON() ([]byte, error) {
	if c.Type == "image" {
		return json.Marshal(struct {
			Type     string `json:"type"`
			Data     string `json:"data"`
			MimeType string `json:"mimeType"`
		}{c.Type, c.Data, c.MimeType})
	}
	return json.Marshal(struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}{c.Type, c.Text})
}

// imageSink collects the image blocks a tool adds to its result.
type imageSink struct {
	mu     sync.Mutex
	blocks []toolContent
}

type imageSinkKey struct{}

func withImageSink(ctx context.Context) (context.Context, *imageSink) {
	s := &imageSink{}
	return context.WithValue(ctx, imageSinkKey{}, s), s
}

// addImage attaches a PNG to the current call's result.
func addImage(ctx context.Context, png []byte) {
	if s, ok := ctx.Value(imageSinkKey{}).(*imageSink); ok {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.blocks = append(s.blocks, toolContent{Type: "image", Data: base64.StdEncoding.EncodeToString(png), MimeType: "image/png"})
	}
}
