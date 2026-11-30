package mcp

import (
	"context"
	"encoding/json"
	"sync"
)

// notifications/cancelled ends the wait or the work of a request in flight.
// What the request already started goes on: a run workflow_run triggered keeps
// running (workflow_cancel stops one).

const cancelledMethod = "notifications/cancelled"

// inflight is the cancel funcs of the tool calls being served, by request id.
type inflight struct {
	mu    sync.Mutex
	calls map[string]context.CancelFunc
}

// start registers request id and returns the context its handler runs in, and
// done, which says whether the client cancelled it meanwhile.
func (f *inflight) start(ctx context.Context, id json.RawMessage) (context.Context, func() (cancelled bool)) {
	ctx, cancel := context.WithCancel(ctx)
	key := string(id)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[string]context.CancelFunc{}
	}
	f.calls[key] = cancel
	return ctx, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		_, pending := f.calls[key]
		delete(f.calls, key)
		cancel()
		return !pending
	}
}

// cancel ends the request a notifications/cancelled names, if it is in flight.
func (f *inflight) cancel(params json.RawMessage) {
	var p struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if cancel := f.calls[string(p.RequestID)]; cancel != nil {
		delete(f.calls, string(p.RequestID))
		cancel()
	}
}

// admit is what the read loop does with a line before it hands it to a
// goroutine, in the order lines arrive: it applies a cancellation, and gives a
// tool call a context a later cancellation can end. handled says nothing is
// left to dispatch; done is nil for a line that cannot be cancelled.
func (f *inflight) admit(ctx context.Context, line []byte) (lineCtx context.Context, done func() bool, handled bool) {
	var req rpcRequest
	if json.Unmarshal(line, &req) != nil {
		return ctx, nil, false
	}
	switch {
	case req.Method == cancelledMethod && !hasRequestID(req):
		f.cancel(req.Params)
		return ctx, nil, true
	case req.Method == "tools/call" && hasRequestID(req):
		lineCtx, done = f.start(ctx, req.ID)
		return lineCtx, done, false
	}
	return ctx, nil, false
}
