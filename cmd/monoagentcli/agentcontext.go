package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/agentctx"
	"github.com/monoes/mono-agent/internal/profiledir"
)

// agentCtxGlobalDir is ~/.monoagent, where the global instructions live.
func agentCtxGlobalDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errInvalidInput("cannot find the home folder")
	}
	return filepath.Join(home, ".monoagent"), nil
}

// agentCtxProfileDir resolves cfg.ProfileID (id or name) to <profile folder>/.monoagent.
func agentCtxProfileDir(cfg *globalConfig) (string, error) {
	dir, _, err := agentCtxProfile(cfg, false)
	return dir, err
}

// agentCtxProfile is agentCtxProfileDir, and with snapshot also the profile's
// state snapshot (counts and names only).
func agentCtxProfile(cfg *globalConfig, snapshot bool) (dir, state string, err error) {
	db, err := initDB(cfg)
	if err != nil {
		return "", "", err
	}
	defer db.Close()
	id, err := resolveProfileID(db.DB, cfg.ProfileID)
	if err != nil {
		return "", "", err
	}
	if snapshot {
		state = agentctx.Snapshot(db.DB, id)
	}
	return filepath.Join(profiledir.Root(db.DB, id), ".monoagent"), state, nil
}

// newInstructionsCmd is `instructions get|set`: the user-written layers of the
// context bundle. Without --profile it is the global layer.
func newInstructionsCmd(cfg *globalConfig) *cobra.Command {
	dir := func() (string, error) {
		if cfg.ProfileID != "" {
			return agentCtxProfileDir(cfg)
		}
		return agentCtxGlobalDir()
	}
	cmd := &cobra.Command{Use: "instructions", Short: "Read or set the instructions every chat starts with (global, or one profile with --profile)"}
	cmd.AddCommand(&cobra.Command{
		Use: "get", Short: "Print the instructions text", Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			d, err := dir()
			if err != nil {
				return err
			}
			text := agentctx.Read(d)
			if cfg.JSONOutput {
				return writeJSONTo(c.OutOrStdout(), map[string]any{"scope": scopeName(cfg), "text": text})
			}
			_, err = fmt.Fprint(c.OutOrStdout(), text)
			return err
		},
	})
	var text, file string
	set := &cobra.Command{
		Use: "set", Short: "Replace the instructions text (--text, --file, or standard input; empty clears it)", Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			// Instructions steer every later chat, so an agent must not write its own.
			if err := cfg.requireOperatorFor("coder")("change the instructions every chat starts with"); err != nil {
				return err
			}
			body := text
			switch {
			case file != "":
				b, err := io.ReadAll(io.LimitReader(mustOpen(file), agentctx.MaxLayerBytes+1))
				if err != nil {
					return errInvalidInput("reading %s: %v", file, err)
				}
				body = string(b)
			case !c.Flags().Changed("text"):
				b, err := io.ReadAll(io.LimitReader(c.InOrStdin(), agentctx.MaxLayerBytes+1))
				if err != nil {
					return errInvalidInput("reading standard input: %v", err)
				}
				body = string(b)
			}
			d, err := dir()
			if err != nil {
				return err
			}
			if err := agentctx.Write(d, body); err != nil {
				return errInvalidInput("%v", err)
			}
			if cfg.JSONOutput {
				return writeJSONTo(c.OutOrStdout(), map[string]any{"scope": scopeName(cfg), "bytes": len(body)})
			}
			_, err = fmt.Fprintf(c.OutOrStdout(), "saved %d bytes (%s)\n", len(body), scopeName(cfg))
			return err
		},
	}
	set.Flags().StringVar(&text, "text", "", "the instructions text")
	set.Flags().StringVar(&file, "file", "", "read the instructions from this file")
	cmd.AddCommand(set)
	cmd.AddCommand(&cobra.Command{
		Use: "edit", Short: "Edit the instructions in $VISUAL or $EDITOR", Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if err := cfg.requireOperatorFor("coder")("change the instructions every chat starts with"); err != nil {
				return err
			}
			editor := os.Getenv("VISUAL")
			if editor == "" {
				editor = os.Getenv("EDITOR")
			}
			if strings.TrimSpace(editor) == "" {
				return errInvalidInput("set $VISUAL or $EDITOR, or use `instructions set`")
			}
			d, err := dir()
			if err != nil {
				return err
			}
			body, err := editInstructions(editor, agentctx.Read(d), c.OutOrStdout(), c.ErrOrStderr())
			if err != nil {
				return errInvalidInput("%v", err)
			}
			if err := agentctx.Write(d, body); err != nil {
				return errInvalidInput("%v", err)
			}
			_, err = fmt.Fprintf(c.OutOrStdout(), "saved %d bytes (%s)\n", len(body), scopeName(cfg))
			return err
		},
	})
	return cmd
}

// editInstructions runs editor (a command line, split on spaces) on a private
// temporary copy of text and returns what it left there. The editor is the
// operator's own choice from their environment; the command is operator-only.
func editInstructions(editor, text string, stdout, stderr io.Writer) (string, error) {
	tmp, err := os.MkdirTemp("", "monoagent-instructions-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	path := filepath.Join(tmp, agentctx.InstructionsFile)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		return "", err
	}
	parts := strings.Fields(editor)
	cmd := exec.Command(parts[0], append(parts[1:], path)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, stdout, stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("the editor failed: %v (nothing was saved)", err)
	}
	b, err := io.ReadAll(io.LimitReader(mustOpen(path), agentctx.MaxLayerBytes+1))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func scopeName(cfg *globalConfig) string {
	if cfg.ProfileID != "" {
		return "profile"
	}
	return "global"
}

func mustOpen(path string) io.Reader {
	f, err := os.Open(path)
	if err != nil {
		return errReader{err}
	}
	return f
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

// newContextCmd is `context show`: the bundle a chat of this kind would start
// with for the profile, and the size of each layer. It needs --profile (the
// profile gate demands it) and changes nothing.
func newContextCmd(cfg *globalConfig) *cobra.Command {
	cmd := &cobra.Command{Use: "context", Short: "Show what a chat starts with"}
	var kind, repo string
	show := &cobra.Command{
		Use: "show", Short: "Print the resolved context bundle with each layer's size", Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			pd, state, err := agentCtxProfile(cfg, true)
			if err != nil {
				return err
			}
			gd, err := agentCtxGlobalDir()
			if err != nil {
				return err
			}
			b, err := agentctx.Resolve(agentctx.Options{Kind: kind, GlobalDir: gd, ProfileDir: pd, RepoDir: repo, State: state})
			if err != nil {
				return errInvalidInput("%v", err)
			}
			if cfg.JSONOutput {
				return writeJSONTo(c.OutOrStdout(), b)
			}
			w := c.OutOrStdout()
			for _, l := range b.Layers {
				fmt.Fprintf(w, "# %s (%s, ~%d tokens%s)\n", l.Name, l.Source, l.Tokens, map[bool]string{true: ", cut at the size limit"}[l.Truncated])
			}
			_, err = fmt.Fprintf(w, "\n%s\n", b.Prompt())
			return err
		},
	}
	show.Flags().StringVar(&kind, "kind", agentctx.KindChat, "chat kind: chat, coder or org")
	show.Flags().StringVar(&repo, "repo", "", "coder chats: the folder whose AGENTS.md / CLAUDE.md is read")
	cmd.AddCommand(show)
	return cmd
}
