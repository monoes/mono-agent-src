package desktopctl

import (
	"context"
	"time"
)

// System is what the helper reads about the machine itself.
type System interface {
	// IdleFor is how long since the user last used the keyboard or pointer.
	IdleFor(ctx context.Context) (time.Duration, error)
	ScreenLocked(ctx context.Context) (bool, error)
}

// Prompt is a question only the user can answer, on screen.
type Prompt struct {
	Title, Message, Allow string
	// Phrase, when set, must be typed exactly for the answer to be yes (the
	// open-ended grant dialog).
	Phrase string
}

// Asker shows a Prompt. Anything but an explicit yes is no.
type Asker interface {
	Ask(ctx context.Context, p Prompt) (bool, error)
}
