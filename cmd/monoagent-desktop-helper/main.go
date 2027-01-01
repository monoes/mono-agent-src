// Command monoagent-desktop-helper is the process inside the desktop helper app:
// the only one that holds the macOS permissions. It is started with `open` or
// by launchd and serves a unix socket. Keep it small: rebuilding the ad-hoc
// signed binary makes macOS ask for both grants again.
//
// It reads no policy from its environment or arguments.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/desktopctl/agentdesktop"
	"github.com/monoes/mono-agent/internal/desktopctl/websites"
	"github.com/monoes/mono-agent/internal/vmbox"
)

// mode is set at build time: "dev" builds the user-writable development
// helper. Anything else runs only from the root-owned install, so that a copy
// of it, which keeps the macOS grants, cannot be pointed at rules the user's
// own processes can write.
var mode = "release"

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	home, err := desktopctl.Home()
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	paths := desktopctl.PathsUnder(home)
	dev := mode == "dev"
	rulesPath, owner := desktopctl.SystemRulesPath(), 0
	if dev {
		rulesPath, owner = paths.DevRules, os.Getuid()
	} else if exe != desktopctl.SystemHelper() || !rootOwned(exe) {
		return errors.New("this helper runs only from its root-owned install at " + desktopctl.SystemHelper())
	}
	if err := os.MkdirAll(paths.Dir, 0o700); err != nil {
		return err
	}
	// Listening first: a second copy must not disturb the first one's state.
	l, err := desktopctl.Listen(paths.Socket)
	if err != nil {
		return err
	}
	defer l.Close()
	record, err := desktopctl.OpenRecord(paths.Record)
	if err != nil {
		return err
	}
	_ = os.RemoveAll(paths.DriverState) // nothing from an earlier run is believed
	pin := agentdesktop.Pins[runtime.GOOS+"/"+runtime.GOARCH]
	driverDir := filepath.Dir(exe)
	if runtime.GOOS == "darwin" {
		driverDir = filepath.Join(driverDir, "..", "Resources")
	}
	driver, err := agentdesktop.New(driverDir, pin.Files, paths.DriverState, home)
	if err != nil {
		return err
	}
	broker := &desktopctl.Broker{
		Driver: driver, Asker: desktopctl.NewAsker(), System: desktopctl.NewSystem(), Record: record, Paths: paths, Dev: dev,
		Rules: func() (desktopctl.Rules, error) { return desktopctl.LoadRules(rulesPath, owner) },
	}
	grants := desktopctl.EnableRunGrants(broker, desktopctl.NewProcs())
	grants.Awake = desktopctl.KeepAwake
	go func() {
		for {
			time.Sleep(15 * time.Second)
			grants.Sweep()
		}
	}()
	vm := vmbox.Routed{Dir: filepath.Join(home, ".monoagent", "vm"), StopFile: paths.StopFile}
	broker.DriverFor = func(c desktopctl.Caller) desktopctl.Driver {
		if c.VM {
			return vm
		}
		return driver
	}
	runs := &desktopctl.RunLog{}
	broker.OnAct, broker.History = runs.Add, runs.Of
	broker.Sites = websites.Gate(filepath.Join(home, ".monoagent", "monoagent.db"))
	broker.Unblocked = websites.Unblocked(filepath.Join(home, ".monoagent", "monoagent.db"))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if keys := stopKeys(); keys != nil {
		watch := broker.StopKeyWatcher(keys, stopKeyLog(filepath.Join(home, ".monoagent", "desktop", "stopkey.log")))
		ticker := time.NewTicker(desktopctl.StopKeyInterval)
		defer ticker.Stop()
		go watch(ctx, ticker.C)
		broker.OnRegister = requestKeyAccess
	}
	go func() {
		for {
			desktopctl.SweepShots(paths.Shots, time.Now())
			time.Sleep(time.Hour)
		}
	}()
	go func() { <-ctx.Done(); l.Close() }()
	return broker.Serve(ctx, l)
}

// stopKeyLog appends one line per Esc the stop key saw.
func stopKeyLog(path string) func(string, ...any) {
	return func(format string, args ...any) {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		defer f.Close()
		fmt.Fprintf(f, time.Now().Format(time.RFC3339Nano)+" "+format+"\n", args...)
	}
}
