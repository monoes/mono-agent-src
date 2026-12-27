package tasks

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestReopenOrUnarchiveWithArchivedDependencyIsRefused(t *testing.T) {
	s, _, _ := newTestStore(t)
	se, err := s.CreateSession(bg, "default", SessionInput{Title: "s"}, human)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.AddSessionTask(bg, "default", se.ID, SessionTaskInput{Title: "dep A", Acceptance: "done"}, human)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.AddSessionTask(bg, "default", se.ID, SessionTaskInput{Title: "task B", Acceptance: "done", DependsOn: []int64{a.ID}}, human)
	if err != nil {
		t.Fatal(err)
	}
	// Finish both A and B, then archive A.
	if _, err := s.Move(bg, "default", a.ID, StatusDone, Placement{}, human); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(bg, "default", b.ID, StatusDone, Placement{}, human); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Archive(bg, "default", []int64{a.ID}, human); err != nil {
		t.Fatal(err)
	}

	// Moving B back to an open column (Ready) while A is archived must be refused and name #A.
	_, err = s.Move(bg, "default", b.ID, StatusReady, Placement{}, human)
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("Move B to ready with archived dep A: got %v, want ErrInvalid", err)
	}
	wantRef := fmt.Sprintf("#%d", a.ID)
	if !strings.Contains(err.Error(), wantRef) {
		t.Errorf("error %q does not name archived dependency %s", err.Error(), wantRef)
	}

	// Unarchiving B into an open column while A is archived must also be refused.
	// Set up a fresh pair archived from Ready.
	c, err := s.AddSessionTask(bg, "default", se.ID, SessionTaskInput{Title: "dep C", Acceptance: "done"}, human)
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.AddSessionTask(bg, "default", se.ID, SessionTaskInput{Title: "task D", Acceptance: "done", DependsOn: []int64{c.ID}}, human)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(bg, "default", c.ID, StatusReady, Placement{}, human); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(bg, "default", d.ID, StatusReady, Placement{}, human); err != nil {
		t.Fatal(err)
	}
	// Archive both together (allowed because D is archived in the same call).
	if _, err := s.Archive(bg, "default", []int64{c.ID, d.ID}, human); err != nil {
		t.Fatal(err)
	}
	// Unarchiving only D (back to Ready) while C stays archived must be refused.
	_, err = s.Unarchive(bg, "default", []int64{d.ID}, human)
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("Unarchive D alone with archived dep C: got %v, want ErrInvalid", err)
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("#%d", c.ID)) {
		t.Errorf("error %q does not name archived dependency #%d", err.Error(), c.ID)
	}
	// Unarchiving C and D together must succeed.
	if _, err := s.Unarchive(bg, "default", []int64{c.ID, d.ID}, human); err != nil {
		t.Fatalf("Unarchive C and D together: %v", err)
	}
}
