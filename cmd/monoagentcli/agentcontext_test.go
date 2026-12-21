package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/agentctx"
	"github.com/monoes/mono-agent/internal/storage"
	"github.com/monoes/mono-agent/internal/testhome"
)

func TestContextShowResolvesProfileLayers(t *testing.T) {
	home := t.TempDir()
	testhome.SetHome(t, home)
	dbPath := filepath.Join(t.TempDir(), "ctx.db")
	folder, _ := filepath.EvalSymlinks(t.TempDir())
	db, err := storage.NewDatabase(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.ApplyMigrations(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB.Exec(`INSERT INTO profiles (id, name, root_dir) VALUES ('work', 'Work', ?)`, folder); err != nil {
		t.Fatal(err)
	}
	if err := agentctx.Write(filepath.Join(home, ".monoagent"), "GLOBAL-RULE"); err != nil {
		t.Fatal(err)
	}
	if err := agentctx.Write(filepath.Join(folder, ".monoagent"), "WORK-RULE"); err != nil {
		t.Fatal(err)
	}
	cfg := &globalConfig{DBPath: dbPath, ProfileID: "work", JSONOutput: false}
	out := captureStdout(t, func() {
		cmd := newContextCmd(cfg)
		cmd.SetArgs([]string{"show", "--kind", "org"})
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
	})
	for _, want := range []string{"GLOBAL-RULE", "WORK-RULE", "App map", "Chat kind: org"} {
		if !strings.Contains(out, want) {
			t.Errorf("context show lacks %q:\n%s", want, out)
		}
	}
	if strings.Index(out, "GLOBAL-RULE") > strings.Index(out, "WORK-RULE") {
		t.Error("profile layer must come after the global one")
	}
	get := captureStdout(t, func() {
		cmd := newInstructionsCmd(cfg)
		cmd.SetArgs([]string{"get"})
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
	})
	if get != "WORK-RULE" {
		t.Errorf("instructions get --profile = %q", get)
	}
}

func TestEditInstructionsRunsTheEditorOnACopy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh editor")
	}
	ed := filepath.Join(t.TempDir(), "ed.sh")
	os.WriteFile(ed, []byte("#!/bin/sh\necho EDITED >> \"$1\"\n"), 0o700)
	var out bytes.Buffer
	got, err := editInstructions(ed, "old\n", &out, &out)
	if err != nil || got != "old\nEDITED\n" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := editInstructions("/no/such/editor", "x", &out, &out); err == nil {
		t.Fatal("a failing editor must not save")
	}
}
