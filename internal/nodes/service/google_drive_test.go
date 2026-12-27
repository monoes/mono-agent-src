package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/monoes/mono-agent/internal/workflow"
)

func newDriveCapture(t *testing.T) *apiCapture {
	t.Helper()
	c := newAPICapture(t, func(r *http.Request) (int, string) {
		switch {
		case r.URL.Query().Get("alt") == "media":
			return http.StatusOK, "file-bytes"
		case r.Method == "DELETE":
			return http.StatusNoContent, ""
		case r.URL.Path == "/drive/v3/files" && r.Method == "GET":
			return http.StatusOK, `{"files":[{"id":"f1"},{"id":"f2"}]}`
		}
		return http.StatusOK, `{"id":"f1"}`
	})
	c.point(t, &driveBaseURL, "/drive/v3")
	c.point(t, &driveUploadURL, "/upload/drive/v3")
	return c
}

func TestGoogleDriveOperationsRequests(t *testing.T) {
	cases := []struct {
		name      string
		config    map[string]interface{}
		method    string
		path      string
		query     map[string]string
		body      map[string]interface{}
		wantItems int
	}{
		{name: "list_files", config: map[string]interface{}{"operation": "list_files", "page_size": float64(25), "query": "name contains 'a&b'"},
			method: "GET", path: "/drive/v3/files", wantItems: 2,
			query: map[string]string{"pageSize": "25", "q": "name contains 'a&b'", "fields": "files(id,name,mimeType,size,createdTime,modifiedTime,parents)"}},
		{name: "list_files default page size", config: map[string]interface{}{"operation": "list_files"},
			method: "GET", path: "/drive/v3/files", wantItems: 2, query: map[string]string{"pageSize": "10", "q": ""}},
		{name: "get_file", config: map[string]interface{}{"operation": "get_file", "file_id": "f1"},
			method: "GET", path: "/drive/v3/files/f1", wantItems: 1,
			query: map[string]string{"fields": "id,name,mimeType,size,createdTime,modifiedTime,parents,webViewLink,webContentLink"}},
		{name: "create_folder", config: map[string]interface{}{"operation": "create_folder", "file_name": "Reports", "parent_folder_id": "root1"},
			method: "POST", path: "/drive/v3/files", wantItems: 1,
			body: map[string]interface{}{"name": "Reports", "mimeType": "application/vnd.google-apps.folder", "parents": []interface{}{"root1"}}},
		{name: "delete_file", config: map[string]interface{}{"operation": "delete_file", "file_id": "f1"},
			method: "DELETE", path: "/drive/v3/files/f1", wantItems: 1},
		{name: "share_file", config: map[string]interface{}{"operation": "share_file", "file_id": "f1"},
			method: "POST", path: "/drive/v3/files/f1/permissions", wantItems: 1,
			body: map[string]interface{}{"role": "reader", "type": "anyone"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newDriveCapture(t)
			items := capRun(t, &GoogleDriveNode{}, workflow.NodeInput{}, capMerge(map[string]interface{}{"access_token": "ya29"}, tc.config))
			if len(items) != tc.wantItems {
				t.Errorf("got %d items, want %d", len(items), tc.wantItems)
			}
			req := c.only(t)
			if req.Method != tc.method || req.Path != tc.path {
				t.Errorf("request = %s %s, want %s %s", req.Method, req.Path, tc.method, tc.path)
			}
			if got := req.Header.Get("Authorization"); got != "Bearer ya29" {
				t.Errorf("Authorization = %q", got)
			}
			capWantValues(t, "query", req.Query, tc.query)
			if tc.body == nil {
				if len(req.Body) != 0 {
					t.Errorf("body = %q, want none", req.Body)
				}
			} else if got := req.json(t); !reflect.DeepEqual(got, tc.body) {
				t.Errorf("body = %v, want %v", got, tc.body)
			}
		})
	}
}

func TestGoogleDriveDownloadFile(t *testing.T) {
	c := newDriveCapture(t)
	items := capRun(t, &GoogleDriveNode{}, workflow.NodeInput{}, map[string]interface{}{
		"access_token": "ya29", "operation": "download_file", "file_id": "f9",
	})
	req := c.only(t)
	if req.Method != "GET" || req.Path != "/drive/v3/files/f9" || req.Query.Get("alt") != "media" {
		t.Errorf("request = %s %s?%s", req.Method, req.Path, req.Query.Encode())
	}
	if got := req.Header.Get("Authorization"); got != "Bearer ya29" {
		t.Errorf("Authorization = %q", got)
	}
	if len(items) != 1 || string(items[0].Binary["data"]) != "file-bytes" || items[0].JSON["file_id"] != "f9" {
		t.Errorf("items = %+v", items)
	}
}

func TestGoogleDriveUploadFileResumable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.csv")
	payload := []byte("a,b\n1,2\n")
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatal(err)
	}

	var initMeta map[string]interface{}
	var uploaded []byte
	var initAuth, initContentType, initContentLen, putRange, putContentType string
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/upload/drive/v3/files":
			if got := r.URL.Query().Get("uploadType"); got != "resumable" {
				t.Errorf("uploadType = %q, want resumable", got)
			}
			initAuth = r.Header.Get("Authorization")
			initContentType = r.Header.Get("X-Upload-Content-Type")
			initContentLen = r.Header.Get("X-Upload-Content-Length")
			_ = json.NewDecoder(r.Body).Decode(&initMeta)
			w.Header().Set("Location", srv.URL+"/upload/session/drv1")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPut && r.URL.Path == "/upload/session/drv1":
			putRange = r.Header.Get("Content-Range")
			putContentType = r.Header.Get("Content-Type")
			uploaded, _ = io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"f1"}`))
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	orig := driveUploadURL
	driveUploadURL = srv.URL + "/upload/drive/v3"
	t.Cleanup(func() { driveUploadURL = orig })

	items := capRun(t, &GoogleDriveNode{}, workflow.NodeInput{}, map[string]interface{}{
		"access_token": "ya29", "operation": "upload_file", "file_path": path,
		"mime_type": "text/csv", "parent_folder_id": "folder1",
	})
	if len(items) != 1 || items[0].JSON["id"] != "f1" {
		t.Errorf("items = %+v", items)
	}
	if initAuth != "Bearer ya29" {
		t.Errorf("Authorization = %q, want Bearer ya29", initAuth)
	}
	if initContentType != "text/csv" || initContentLen != "8" {
		t.Errorf("X-Upload-Content-Type=%q Length=%q, want text/csv / 8", initContentType, initContentLen)
	}
	wantMeta := map[string]interface{}{"name": "report.csv", "parents": []interface{}{"folder1"}}
	if !reflect.DeepEqual(initMeta, wantMeta) {
		t.Errorf("metadata = %v, want %v", initMeta, wantMeta)
	}
	if putContentType != "text/csv" || putRange != "bytes 0-7/8" {
		t.Errorf("PUT Content-Type=%q Content-Range=%q", putContentType, putRange)
	}
	if string(uploaded) != string(payload) {
		t.Errorf("file content = %q, want %q", uploaded, payload)
	}
}

func TestGoogleDriveUploadResumesAfterFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large.bin")
	payload := []byte("ABCDEFGH")
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatal(err)
	}

	var received []byte
	putAttempt := 0
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/upload/drive/v3/files":
			w.Header().Set("Location", srv.URL+"/upload/session/drv2")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPut && r.URL.Path == "/upload/session/drv2":
			cr := r.Header.Get("Content-Range")
			if cr == "bytes */8" {
				w.Header().Set("Range", "bytes=0-3")
				w.WriteHeader(http.StatusPermanentRedirect)
				return
			}
			body, _ := io.ReadAll(r.Body)
			putAttempt++
			if putAttempt == 1 {
				received = append(received, body[:4]...)
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			if cr != "bytes 4-7/8" {
				t.Errorf("resumed Content-Range = %q, want bytes 4-7/8", cr)
			}
			received = append(received, body...)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"f-resumed"}`))
		}
	}))
	defer srv.Close()

	orig := driveUploadURL
	driveUploadURL = srv.URL + "/upload/drive/v3"
	t.Cleanup(func() { driveUploadURL = orig })

	n := &GoogleDriveNode{}
	out, err := n.Execute(context.Background(), workflow.NodeInput{}, map[string]interface{}{
		"access_token": "ya29", "operation": "upload_file", "file_path": path,
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	items := mainItems(out)
	if len(items) != 1 || items[0].JSON["id"] != "f-resumed" {
		t.Fatalf("items = %+v, want f-resumed", items)
	}
	if string(received) != string(payload) {
		t.Fatalf("received = %q, want %q", received, payload)
	}
}

func TestDriveTransferHTTPClientHasNoTotalTimeout(t *testing.T) {
	if transferHTTPClient.Timeout != 0 {
		t.Fatalf("transferHTTPClient.Timeout = %v, want 0 (unbounded by total timeout; rely on ctx)", transferHTTPClient.Timeout)
	}
	tr, ok := transferHTTPClient.Transport.(*http.Transport)
	if !ok || tr == nil {
		t.Fatalf("expected *http.Transport, got %T", transferHTTPClient.Transport)
	}
	if tr.ResponseHeaderTimeout <= 0 || tr.DialContext == nil {
		t.Fatalf("expected connect and response-header timeouts on transferHTTPClient transport")
	}
}

func TestGoogleDriveValidation(t *testing.T) {
	for _, op := range []string{"get_file", "download_file", "delete_file", "share_file"} {
		c := newDriveCapture(t)
		capWantErr(t, capRunErr(t, &GoogleDriveNode{}, map[string]interface{}{"access_token": "t", "operation": op}), "file_id")
		if n := len(c.all()); n != 0 {
			t.Errorf("%s: sent %d requests, want 0", op, n)
		}
	}
	capWantErr(t, capRunErr(t, &GoogleDriveNode{}, map[string]interface{}{"access_token": "t", "operation": "create_folder"}), "file_name")
	capWantErr(t, capRunErr(t, &GoogleDriveNode{}, map[string]interface{}{"access_token": "t", "operation": "upload_file"}), "file_path")
	capWantErr(t, capRunErr(t, &GoogleDriveNode{}, map[string]interface{}{"operation": "list_files"}), "access_token")
}

func TestGoogleDriveHTTPErrorSurfacesStatus(t *testing.T) {
	c := newAPICapture(t, func(*http.Request) (int, string) { return http.StatusForbidden, `{"error":"insufficientPermissions"}` })
	c.point(t, &driveBaseURL, "/drive/v3")
	err := capRunErr(t, &GoogleDriveNode{}, map[string]interface{}{"access_token": "t", "operation": "get_file", "file_id": "f"})
	capWantErr(t, err, "403", "insufficientPermissions")
}
