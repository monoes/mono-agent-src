package chat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeMonomind puts a monomind on PATH that answers every tool call with
// result (the tool's own JSON payload) and appends its arguments to the
// returned log file.
func fakeMonomind(t *testing.T, payload string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake monomind is a shell script")
	}
	dir := t.TempDir()
	logFile := filepath.Join(dir, "calls")
	text, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho \"$@\" >> '" + logFile + "'\ncat <<'JSON'\n" +
		`{"result":{"content":[{"text":` + string(text) + "}]}}\nJSON\n"
	if err := os.WriteFile(filepath.Join(dir, "monomind"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MONOMIND_BIN", filepath.Join(dir, "monomind"))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return logFile
}

// A saved document is indexed as it is saved, so a later search finds it.
func TestSaveDocumentIndexesIt(t *testing.T) {
	for _, c := range []struct {
		payload string
		indexed bool
	}{
		{`{"success":true}`, true},
		{`{"success":false,"error":"no store"}`, false},
	} {
		log := fakeMonomind(t, c.payload)
		db := newMonoagentTestDB(t)
		mt := NewMonoagentTools(db.DB, "", "default")
		mt.orgProjectRoot = t.TempDir()

		out, err := mt.Execute("save_document", `{"filename":"report.md","content":"# Findings"}`)
		if err != nil {
			t.Fatal(err)
		}
		var res struct {
			ID         string `json:"vault_document_id"`
			Indexed    *bool  `json:"indexed"`
			IndexError string `json:"index_error"`
		}
		mustJSON(t, out, &res)
		if res.Indexed == nil || *res.Indexed != c.indexed || (res.IndexError == "") != c.indexed {
			t.Fatalf("save_document with %s: %s", c.payload, out)
		}
		var rowIndexed bool
		if err := db.DB.QueryRow(`SELECT indexed FROM vault_documents WHERE id = ?`, res.ID).Scan(&rowIndexed); err != nil {
			t.Fatal(err)
		}
		if rowIndexed != c.indexed {
			t.Fatalf("row indexed = %v, want %v", rowIndexed, c.indexed)
		}
		if calls, err := os.ReadFile(log); err != nil || !strings.Contains(string(calls), "knowledge_ingest") {
			t.Fatalf("monomind calls %q: %v", calls, err)
		}
	}
}
