package vmbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

const (
	guestRepo   = "/work/repo"
	guestBundle = "/tmp/repo.bundle"
	maxBundle   = 512 << 20
	maxPatch    = 20 << 20
)

var commitPattern = regexp.MustCompile(`^[0-9a-f]{40,64}$`)

// CopyIn puts a clean clone of repo's HEAD into the VM: committed history only,
// no untracked files, host configuration, hooks or remotes. It returns the
// commit a later patch is taken against.
func CopyIn(ctx context.Context, r Runner, name, repo string) (string, error) {
	git := func(out io.Writer, args ...string) error {
		var errOut bytes.Buffer
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...)
		cmd.Stdout, cmd.Stderr = out, &errOut
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("git: %w: %s", err, strings.TrimSpace(errOut.String()))
		}
		return nil
	}
	var head, bundle bytes.Buffer
	if err := git(&head, "rev-parse", "--verify", "HEAD"); err != nil {
		return "", err
	}
	base := strings.TrimSpace(head.String())
	if err := git(&capped{w: &bundle, left: maxBundle}, "bundle", "create", "--quiet", "-", "HEAD"); err != nil {
		return "", err
	}
	for _, c := range []Cmd{
		{Args: execArgs(name, true, "tee", guestBundle), Stdin: &bundle, Stdout: io.Discard},
		{Args: execArgs(name, false, "git", "clone", "--quiet", guestBundle, guestRepo)},
	} {
		if err := r.Run(ctx, c); err != nil {
			return "", fmt.Errorf("copy in (a VM holds one repository): %w", err)
		}
	}
	return base, nil
}

// TakePatch writes the VM's changes since base to a new file. It is never
// applied: the content is the guest's and the user reviews it first.
func TakePatch(ctx context.Context, r Runner, name, base, path string) error {
	if !commitPattern.MatchString(base) {
		return errors.New("nothing was copied into this VM")
	}
	if err := r.Run(ctx, Cmd{Args: execArgs(name, false, "git", "-C", guestRepo, "add", "--all")}); err != nil {
		return err
	}
	patch, err := output(ctx, r, maxPatch, nil, execArgs(name, false,
		"git", "-C", guestRepo, "diff", "--cached", "--binary", "--no-ext-diff", "--no-textconv", base)...)
	if err != nil {
		return err
	}
	if len(patch) == 0 {
		return errors.New("the VM changed nothing")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(patch)
	return errors.Join(err, f.Close())
}
