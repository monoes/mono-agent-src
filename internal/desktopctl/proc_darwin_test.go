package desktopctl

import (
	"os"
	"slices"
	"testing"
)

func TestProcsReadsThisProcess(t *testing.T) {
	p := NewProcs()
	chain := p.Chain(os.Getpid())
	if len(chain) < 2 || chain[0].PID != os.Getpid() || chain[0].Stamp == "" || chain[1].PID != os.Getppid() {
		t.Fatalf("%+v", chain)
	}
	argv, env, ok := p.Args(os.Getpid())
	if !ok || !slices.Equal(argv, os.Args) || len(env) == 0 {
		t.Fatalf("%v %d %v", argv, len(env), ok)
	}
}
