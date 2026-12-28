package data

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"strings"
	"testing"
)

func TestCompression_DecompressCapsOversizedPayloads(t *testing.T) {
	// Zero-filled buffer compresses to a few kilobytes but expands past maxBinaryBytes.
	oversize := make([]byte, maxBinaryBytes+1024)

	t.Run("gzip", func(t *testing.T) {
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		if _, err := w.Write(oversize); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		_, err := gzipDecompress(buf.Bytes())
		if err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("expected size-limit error, got: %v", err)
		}
	})

	t.Run("zip", func(t *testing.T) {
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		f, err := w.Create("bomb.bin")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(oversize); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		_, err = zipDecompress(buf.Bytes())
		if err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("expected size-limit error, got: %v", err)
		}
	})
}
