package connections

import (
	"errors"
	"fmt"
	"slices"
)

// ErrPlatformMismatch is wrapped by the refusal to send a saved connection's
// credential to another service than the connection's.
var ErrPlatformMismatch = errors.New("a saved connection's credential goes only to its own service")

// Serves reports whether a connection of platform connPlatform is one the
// service platform takes: its own, or its umbrella's (gmail, google).
func Serves(connPlatform, platform string) bool {
	return connPlatform != "" && slices.Contains(CompatiblePlatforms(platform), connPlatform)
}

// CheckPlatform refuses to use c at platform's service unless c is a
// connection for it. Ask it before any request is built.
func (c Connection) CheckPlatform(platform string) error {
	if Serves(c.Platform, platform) {
		return nil
	}
	name := c.Label
	if name == "" {
		name = c.ID
	}
	return fmt.Errorf("connection %q is a %s connection, not a %s one: %w", name, c.Platform, platform, ErrPlatformMismatch)
}
