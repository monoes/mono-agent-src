package vmbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Label marks our containers and networks; its value tells which state folder
// made them.
const Label = "me.monoes.vm"

// State describes the running VM. It is for this user's own commands: the VM is
// found by it, and nothing widens because of what it says.
type State struct {
	Name    string    `json:"name"`
	Network string    `json:"network,omitempty"`
	Allow   []string  `json:"allow,omitempty"`
	Expires time.Time `json:"expires"`
	// Base is the commit copied in, which a patch is taken against.
	Base string `json:"base,omitempty"`
}

var errNotRunning = errors.New("no desktop VM is running (start one with `monoagentcli desktop vm up`)")

func homeLabel(dir string) string {
	s := sha256.Sum256([]byte(filepath.Clean(dir)))
	return hex.EncodeToString(s[:8])
}

func statePath(dir string) string { return filepath.Join(dir, "state.json") }
func boxLock(dir string) string   { return filepath.Join(dir, "vm.lock") }
func takeLock(dir string) string  { return filepath.Join(dir, "takeover.lock") }

// Running returns the VM whose `up` process is alive.
func Running(dir string) (State, error) {
	var s State
	release, err := tryLock(boxLock(dir))
	if err == nil {
		release()
		return s, errNotRunning
	}
	b, err := os.ReadFile(statePath(dir))
	if err != nil || json.Unmarshal(b, &s) != nil || !strings.HasPrefix(s.Name, "mono-vm-") {
		return State{}, errNotRunning
	}
	return s, nil
}

// Save writes the state file.
func Save(dir string, s State) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp := statePath(dir) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, statePath(dir))
}

// TakeOver blocks the agent's actions while the user drives. It ends with
// release or with this process.
func TakeOver(dir string) (release func(), err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	release, err = tryLock(takeLock(dir))
	if err != nil {
		return nil, errors.New("the VM is already taken over")
	}
	return release, nil
}

type listed struct {
	ID            string `json:"id"`
	Configuration struct {
		Labels map[string]string `json:"labels"`
	} `json:"configuration"`
}

// ours runs a JSON list command and keeps the ids carrying this folder's label.
func ours(ctx context.Context, r Runner, dir string, args ...string) ([]string, error) {
	b, err := output(ctx, r, 4<<20, nil, args...)
	if err != nil {
		return nil, err
	}
	var all []listed
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, err
	}
	var out []string
	for _, l := range all {
		if l.ID != "" && l.Configuration.Labels[Label] == homeLabel(dir) {
			out = append(out, l.ID)
		}
	}
	return out, nil
}

// remove destroys every container and network this state folder made. Call it
// only while holding the VM lock.
func remove(ctx context.Context, r Runner, dir string) error {
	containers, err := ours(ctx, r, dir, "list", "--all", "--format", "json")
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range containers {
		errs = append(errs, r.Run(ctx, Cmd{Args: []string{"delete", "--force", id}}))
	}
	networks, err := ours(ctx, r, dir, "network", "list", "--format", "json")
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, id := range networks {
		errs = append(errs, r.Run(ctx, Cmd{Args: []string{"network", "delete", id}}))
	}
	return errors.Join(errs...)
}

// Down destroys the VM. Anyone may: stopping only takes away. A live `up`
// process notices and exits.
func Down(ctx context.Context, r Runner, dir string) error {
	if s, err := Running(dir); err == nil {
		return r.Run(ctx, Cmd{Args: []string{"delete", "--force", s.Name}})
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	release, err := tryLock(boxLock(dir))
	if err != nil {
		return errors.New("a VM is starting; try again")
	}
	defer release()
	return remove(ctx, r, dir)
}
