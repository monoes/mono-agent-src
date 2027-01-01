package desktopctl

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Entry is one line of the chained record. Typed text is never stored, only its
// length and digest.
type Entry struct {
	Seq     int64             `json:"seq"`
	Time    string            `json:"time"`
	Session string            `json:"session,omitempty"`
	Event   string            `json:"event"`
	Data    map[string]string `json:"data,omitempty"`
	Prev    string            `json:"prev"`
	Hash    string            `json:"hash"`
}

func (e Entry) digest() string {
	e.Hash = ""
	b, _ := json.Marshal(e)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// Recorder appends to a SHA-256 chain. It shows edits and removals in the
// middle; the file is the user's, so it does not stop a same-user process
// that rewrites the whole chain.
type Recorder struct {
	mu   sync.Mutex
	path string
	seq  int64
	prev string
}

// OpenRecord continues the chain in path.
func OpenRecord(path string) (*Recorder, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	r := &Recorder{path: path}
	entries, err := readRecord(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if n := len(entries); n > 0 {
		r.seq, r.prev = entries[n-1].Seq, entries[n-1].Hash
	}
	return r, nil
}

// Append writes one entry.
func (r *Recorder) Append(session, event string, data map[string]string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e := Entry{Seq: r.seq + 1, Time: time.Now().UTC().Format(time.RFC3339), Session: session, Event: event, Data: data, Prev: r.prev}
	e.Hash = e.digest()
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(append(b, '\n')); err != nil {
		return err
	}
	r.seq, r.prev = e.Seq, e.Hash
	return nil
}

func readRecord(path string) ([]Entry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Entry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		var e Entry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return out, fmt.Errorf("record line %d: %w", len(out)+1, err)
		}
		out = append(out, e)
	}
	return out, sc.Err()
}

// RecentRecord is the last n entries of the record, oldest first; none when
// there is no record yet.
func RecentRecord(path string, n int) ([]Entry, error) {
	entries, err := readRecord(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if len(entries) > n {
		entries = entries[len(entries)-n:]
	}
	return entries, err
}

// VerifyRecord walks the chain and returns how many entries are intact.
func VerifyRecord(path string) (int, error) {
	entries, err := readRecord(path)
	if err != nil {
		return len(entries), err
	}
	prev := ""
	for i, e := range entries {
		if e.Seq != int64(i+1) || e.Prev != prev || e.digest() != e.Hash {
			return i, fmt.Errorf("record chain broken at entry %d", i+1)
		}
		prev = e.Hash
	}
	return len(entries), nil
}
