package main

import (
	"database/sql"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/monoes/mono-agent/internal/account"
	"github.com/monoes/mono-agent/internal/cli/opgate"
)

// opGateTTL bounds how stale a long-running process's view of disabled
// operator gates can be, matching sandboxFallbackTTL.
const opGateTTL = time.Second

// installOpGateProvider points opgate's disabled-gates provider at the
// install's default database (resolved from the OS user's system home, never
// $HOME). If --db-path or $HOME points at any other file, every gate stays ON
// (fail closed). It opens the file read-only and never creates it; anything
// unreadable also fails closed (empty disabled set = all gates ON).
func installOpGateProvider(cfg *globalConfig) {
	var mu sync.Mutex
	var cachedPath string
	var cached map[string]bool
	var at time.Time
	opgate.RegisterDisabledProvider(func() map[string]bool {
		defPath, ok := installDefaultDBPath()
		if !ok {
			return map[string]bool{}
		}
		reqPath := expandPath(cfg.DBPath)
		if !sameExistingFile(reqPath, defPath) {
			return map[string]bool{}
		}

		mu.Lock()
		defer mu.Unlock()
		if cachedPath == defPath && !at.IsZero() && time.Since(at) < opGateTTL {
			return cached
		}
		m, err := readOpGateDisabledFile(defPath)
		if err != nil {
			cachedPath = ""
			cached = nil
			at = time.Time{}
			return map[string]bool{}
		}
		cachedPath = defPath
		cached = m
		at = time.Now()
		return cached
	})
}

// installDefaultDBPath returns the install's default SQLite path under the OS
// user's system home directory (ignoring $HOME).
func installDefaultDBPath() (string, bool) {
	home, err := account.SystemHome()
	if err != nil || home == "" {
		return "", false
	}
	return filepath.Join(home, ".monoagent", "monoagent.db"), true
}

// sameExistingFile reports whether a and b both exist and refer to the same
// file on disk.
func sameExistingFile(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	fa, err := os.Stat(a)
	if err != nil {
		return false
	}
	fb, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(fa, fb)
}

func readOpGateDisabledFile(path string) (map[string]bool, error) {
	if path == "" {
		return map[string]bool{}, nil
	}
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return map[string]bool{}, nil
		}
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?mode=ro&_pragma=busy_timeout(1000)")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return opgate.LoadDisabledFromDB(db)
}
