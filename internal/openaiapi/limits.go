package openaiapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"sync"
	"time"
)

// limiter caps the number of turns running at once: every turn starts a
// monomind process and an agent CLI, so an unbounded gateway would exhaust
// the machine. Each running turn holds one numbered slot, and the number
// names the folder it works in.
type limiter struct {
	free chan int

	mu       sync.Mutex
	clearing int // slots of answered turns whose process is not gone yet
	waiting  int // requests waiting for one of those
}

func newLimiter(n int) *limiter {
	if n < 1 {
		n = 1
	}
	l := &limiter{free: make(chan int, n)}
	for i := range n {
		l.free <- i
	}
	return l
}

// tryAcquire takes a slot without waiting and returns its number, from 0 up
// to the limit minus one. release frees the slot and is safe to call more
// than once.
func (l *limiter) tryAcquire() (slot int, release func(), ok bool) {
	select {
	case slot = <-l.free:
		return slot, l.releaser(slot), true
	default:
		return 0, nil, false
	}
}

func (l *limiter) releaser(slot int) func() {
	return sync.OnceFunc(func() { l.free <- slot })
}

// slotLease is a slot held by more than one owner: the request that took it and,
// for a turn answered before its process was gone, that process. The slot is
// free when all of them have let go.
type slotLease struct {
	l       *limiter
	slot    int
	release func()

	mu       sync.Mutex
	holds    int
	clearing bool
}

// acquire is tryAcquire for a request, except that it does not refuse a caller
// for a slot that is only being cleared away: a turn that has been answered holds
// its slot until its process is gone, and a client that sends its next request at
// once would otherwise be told the server is busy. Such a caller waits, at most
// wait and no longer than ctx, and only one for each of those slots. done lets go
// of the request's hold and is safe to call more than once.
func (l *limiter) acquire(ctx context.Context, wait time.Duration) (lease *slotLease, done func(), ok bool) {
	slot, release, ok := l.tryAcquire()
	if !ok {
		if slot, release, ok = l.await(ctx, wait); !ok {
			return nil, nil, false
		}
	}
	lease = &slotLease{l: l, slot: slot, release: release, holds: 1}
	return lease, sync.OnceFunc(lease.drop), true
}

// await is the wait of acquire.
func (l *limiter) await(ctx context.Context, wait time.Duration) (int, func(), bool) {
	l.mu.Lock()
	if l.clearing <= l.waiting {
		l.mu.Unlock()
		return l.tryAcquire() // one may have been freed since the first look
	}
	l.waiting++
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		l.waiting--
		l.mu.Unlock()
	}()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case slot := <-l.free:
		return slot, l.releaser(slot), true
	case <-ctx.Done():
	case <-timer.C:
	}
	return 0, nil, false
}

// hold adds an owner and returns the function that lets go of it.
func (s *slotLease) hold() (drop func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.holds++
	return sync.OnceFunc(s.drop)
}

// answered records that the request has its answer and that the slot is now only
// being cleared away.
func (s *slotLease) answered() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clearing = true
	s.l.mu.Lock()
	s.l.clearing++
	s.l.mu.Unlock()
}

func (s *slotLease) drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.holds--; s.holds > 0 {
		return
	}
	s.release() // before the count falls, so that await never misses the freed slot
	if s.clearing {
		s.l.mu.Lock()
		s.l.clearing--
		s.l.mu.Unlock()
	}
}

// countingReadCloser counts bytes read from an underlying ReadCloser.
type countingReadCloser struct {
	io.ReadCloser
	n int64
}

func (c *countingReadCloser) Read(p []byte) (int, error) {
	n, err := c.ReadCloser.Read(p)
	c.n += int64(n)
	return n, err
}

// decodeBody reads the request's JSON body into dst, refusing more than
// limit bytes.
func decodeBody(w http.ResponseWriter, r *http.Request, limit int64, dst any) *apiError {
	return decodeBodyWith(w, r, limit, dst, nil)
}

// decodeBodyWith is decodeBody that answers a field of the wrong JSON type through
// typeError (the field's name and the Go type it wanted) instead of "not valid
// JSON". nil keeps decodeBody's answer. A body that is not an object at all has no
// field to name and stays "not valid JSON".
func decodeBodyWith(w http.ResponseWriter, r *http.Request, limit int64, dst any, typeError func(field string, want reflect.Type) *apiError) *apiError {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		var tooBig *http.MaxBytesError
		var wrongType *json.UnmarshalTypeError
		switch {
		case errors.As(err, &tooBig):
			return errTooLarge(limit)
		case errors.Is(err, io.EOF):
			return errInvalid("invalid_json", "", "the request body is empty")
		case typeError != nil && errors.As(err, &wrongType) && wrongType.Field != "":
			return typeError(wrongType.Field, wrongType.Type)
		}
		return errInvalid("invalid_json", "", "the request body is not valid JSON")
	}
	// net/http notices that a client has gone only once the body has been read to
	// its end, and a decoder stops at the closing brace: the end of a chunked body
	// comes after it. Without this a client that leaves while its turn runs goes
	// unnoticed, and the turn runs for nobody until its timeout. What the limit
	// allows is read and dropped.
	_, _ = io.Copy(io.Discard, r.Body)
	return nil
}

// extendWriteDeadline lifts the server-wide write timeout for this response:
// a turn, or a stream, can run for minutes. Writers that don't support
// deadlines (httptest recorders) are left alone.
func extendWriteDeadline(w http.ResponseWriter, d time.Duration) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d))
}
