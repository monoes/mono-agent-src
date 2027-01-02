package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

func TestDesktopWatchReturnsTheFramesAsImages(t *testing.T) {
	s, drv := desktopServer(t)
	s.opts.AllowMutations = false // looking is not a mutation
	ctx, sink := withImageSink(context.Background())
	out, structured, err := callToolResult(ctx, s, "desktop_watch", json.RawMessage(`{"app":"Notes","seconds":1,"interval_ms":500}`))
	if err != nil || len(sink.blocks) != 1 || sink.blocks[0].MimeType != "image/png" {
		t.Fatal(out, len(sink.blocks), err)
	}
	var res desktopctl.WatchResult
	if json.Unmarshal(structured, &res) != nil || len(res.Frames) != 1 || res.App != "Notes" {
		t.Fatal(out)
	}
	if len(drv.Acted) != 0 {
		t.Fatal("a watch acted")
	}
}

func TestALargeFrameIsScaledDownForTheModel(t *testing.T) {
	var big bytes.Buffer
	if err := png.Encode(&big, image.NewRGBA(image.Rect(0, 0, 3000, 1500))); err != nil {
		t.Fatal(err)
	}
	small, err := png.Decode(bytes.NewReader(shrunk(big.Bytes())))
	if err != nil || small.Bounds().Dx() != 1500 || small.Bounds().Dy() != 750 {
		t.Fatal(small.Bounds(), err)
	}
	odd := []byte("not a picture")
	if string(shrunk(odd)) != string(odd) {
		t.Fatal(base64.StdEncoding.EncodeToString(shrunk(odd)))
	}
}

func TestTheDesktopToolsSayTheLadder(t *testing.T) {
	want := map[string]bool{"desktop_see": false, "desktop_watch": false}
	for _, tl := range append(desktopTools(), desktopWatchTools()...) {
		if _, ok := want[tl.name]; ok {
			want[tl.name] = strings.Contains(tl.description, desktopctl.Ladder)
		}
	}
	for name, ok := range want {
		if !ok {
			t.Errorf("%s does not state the ladder", name)
		}
	}
	for _, say := range []string{desktopctl.Ladder, "desktop_watch", "--allow-mutations", "Update the helper"} {
		if !strings.Contains(docsTopics["desktop"], say) {
			t.Errorf("docs(desktop) misses %q", say)
		}
	}
}
