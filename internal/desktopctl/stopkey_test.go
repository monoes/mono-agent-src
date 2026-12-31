package desktopctl_test

import (
	"context"
	"testing"
	"time"

	. "github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/desktoptest"
)

type fakeKeys struct {
	allowed, down bool
	reads         int
}

func (k *fakeKeys) Allowed() bool { return k.allowed }
func (k *fakeKeys) EscDown() bool { k.reads++; return k.down }

// press runs the watcher over Esc states, one per 25 ms.
func press(t *testing.T, b *Broker, keys *fakeKeys, states string) {
	t.Helper()
	watch := b.StopKeyWatcher(keys)
	ctx, cancel := context.WithCancel(context.Background())
	ticks, done := make(chan time.Time), make(chan struct{})
	go func() { watch(ctx, ticks); close(done) }()
	now := time.Now()
	for _, s := range states {
		keys.down = s == 'x'
		ticks <- now
		now = now.Add(StopKeyInterval)
		ticks <- now // the same state again: also tells the last read is done
		now = now.Add(StopKeyInterval)
	}
	cancel()
	<-done
}

func active(t *testing.T) *Broker {
	b, _, _ := desktoptest.Broker(t)
	if _, err := click(t, b, "New Note"); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestEscTwiceStopsAnActiveDesktop(t *testing.T) {
	b := active(t)
	press(t, b, &fakeKeys{allowed: true}, "x.x.")
	if !b.Stopped() {
		t.Fatal("not stopped")
	}
	if st := b.Status(context.Background(), agent); st.StopKey != StopKeyOn {
		t.Fatal(st.StopKey)
	}
}

func TestOneHeldOrSlowEscDoesNotStop(t *testing.T) {
	for _, states := range []string{"xxxxxx", "x" + "............." + "x."} {
		b := active(t)
		press(t, b, &fakeKeys{allowed: true}, states)
		if b.Stopped() {
			t.Fatalf("%q stopped", states)
		}
	}
}

func TestEscTwiceOnAnIdleDesktopStopsNothing(t *testing.T) {
	b, _, _ := desktoptest.Broker(t)
	press(t, b, &fakeKeys{allowed: true}, "x.x.")
	if b.Stopped() {
		t.Fatal("stopped")
	}
}

func TestWithoutTheGrantTheKeyIsNotReadAndSaysSo(t *testing.T) {
	b := active(t)
	keys := &fakeKeys{}
	press(t, b, keys, "x.x.")
	if b.Stopped() || keys.reads != 0 {
		t.Fatal("read the keyboard without the grant")
	}
	if st := b.Status(context.Background(), agent); st.StopKey == StopKeyOn {
		t.Fatal("claims a stop key")
	}
}
