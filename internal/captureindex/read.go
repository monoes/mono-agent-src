package captureindex

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/monoes/mono-agent/internal/capturesummary"
	"github.com/monoes/mono-agent/internal/fsconfine"
	"github.com/monoes/mono-agent/internal/profiledir"
	"github.com/monoes/mono-agent/internal/vault"
)

// Reading a document back, in parts and in sections: a capture's text can be
// megabytes, more than a model should take at once.

// The parts of a capture.
const (
	PartReadable   = "readable"
	PartSummary    = "summary"
	PartTranscript = "transcript"
	PartMeta       = "meta"
	PartScreenshot = "screenshot"
)

// partFiles are the text parts of a capture.
var partFiles = map[string]string{PartReadable: "readable.md", PartSummary: capturesummary.SummaryFile, PartTranscript: "transcript.md"}

// maxTextBytes is the largest text file read.
const maxTextBytes = 2 * 1024 * 1024

// ErrNotText is the error of a document that is not UTF-8 text.
var ErrNotText = errors.New("not a text file")

// Section is a slice of a text, counted in characters.
type Section struct {
	Text   string `json:"text"`
	Offset int    `json:"offset"`
	Total  int    `json:"total_chars"`
	// NextOffset is where the rest starts; 0 when the section reaches the end.
	NextOffset int `json:"next_offset,omitempty"`
}

// Slice is limit characters of text from offset (all of them when limit is
// not above 0).
func Slice(text string, offset, limit int) Section {
	runes := []rune(text)
	offset = min(max(offset, 0), len(runes))
	end := len(runes)
	if limit > 0 && limit < end-offset {
		end = offset + limit
	}
	s := Section{Text: string(runes[offset:end]), Offset: offset, Total: len(runes)}
	if end < len(runes) {
		s.NextOffset = end
	}
	return s
}

// CapturePart is one part of a capture: its text in a Section, or for meta
// and screenshot what there is to know.
type CapturePart struct {
	Title      string `json:"title"`
	URL        string `json:"url"`
	CapturedAt string `json:"captured_at"`
	Part       string `json:"part"`
	*Section
	// meta: the text parts the capture has, with their sizes in characters.
	Parts     map[string]int `json:"parts,omitempty"`
	WordCount int            `json:"word_count,omitempty"`
	// meta and screenshot: the screenshot's file, "" when there is none.
	ScreenshotPath string `json:"screenshot_path,omitempty"`
}

// ReadCapturePart reads one part of the capture in dir. A part the capture
// does not have is empty text.
func ReadCapturePart(dir, part string, offset, limit int) (*CapturePart, error) {
	if _, text := partFiles[part]; !text && part != PartMeta && part != PartScreenshot {
		return nil, fmt.Errorf("part %q must be readable, summary, transcript, meta or screenshot", part)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return nil, fmt.Errorf("reading capture: %w", err)
	}
	var meta struct {
		Title      string `json:"title"`
		URL        string `json:"url"`
		CapturedAt string `json:"capturedAt"`
		WordCount  int    `json:"wordCount"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return nil, fmt.Errorf("reading capture meta.json: %w", err)
	}
	out := &CapturePart{Title: meta.Title, URL: meta.URL, CapturedAt: meta.CapturedAt, Part: part}
	shot := filepath.Join(dir, "screenshot.png")
	if fi, err := os.Lstat(shot); err != nil || !fi.Mode().IsRegular() {
		shot = ""
	}
	// A part is read only from a file of the capture itself, never through a
	// link out of it.
	read := func(name string) (string, error) {
		text, err := readText(filepath.Join(dir, name), []string{dir})
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return text, err
	}
	switch part {
	case PartScreenshot:
		out.ScreenshotPath = shot
	case PartMeta:
		out.ScreenshotPath, out.WordCount, out.Parts = shot, meta.WordCount, map[string]int{}
		for name, file := range partFiles {
			text, err := read(file)
			if err != nil {
				return nil, err
			}
			if text != "" {
				out.Parts[name] = utf8.RuneCountInString(text)
			}
		}
	default:
		text, err := read(partFiles[part])
		if err != nil {
			return nil, err
		}
		s := Slice(text, offset, limit)
		out.Section = &s
	}
	return out, nil
}

// ReadDocumentText is the whole text of the profile's document d, which is no
// capture. The file must resolve to a place inside the profile's own folders
// and be no credential file; ErrNotText for a binary document.
func ReadDocumentText(ctx context.Context, db *sql.DB, profileID string, d vault.DocumentEntry) (string, error) {
	return readText(d.Path, []string{profiledir.Root(db, profileID), profiledir.Root(nil, profileID)})
}

// readText reads the UTF-8 file at path, which must resolve to a regular file
// under one of roots.
func readText(path string, roots []string) (string, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	inside := false
	for _, root := range roots {
		r, err := filepath.EvalSymlinks(root)
		if root == "" || err != nil {
			continue
		}
		rel, err := filepath.Rel(r, real)
		inside = inside || (err == nil && filepath.IsLocal(rel))
	}
	if !inside || fsconfine.SensitivePath(real) {
		return "", fmt.Errorf("%s leads outside the profile's folder", filepath.Base(path))
	}
	// Judged before opening: opening a pipe would wait for its writer.
	if fi, err := os.Stat(real); err != nil {
		return "", err
	} else if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", filepath.Base(path))
	}
	f, err := os.Open(real)
	if err != nil {
		return "", err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxTextBytes+1))
	if err != nil {
		return "", err
	}
	if len(raw) > maxTextBytes {
		return "", fmt.Errorf("%s is too large to read (over %d MB)", filepath.Base(path), maxTextBytes/1024/1024)
	}
	if !utf8.Valid(raw) || strings.ContainsRune(string(raw), 0) {
		return "", fmt.Errorf("%s: %w", filepath.Base(path), ErrNotText)
	}
	return string(raw), nil
}
