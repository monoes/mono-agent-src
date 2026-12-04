package main

import (
	"errors"
	"fmt"
	"testing"
)

// #1862: the finish driver runs on every tick of the strategy loop. A fault that persists is logged once, as the loop logs
// a tick's fault, and again when it changes or after a tick without one; a line is logged as it comes.
func TestTheFinishDriversFaultIsLoggedOnce(t *testing.T) {
	var got []string
	log := finishLogger(func(f string, a ...any) { got = append(got, fmt.Sprintf(f, a...)) })
	boom, other := errors.New("boom"), errors.New("other")
	log("", boom)
	log("", boom)
	log("", boom)
	log("", other)
	log("", nil)
	log("", boom)
	log("run 1 stopped", nil)
	log("", nil)
	want := []string{"doomsday finish: boom", "doomsday finish: other", "doomsday finish: boom", "doomsday finish: run 1 stopped"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("logged %q, want %q", got, want)
	}
}
