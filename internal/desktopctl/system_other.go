//go:build !darwin && !linux && !windows

package desktopctl

import (
	"context"
	"errors"
	"time"
)

type noSystem struct{}

// NewSystem has no implementation here yet: acting is refused.
func NewSystem() System { return noSystem{} }

func (noSystem) IdleFor(context.Context) (time.Duration, error) { return 0, errors.New(Unsupported) }
func (noSystem) ScreenLocked(context.Context) (bool, error)     { return false, errors.New(Unsupported) }

type noAsker struct{}

// NewAsker answers no on a platform without dialogs.
func NewAsker() Asker { return noAsker{} }

func (noAsker) Ask(context.Context, Prompt) (bool, error) { return false, errors.New(Unsupported) }
