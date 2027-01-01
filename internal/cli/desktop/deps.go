// Package desktop is the `monoagentcli desktop` command group: a thin client of
// the desktop helper, and the setup that assembles it.
package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/vmbox"
)

// Deps is what the commands need from the CLI.
type Deps struct {
	JSON func() bool
	// RequireOperator refuses agents what only the user does.
	RequireOperator func(what string) error
	// Client replaces the helper connection in tests.
	Client func(autostart bool) (desktopctl.Client, error)
	// VM and VMDir replace the `container` program and the state folder of
	// `desktop vm` in tests.
	VM    func() (vmbox.Runner, error)
	VMDir string
	// ReplayDir replaces the saved replays' directory in tests.
	ReplayDir string
}

// refusal is a helper error with the CLI's exit code and JSON code.
type refusal struct {
	e    *desktopctl.Error
	exit *clicore.Error
}

func (r refusal) Error() string                   { return r.exit.Msg }
func (r refusal) Unwrap() error                   { return r.exit }
func (r refusal) JSONErrorFields() map[string]any { return map[string]any{"code": r.e.Code} }

// cliError gives refusals exit 3, as the browser's, and an absent helper exit 4.
func cliError(err error) error {
	var e *desktopctl.Error
	if !errors.As(err, &e) {
		return err
	}
	code := 3
	if e.Code == desktopctl.CodeUnavailable || e.Code == desktopctl.CodeDriver {
		code = 4
	}
	return refusal{e: e, exit: &clicore.Error{Code: code, Msg: e.Error()}}
}

func (d Deps) call(ctx context.Context, autostart bool, req desktopctl.Request) (desktopctl.Response, error) {
	connect := d.Client
	if connect == nil {
		connect = desktopctl.NewClient
	}
	c, err := connect(autostart)
	if err != nil {
		return desktopctl.Response{}, cliError(err)
	}
	res, err := c.Call(ctx, req)
	return res, cliError(err)
}

// emit prints v as JSON with --json, else runs text.
func (d Deps) emit(out io.Writer, v any, text func()) error {
	if d.JSON != nil && d.JSON() {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	}
	text()
	return nil
}

func say(out io.Writer, format string, a ...any) { fmt.Fprintf(out, format+"\n", a...) }
