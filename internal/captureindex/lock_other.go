//go:build !unix

package captureindex

import (
	"os"

	"github.com/monoes/mono-agent/internal/filelock"
)

func lockFile(f *os.File) error   { return filelock.Lock(f) }
func unlockFile(f *os.File) error { return filelock.Unlock(f) }
