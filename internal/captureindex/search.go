package captureindex

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/monoes/mono-agent/internal/doctags"
	"github.com/monoes/mono-agent/internal/monomind"
	"github.com/monoes/mono-agent/internal/profiledir"
	"github.com/monoes/mono-agent/internal/vault"
)

// Sources Search can be narrowed to.
const (
	SourceDocuments = "documents" // uploads, saved and discovered files
	SourceCaptures  = "captures"  // pages captured from the browser
)

// SearchOptions narrows a Search.
type SearchOptions struct {
	Limit  int      // at most this many passages; 0 for all the store returns
	Tags   []string // only documents carrying every one of these tags
	Source string   // SourceDocuments, SourceCaptures or "" for both
}

// Hit is one passage of a Search: monomind's excerpt, and the document row it
// comes from (ID is empty when no row of the profile holds that file). The
// first three fields are monomind.KnowledgeResult's, by the same names.
type Hit struct {
	Path    string
	Excerpt string
	Score   float64
	ID      string   `json:",omitempty"`
	Title   string   `json:",omitempty"`
	URL     string   `json:",omitempty"`
	Source  string   `json:",omitempty"` // the row's source: upload, discovered, capture, …
	Tags    []string `json:",omitempty"`
}

// Search ranks passages of profileID's documents and captured pages for
// query (monomind.SearchKnowledge), names each one's document and applies
// opts. The filters apply to the passages the knowledge store returned.
func Search(ctx context.Context, db *sql.DB, profileID, query string, opts SearchOptions) ([]Hit, error) {
	if opts.Source != "" && opts.Source != SourceDocuments && opts.Source != SourceCaptures {
		return nil, fmt.Errorf("source %q must be %s or %s", opts.Source, SourceDocuments, SourceCaptures)
	}
	results, err := monomind.SearchKnowledge(ctx, db, profileID, query)
	if err != nil {
		return nil, err
	}
	docs, err := vault.ListDocuments(ctx, db, profileID)
	if err != nil {
		return nil, err
	}
	var tagged map[string]bool
	if len(opts.Tags) > 0 {
		ids, err := doctags.Search(ctx, db, profileID, opts.Tags)
		if err != nil {
			return nil, err
		}
		tagged = map[string]bool{}
		for _, id := range ids {
			tagged[id] = true
		}
	}
	tags, err := doctags.ByDocument(ctx, db, profileID, nil)
	if err != nil {
		return nil, err
	}
	// A hit names a file: a row's own, or another artifact of a capture.
	byPath, byCapture := map[string]*vault.DocumentEntry{}, map[string]*vault.DocumentEntry{}
	for i := range docs {
		d := &docs[i]
		byPath[realPath(d.Path)] = d
		if d.CaptureDir != "" {
			byCapture[realPath(d.CaptureDir)] = d
		}
	}
	root := profiledir.Root(db, profileID)
	hits := []Hit{}
	for _, r := range results {
		path := r.Path
		if path != "" && !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		path = realPath(path)
		d := byPath[path]
		if d == nil {
			d = byCapture[filepath.Dir(path)]
		}
		if opts.Source != "" && (d == nil || (d.CaptureDir != "") != (opts.Source == SourceCaptures)) {
			continue
		}
		if tagged != nil && (d == nil || !tagged[d.ID]) {
			continue
		}
		h := Hit{Path: r.Path, Excerpt: r.Excerpt, Score: r.Score}
		if d != nil {
			h.ID, h.Title, h.URL, h.Source = d.ID, d.Filename, d.URL, d.Source
			for _, t := range tags[d.ID] {
				h.Tags = append(h.Tags, t.Name)
			}
			slices.Sort(h.Tags)
		}
		hits = append(hits, h)
		if opts.Limit > 0 && len(hits) == opts.Limit {
			break
		}
	}
	return hits, nil
}

// realPath is p with its links resolved, or p cleaned when it cannot be.
func realPath(p string) string {
	if p == "" {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}
