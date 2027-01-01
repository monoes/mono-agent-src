//go:build !darwin

package desktopctl

import "errors"

func exeOf(int) (string, error) { return "", errors.New(Unsupported) }
