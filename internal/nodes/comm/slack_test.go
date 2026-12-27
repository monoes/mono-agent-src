package comm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

func TestSlackUploadFile(t *testing.T) {
	var gotLength, gotFilename string
	var uploadedBody []byte

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/files.getUploadURLExternal":
			_ = r.ParseForm()
			gotLength = r.FormValue("length")
			gotFilename = r.FormValue("filename")
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"ok":         true,
				"upload_url": srv.URL + "/upload-target",
				"file_id":    "F12345",
			})
		case "/upload-target":
			uploadedBody, _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("OK"))
		case "/files.completeUploadExternal":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"ok": true,
				"files": []map[string]interface{}{
					{"id": "F12345", "title": gotFilename},
				},
			})
		default:
			t.Errorf("unexpected Slack API request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	origURL := slackAPIURL
	slackAPIURL = srv.URL + "/"
	t.Cleanup(func() { slackAPIURL = origURL })

	dir := t.TempDir()
	filePath := filepath.Join(dir, "report.txt")
	content := "hello slack"
	if err := os.WriteFile(filePath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	node := &SlackNode{}
	outs, err := node.Execute(context.Background(), workflow.NodeInput{}, map[string]interface{}{
		"access_token": "xoxb-test-token",
		"operation":    "upload_file",
		"channel":      "C123",
		"file_path":    filePath,
	})
	if err != nil {
		t.Fatalf("upload_file failed: %v", err)
	}
	if gotLength != "11" {
		t.Errorf("length = %q, want 11", gotLength)
	}
	if gotFilename != "report.txt" {
		t.Errorf("filename = %q, want report.txt (filepath.Base, not full path)", gotFilename)
	}
	if !strings.Contains(string(uploadedBody), content) {
		t.Errorf("uploaded body %q does not contain %q", string(uploadedBody), content)
	}
	if len(outs) != 1 || len(outs[0].Items) != 1 {
		t.Fatalf("unexpected outputs: %+v", outs)
	}
	if outs[0].Items[0].JSON["file_id"] != "F12345" {
		t.Errorf("file_id = %v, want F12345", outs[0].Items[0].JSON["file_id"])
	}
}

func TestSlackUploadFileRejectsEmptyAndDirectory(t *testing.T) {
	dir := t.TempDir()
	emptyPath := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	node := &SlackNode{}
	_, err := node.Execute(context.Background(), workflow.NodeInput{}, map[string]interface{}{
		"access_token": "xoxb-test-token",
		"operation":    "upload_file",
		"channel":      "C123",
		"file_path":    emptyPath,
	})
	if err == nil || !strings.Contains(err.Error(), "empty") {
		t.Errorf("empty file error = %v, want error mentioning empty", err)
	}

	_, err = node.Execute(context.Background(), workflow.NodeInput{}, map[string]interface{}{
		"access_token": "xoxb-test-token",
		"operation":    "upload_file",
		"channel":      "C123",
		"file_path":    dir,
	})
	if err == nil || !strings.Contains(err.Error(), "directory") {
		t.Errorf("directory error = %v, want error mentioning directory", err)
	}
}
