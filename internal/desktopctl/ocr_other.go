//go:build !darwin

package desktopctl

import (
	"context"
	"errors"
)

func readText(context.Context, string) ([]TextLine, error) {
	return nil, errors.New("reading text from a picture is only built for macOS")
}
