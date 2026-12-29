package openaiapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func TestDecodeInputImageHandlesMIMEWrappedBase64(t *testing.T) {
	// Minimal PNG signature + padding near limit, wrapped at 76 chars with CRLF.
	png := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, bytes.Repeat([]byte{'A'}, 300)...)
	enc := base64.StdEncoding.EncodeToString(png)
	var wrapped strings.Builder
	for i := 0; i < len(enc); i += 76 {
		end := min(i+76, len(enc))
		wrapped.WriteString(enc[i:end])
		wrapped.WriteString("\r\n")
	}
	dataURL := "data:image/png;base64," + wrapped.String()
	img, e := decodeInputImage(ImagePart{URL: dataURL}, "messages[0].content[0]", int64(len(png)))
	if e != nil {
		t.Fatalf("valid MIME-wrapped PNG rejected: %+v", e)
	}
	if img.ext != "png" || !bytes.Equal(img.data, png) {
		t.Fatalf("decoded PNG mismatch: ext=%q len=%d", img.ext, len(img.data))
	}
}

func TestImageJobsTTLEnforcedOnGetAndFailStuckCancels(t *testing.T) {
	now := time.Unix(2000, 0)
	jobs := newImageJobs(func() time.Time { return now })
	jobs.stuckAfter = time.Minute

	j1, ok := jobs.add("k1")
	if !ok {
		t.Fatal("add j1 failed")
	}
	ctx1, cancel1 := context.WithCancel(context.Background())
	jobs.attach(j1, cancel1)

	// Advance past stuckAfter and add a second job: j1 must be failed AND cancelled.
	now = now.Add(2 * time.Minute)
	j2, ok := jobs.add("k1")
	if !ok {
		t.Fatal("add j2 failed")
	}
	if ctx1.Err() == nil {
		t.Fatal("failStuck did not cancel stuck job context")
	}
	jobs.finish(j2, [][]byte{{1, 2, 3}}, nil, nil)

	// Advance past imageJobTTL: get must reject expired j2 and delete it.
	now = now.Add(imageJobTTL + time.Second)
	if _, found := jobs.get("k1", j2.id); found {
		t.Fatal("get returned expired image job past imageJobTTL")
	}
}
