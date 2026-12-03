package chat

import (
	"context"
	"fmt"
	"strconv"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/ai"
	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/tasks"
)

// `coder sessions`: the persistent view of coder conversations and the way to
// drive them from a terminal, the app or (later) another session. send, stop,
// pause and resume are the operator's: an agent can't start a full-access turn.

func newCoderSessionsCmd(cfg *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sessions",
		Short: "Coder sessions that keep running after the app closes",
		Long: "A session is a coder conversation the coder host carries on: `send` queues a message (the host starts " +
			"the turn, or waits until the running one ends), `stop` ends the running turn, `pause` keeps new turns " +
			"from starting and `resume` lifts that. Turns run unattended: the access level of the conversation is the " +
			"only limit, so `list` shows it.",
	}
	cmd.AddCommand(newCoderSessionsListCmd(cfg), newCoderSessionsSendCmd(cfg), newCoderSessionsSteerCmd(cfg), newCoderSessionsCommandCmd(cfg), newCoderSessionsSettingsCmd(cfg),
		newCoderSessionsSpawnCmd(cfg), newCoderSessionsStatusCmd(cfg),
		newCoderSessionsControlCmd(cfg, coderhost.KindStop, "Stop the session's running turn"),
		newCoderSessionsControlCmd(cfg, coderhost.KindPause, "Start no new turn until resumed (a running turn finishes)"),
		newCoderSessionsControlCmd(cfg, coderhost.KindResume, "Lift a pause"))
	cmd.AddCommand(newCoderSessionsDecisionsCmd(cfg), newCoderSessionsQuestionsCmd(cfg),
		newCoderSessionsParkCmd(cfg), newCoderSessionsRecordCmd(cfg), newCoderSessionsMissionChildrenCmd(cfg), newCoderSessionsBudgetCmd(cfg), newCoderSessionsSpawnIntentsCmd(cfg), newCoderSessionsChatModesCmd(cfg))
	return cmd
}

type sessionRow struct {
	coderhost.Session
	Access  string `json:"access"`
	Cwd     string `json:"cwd"`
	Waiting int    `json:"waitingCommands"`
	// ChatMode is the conversation's mode: off, mission or open.
	ChatMode string `json:"chatMode"`
	// Boss marks the conversation of a run's recorded boss.
	Boss bool `json:"boss,omitempty"`
}

func newCoderSessionsListCmd(cfg *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the sessions the host knows, most recently changed first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, profileID, closeDB, err := openChatHistory(cfg)
			if err != nil {
				return err
			}
			defer closeDB()
			db, err := cfg.OpenDB()
			if err != nil {
				return err
			}
			defer db.Close()
			cs := coderhost.NewStore(db.DB)
			sessions, err := cs.ListSessions(profileID)
			if err != nil {
				return err
			}
			visible, verr := visibleToToken(cfg) // with a session token: the caller's own tree only
			if verr != nil {
				return verr
			}
			rows := []sessionRow{}
			for _, s := range sessions {
				if visible != nil && !visible(s.ConversationID) {
					continue
				}
				r := sessionRow{Session: s, Waiting: cs.PendingFor(s.ProfileID, s.ConversationID), ChatMode: coderhost.ChatModeOff}
				r.Boss, _ = tasks.IsBossConversation(cmd.Context(), db.DB, s.ProfileID, s.ConversationID)
				if m, err := cs.ChatMode(s.ProfileID, s.ConversationID); err == nil {
					r.ChatMode = m
				}
				if conv, err := store.GetConversation(s.ConversationID, profileID); err == nil {
					r.Access, r.Cwd = string(conv.Access), conv.Cwd
				}
				rows = append(rows, r)
			}
			if cfg.JSONOutput() {
				return printQueueJSON(cmd, map[string]any{"host": hostStatus(cfg), "sessions": rows})
			}
			for _, r := range rows {
				boss := ""
				if r.Boss { // the text list marks a run's boss as the JSON does (#1746)
					boss = " boss=true"
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s  %-12s access=%s mode=%s unattended=%v waiting=%d%s  %s\n", r.ConversationID, r.State, r.Access, r.ChatMode, r.Unattended, r.Waiting, boss, r.Cwd)
			}
			return nil
		},
	}
	clicore.WithJSONErrors(cfg.JSONOutput, cmd)
	return cmd
}

// coderConversation checks that id is a coder conversation of the profile.
func coderConversation(cfg *Deps, id string) (string, error) {
	store, profileID, closeDB, err := openChatHistory(cfg)
	if err != nil {
		return "", err
	}
	defer closeDB()
	conv, err := store.GetConversation(id, profileID)
	if err != nil {
		return "", chatStoreErr(err)
	}
	if conv.Scoped() {
		return "", clicore.InvalidInput("conversation %s is not a coder conversation", id)
	}
	return profileID, nil
}

// dynamicOrgNotice is said when a mission or an open-ended run switched Dynamic org on for a solo chat.
const dynamicOrgNotice = "Dynamic org was switched on for this chat because a mission needs it"

// ensureDynamicOrgForMission switches a solo chat to Dynamic org (the mission tools are wired only for a Dynamic org
// turn, so a mission on a solo chat would plan in prose). It goes through setOrgMode, as `chat history set-org` does.
// Callers are operator-gated: an agent never reaches it. It reports whether it switched.
func ensureDynamicOrgForMission(cfg *Deps, id string) (bool, error) {
	store, profileID, closeDB, err := openChatHistory(cfg)
	if err != nil {
		return false, err
	}
	conv, err := store.GetConversation(id, profileID)
	closeDB()
	if err != nil {
		return false, chatStoreErr(err)
	}
	if conv.OrgMode == ai.OrgModeDynamic {
		return false, nil
	}
	if err := clicore.RequireOperator(cfg.RequireOperator, "switch Dynamic org on for a mission"); err != nil {
		return false, err
	}
	if _, err := setOrgMode(cfg, id, ai.OrgModeDynamic); err != nil {
		return false, err
	}
	return true, nil
}

// enqueue queues one command for the host, starting the host first when asked.
func enqueue(cfg *Deps, c coderhost.Command, startHost bool) (coderhost.Command, error) {
	out, _, err := enqueueStarting(cfg, c, startHost)
	return out, err
}

// enqueueStarting is enqueue that also says whether it started a host.
func enqueueStarting(cfg *Deps, c coderhost.Command, startHost bool) (out coderhost.Command, hostStarted bool, err error) {
	out = c
	queue := func() (bool, error) {
		db, err := cfg.OpenDB()
		if err != nil {
			return false, err
		}
		defer db.Close()
		got, err := coderhost.NewStore(db.DB).Enqueue(c)
		if err != nil {
			return false, clicore.InvalidInput("%v", err)
		}
		out = got
		return true, nil
	}
	if startHost && c.Kind == coderhost.KindSend { // stop, pause and resume are not turn dispatches: they must reach a stale host that runs the turn, and never start one
		hostStarted, err = SendStartingHost(cfg, queue)
		return out, hostStarted, err
	}
	_, err = queue()
	return out, false, err
}

// SendStartingHost runs queue, which queues a send for the coder host, the way `coder sessions send` does: a stale host is
// stopped first (ensureCurrentHost; when it cannot be, nothing is queued), and once queue says it queued the send a host is
// started if none runs. It says whether it started one. The operator's approve and resume of a mission queue their lead's
// next turn through it.
func SendStartingHost(cfg *Deps, queue func() (queued bool, err error)) (hostStarted bool, err error) {
	if err := ensureCurrentHost(cfg); err != nil {
		return false, err
	}
	queued, err := queue()
	if err != nil || !queued {
		return false, err
	}
	return ensureHostStarted(cfg)
}

func newCoderSessionsSendCmd(cfg *Deps) *cobra.Command {
	var turn string
	var attach []string
	var noHost, mission bool
	cmd := &cobra.Command{
		Use:   "send CONVERSATION MESSAGE",
		Short: "Queue a message; the host starts the turn when the session is free",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if sessionTokenFromEnv() != "" { // a master's turn: its descendants only
				return masterSend(cfg, cmd, args[0], args[1], attach, mission)
			}
			if err := clicore.RequireOperator(cfg.RequireOperator, "send to a coder session, which starts a full-access turn"); err != nil {
				return err
			}
			if mission {
				// the flag confirms a mission for the user: an agent cannot confirm its own
				if err := clicore.RequireOperator(cfg.RequireOperator, "confirm a mission (--mission)"); err != nil {
					return err
				}
			}
			profileID, err := coderConversation(cfg, args[0])
			if err != nil {
				return err
			}
			if err := refuseBossConversation(cmd.Context(), cfg, profileID, args[0]); err != nil {
				return err
			}
			orgSwitched := false
			if mission {
				if orgSwitched, err = ensureDynamicOrgForMission(cfg, args[0]); err != nil {
					return err
				}
			}
			atts, err := attachmentSources(attach)
			if err != nil {
				return err
			}
			if turn == "" {
				turn = "t-" + uuid.NewString()
			}
			// A mission send is queued marked as one, then its confirmation is recorded for
			// that command: a mission send never runs without it (the host fails it instead),
			// and the record is revoked if the command is cancelled, expires or fails.
			session := int64(0)
			if mission {
				if session, err = openMissionSessionID(context.Background(), cfg, profileID, args[0]); err != nil {
					return fmt.Errorf("the mission state of this chat could not be read: %w", err)
				}
			}
			c, hostStarted, qerr := enqueueStarting(cfg, coderhost.Command{ProfileID: profileID, ConversationID: args[0], Kind: coderhost.KindSend, TurnID: turn, Message: args[1], Attachments: atts, WantsMission: mission}, !noHost)
			if mission && c.ID > 0 { // queued, even if starting the host failed afterwards
				if err := confirmMission(cfg, c, session); err != nil {
					failQueuedMission(cfg, c.ID, "mission confirmation could not be recorded: send again")
					return err
				}
			}
			if qerr != nil {
				if mission && c.ID > 0 {
					return fmt.Errorf("the mission send was queued as command %d with its confirmation and runs when a coder host does; the host could not be started: %w", c.ID, qerr)
				}
				return qerr
			}
			out := map[string]any{"commandId": c.ID, "conversationId": c.ConversationID, "turnId": c.TurnID, "hostStarted": hostStarted}
			if orgSwitched {
				out["dynamicOrgSwitchedOn"] = true
				out["notice"] = dynamicOrgNotice
			}
			return printQueueJSON(cmd, out)
		},
	}
	cmd.Flags().StringVar(&turn, "turn", "", "Turn id (default: a new one)")
	cmd.Flags().StringArrayVar(&attach, "attach", nil, "A file to attach to the turn (repeatable)")
	cmd.Flags().BoolVar(&mission, "mission", false, "The user confirmed a mission for this turn: records a single-use confirmation the host's turn verifies (operator only)")
	_ = cmd.Flags().MarkHidden("mission")
	cmd.Flags().BoolVar(&noHost, "no-host", false, "Queue only; do not start the host (also skips the check that a running host is current: a stale host fails the command)")
	clicore.WithJSONErrors(cfg.JSONOutput, cmd)
	return cmd
}

func newCoderSessionsControlCmd(cfg *Deps, kind coderhost.Kind, short string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   string(kind) + " CONVERSATION",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if sessionTokenFromEnv() != "" { // a master's turn: its descendants only
				return masterControl(cfg, cmd, args[0], kind)
			}
			if err := clicore.RequireOperator(cfg.RequireOperator, string(kind)+" a coder session"); err != nil {
				return err
			}
			profileID, err := coderConversation(cfg, args[0])
			if err != nil {
				return err
			}
			c, err := enqueue(cfg, coderhost.Command{ProfileID: profileID, ConversationID: args[0], Kind: kind}, true)
			if err != nil {
				return err
			}
			running := hostRunning(cfg)
			if !running {
				fmt.Fprintf(cmd.ErrOrStderr(), "warning: no coder host is running, so this %s waits in the queue until one starts; a turn that is still running is not affected until then\n", kind)
			}
			return printQueueJSON(cmd, map[string]any{"commandId": c.ID, "conversationId": c.ConversationID, "kind": kind, "hostRunning": running})
		},
	}
	clicore.WithJSONErrors(cfg.JSONOutput, cmd)
	return cmd
}

// newCoderSessionsCommandCmd reports how one queued command ended: the app asks
// it for a send whose turn never appeared, to show the reason.
func newCoderSessionsCommandCmd(cfg *Deps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "command ID",
		Short: "Show a queued command: pending, done, or failed with the reason",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil || id <= 0 {
				return clicore.InvalidInput("%q is not a command id", args[0])
			}
			db, err := cfg.OpenDB()
			if err != nil {
				return err
			}
			defer db.Close()
			c, ok, err := coderhost.NewStore(db.DB).GetCommand(id)
			if err != nil {
				return err
			}
			visible, verr := visibleToToken(cfg)
			if verr != nil {
				return verr
			}
			// with a session token a command of a session outside its tree reads as no command at all
			if !ok || c.ProfileID != cfg.ProfileID() || (visible != nil && !visible(c.ConversationID)) {
				return clicore.NotFound("no command %d", id)
			}
			c.Message, c.Attachments = "", nil // the message is the caller's own; the status is what is asked for
			return printQueueJSON(cmd, c)
		},
	}
	clicore.WithJSONErrors(cfg.JSONOutput, cmd)
	return cmd
}
