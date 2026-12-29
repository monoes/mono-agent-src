package capturedocs

import (
	"testing"
	"time"
)

func TestAuditWatcherStopBeforeStartAndDoubleStart(t *testing.T) {
	w := NewWatcher(t.TempDir(), 50*time.Millisecond, nil)
	done := make(chan struct{})
	go func() {
		w.Stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Watcher.Stop() deadlocked when called before Start()")
	}

	w2 := NewWatcher(t.TempDir(), 50*time.Millisecond, nil)
	w2.Start()
	w2.Start() // must not spawn a second goroutine or panic on Stop
	w2.Stop()
	w2.Stop()
}

func TestAuditPrimaryArtifactSkipsSidecarsAndDotfiles(t *testing.T) {
	if got := PrimaryArtifact([]string{".summary.tmp", "classification.json", "summary.json"}); got != "" {
		t.Errorf("PrimaryArtifact returned %q, want empty", got)
	}
	if got := PrimaryArtifact([]string{".tmp", "summary.json", "notes.txt"}); got != "notes.txt" {
		t.Errorf("PrimaryArtifact returned %q, want notes.txt", got)
	}
}
