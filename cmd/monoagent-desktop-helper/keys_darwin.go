package main

import (
	"sync"

	"github.com/ebitengine/purego"

	"github.com/monoes/mono-agent/internal/desktopctl"
)

// CoreGraphics through purego, so the build stays without cgo.
const (
	coreGraphics = "/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics"
	// kCGEventSourceStateHIDSystemState: the hardware, not events other
	// processes post.
	hidState  = int32(1)
	escapeKey = uint16(53)
)

type cgKeys struct {
	preflight, request func() bool
	keyState           func(state int32, key uint16) bool
}

var openKeys = sync.OnceValue(func() *cgKeys {
	lib, err := purego.Dlopen(coreGraphics, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil
	}
	k := &cgKeys{}
	for name, fn := range map[string]any{
		"CGPreflightListenEventAccess": &k.preflight,
		"CGRequestListenEventAccess":   &k.request,
		"CGEventSourceKeyState":        &k.keyState,
	} {
		sym, err := purego.Dlsym(lib, name)
		if err != nil {
			return nil
		}
		purego.RegisterFunc(fn, sym)
	}
	return k
})

func (k *cgKeys) Allowed() bool { return k.preflight() }
func (k *cgKeys) EscDown() bool { return k.keyState(hidState, escapeKey) }

// stopKeys is the keyboard, or nil where it cannot be read.
func stopKeys() desktopctl.Keys {
	if k := openKeys(); k != nil {
		return k
	}
	return nil
}

// requestKeyAccess makes macOS list the helper under Input Monitoring.
func requestKeyAccess() {
	if k := openKeys(); k != nil && !k.preflight() {
		k.request()
	}
}
