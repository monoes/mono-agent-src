package openaiapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestLimiterAllowsAtMostNConcurrentTurns(t *testing.T) {
	l := newLimiter(2)
	_, r1, ok1 := l.tryAcquire()
	_, r2, ok2 := l.tryAcquire()
	if !ok1 || !ok2 {
		t.Fatal("the first two acquisitions must succeed")
	}
	if _, _, ok := l.tryAcquire(); ok {
		t.Fatal("a third concurrent turn must be refused")
	}
	r1()
	r1() // releasing twice must not free a second slot
	if _, _, ok := l.tryAcquire(); !ok {
		t.Fatal("a released slot must be reusable")
	}
	if _, _, ok := l.tryAcquire(); ok {
		t.Fatal("a double release freed an extra slot")
	}
	r2()
}

func TestLimiterHandsOutDistinctSlotNumbersAndReusesTheFreedOne(t *testing.T) {
	l := newLimiter(3)
	release := map[int]func(){}
	for range 3 {
		slot, rel, ok := l.tryAcquire()
		if !ok || slot < 0 || slot > 2 || release[slot] != nil {
			t.Fatalf("slot %d (ok=%v): slots must be distinct numbers below the limit", slot, ok)
		}
		release[slot] = rel
	}
	release[1]()
	if slot, _, ok := l.tryAcquire(); !ok || slot != 1 {
		t.Fatalf("the freed slot must be the next one handed out: got %d (ok=%v)", slot, ok)
	}
}

func TestLimiterNeverHasFewerThanOneSlot(t *testing.T) {
	if _, _, ok := newLimiter(0).tryAcquire(); !ok {
		t.Fatal("a limiter built with 0 must still allow one turn")
	}
}

func TestDecodeBody(t *testing.T) {
	decode := func(body string, limit int64) (*apiError, map[string]any) {
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
		var dst map[string]any
		e := decodeBody(httptest.NewRecorder(), req, limit, &dst)
		return e, dst
	}

	if e, dst := decode(`{"a":1}`, 100); e != nil || dst["a"] != float64(1) {
		t.Fatalf("a valid body: %+v, %v", e, dst)
	}
	if e, _ := decode(`{"a":"`+strings.Repeat("x", 200)+`"}`, 50); e == nil || e.Status != http.StatusRequestEntityTooLarge || e.Code != "request_too_large" {
		t.Fatalf("an oversized body: %+v", e)
	}
	if e, _ := decode(`{not json`, 100); e == nil || e.Status != http.StatusBadRequest || e.Code != "invalid_json" {
		t.Fatalf("malformed JSON: %+v", e)
	}
	if e, _ := decode(``, 100); e == nil || e.Status != http.StatusBadRequest {
		t.Fatalf("an empty body: %+v", e)
	}
}

// Only a slot that is being cleared away is waited for, by one request each.
func TestLimiterAcquireWaitsOnlyForASlotBeingClearedAway(t *testing.T) {
	ctx := context.Background()
	l := newLimiter(1)
	lease, done, ok := l.acquire(ctx, time.Minute)
	if !ok {
		t.Fatal("a free slot must be taken")
	}
	if _, _, ok := l.acquire(ctx, time.Minute); ok {
		t.Fatal("a running turn's slot must be refused at once")
	}
	drop := lease.hold()
	lease.answered()
	done()
	done() // letting go twice must not drop the process's hold
	if _, _, ok := l.tryAcquire(); ok {
		t.Fatal("the slot is free while the process holds it")
	}
	if _, _, ok := l.acquire(ctx, time.Millisecond); ok {
		t.Fatal("the wait must be bounded")
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, ok := l.acquire(gone, time.Minute); ok {
		t.Fatal("a caller that left must not wait")
	}

	got := make(chan bool, 1)
	go func() {
		_, _, ok := l.acquire(ctx, time.Minute)
		got <- ok
	}()
	for waiting := 0; waiting == 0; time.Sleep(time.Millisecond) {
		l.mu.Lock()
		waiting = l.waiting
		l.mu.Unlock()
	}
	if _, _, ok := l.acquire(ctx, time.Minute); ok {
		t.Fatal("a second caller must not wait for the same slot")
	}
	drop()
	if !<-got {
		t.Fatal("the waiting caller did not get the freed slot")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.clearing != 0 || l.waiting != 0 {
		t.Fatalf("clearing=%d waiting=%d after all let go", l.clearing, l.waiting)
	}
}
