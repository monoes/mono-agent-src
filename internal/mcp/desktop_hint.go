package mcp

import (
	"context"
	"encoding/json"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

// hintDesktop wraps the browser tools: a technical failure (never a refusal)
// says that desktop control may get past it.
func hintDesktop(tools []tool) []tool {
	for i := range tools {
		h := tools[i].handler
		tools[i].handler = func(ctx context.Context, s *Server, args json.RawMessage) (interface{}, error) {
			res, err := h(ctx, s, args)
			return res, desktopctl.WithHint(err)
		}
	}
	return tools
}
