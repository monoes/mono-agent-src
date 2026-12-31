//go:build !darwin && !linux && !windows

package desktopctl

import "errors"

func SystemHelper() string    { return "" }
func SystemRulesPath() string { return "" }

// DevHelperDir has no place on this platform.
func DevHelperDir(string) string { return "" }

func helperCandidates(string) []helperInstall { return nil }

func startHelper(string) error { return errors.New(Unsupported) }
