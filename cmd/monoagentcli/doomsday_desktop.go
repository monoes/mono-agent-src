package main

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"time"

	chatcli "github.com/monoes/mono-agent/internal/cli/chat"
	"github.com/monoes/mono-agent/internal/cli/desktop"
	doomsdaycli "github.com/monoes/mono-agent/internal/cli/doomsday"
	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/desktopctl"
	"github.com/monoes/mono-agent/internal/secrets"
	"github.com/monoes/mono-agent/internal/testmode"
)

// The open-ended run's desktop grant: the launcher of `doomsday run|start
// --desktop`, and the coder host's keeper of it.

const desktopKeeperTick = 15 * time.Second

func desktopLauncher(cfg *globalConfig) doomsdaycli.DesktopLauncher {
	return &desktop.Launcher{
		Keeper: func() (int, error) {
			d := chatDeps(cfg)
			return chatcli.DesktopKeeperPID(&d)
		},
		ReadVault: func(ctx context.Context, name string) (string, error) {
			db, err := initDB(cfg)
			if err != nil {
				return "", err
			}
			defer db.Close()
			return desktopSecret(ctx, db.DB, cfg.ProfileID, name)
		},
	}
}

// desktopSecret is the value the helper types for a vault entry: its password
// field, or its only field.
func desktopSecret(ctx context.Context, db *sql.DB, profile, name string) (string, error) {
	entries, err := secrets.List(ctx, db, profile)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if e.Name != name {
			continue
		}
		fields, _, err := secrets.DecryptFields(ctx, db, profile, e.ID)
		if err != nil {
			return "", err
		}
		if v := fields["password"]; v != "" {
			return v, nil
		}
		if len(fields) == 1 {
			for _, v := range fields {
				if v != "" {
					return v, nil
				}
			}
		}
		return "", errors.New("it has no field named password and more than one field")
	}
	return "", errors.New("no such secret")
}

// startDesktopKeeper makes the coder host name its turn processes to the helper
// and keep the grant while the run runs. It never starts the helper, and with
// no grant it does nothing.
func startDesktopKeeper(h *coderhost.Host, db *sql.DB) (stop func()) {
	client, err := desktopctl.NewClient(false)
	if err != nil || testmode.On {
		return func() {} // no desktop control on this system
	}
	call := func(ctx context.Context, req desktopctl.Request) (desktopctl.Response, error) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		return client.Call(ctx, req)
	}
	k := &desktopctl.Keeper{PID: os.Getpid(), Call: call,
		Running: func(ctx context.Context, run desktopctl.GrantRun) (bool, error) {
			return doomsdaycli.DesktopRunRunning(ctx, db, run)
		}}
	chatcli.OnTurnProcess(h, func(profile, conversation string, pid int) {
		ctx := context.Background()
		if role, run, err := doomsdaycli.DesktopRole(ctx, db, profile, conversation); err == nil {
			k.Started(ctx, role, conversation, run, pid)
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		t := time.NewTicker(desktopKeeperTick)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				k.Tick(ctx)
			}
		}
	}()
	return cancel
}
