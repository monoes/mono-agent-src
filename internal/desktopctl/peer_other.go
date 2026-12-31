//go:build !darwin && !linux && !windows

package desktopctl

import (
	"errors"
	"net"
)

// peerOf has no implementation here yet, so the server answers nobody.
func peerOf(net.Conn) (Caller, error) { return Caller{}, errors.New(Unsupported) }
