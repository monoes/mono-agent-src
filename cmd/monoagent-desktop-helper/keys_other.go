//go:build !darwin

package main

import "github.com/monoes/mono-agent/internal/desktopctl"

func stopKeys() desktopctl.Keys { return nil }

func requestKeyAccess() {}
