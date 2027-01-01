package chat

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/monoes/mono-agent/internal/ai"
	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/dynorg"
	"github.com/monoes/mono-agent/internal/tasks"
)

// The Mission toggle: `coder sessions settings set CONVERSATION --mission on|off`.
// On, every turn of the conversation is a confirmed mission from its first message
// (the operator's switch replaces the mission_propose click). Only the operator sets
// it, and while the conversation has an open mission session it stays on.

// missionToggleView is what `settings get` says about the toggle. Locked is the
// reason On cannot change; Available is false below the access a mission needs.
type missionToggleView struct {
	On        bool   `json:"on"`
	Locked    bool   `json:"locked"`
	SessionID int64  `json:"sessionId,omitempty"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

// missionOpenSessionID is the id of the conversation's open mission session
// (draft, running or paused), 0 when it has none.
func missionOpenSessionID(ctx context.Context, store *tasks.Store, profileID, conversationID string) (int64, error) {
	m := &dynorg.MissionConfig{Store: store, ProfileID: profileID, ConversationID: conversationID, Actor: missionActor}
	return m.OpenSessionID(ctx)
}

func missionNeedsAccess(access string) string {
	return fmt.Sprintf("a mission needs coding, workspace or full access; this chat has %s access", access)
}

// missionToggleOf reads the toggle: the stored flag, held on by an open mission session.
func missionToggleOf(ctx context.Context, store *tasks.Store, profileID string, conv ai.Conversation, stored bool) missionToggleView {
	access := conv.EffectiveAccess()
	v := missionToggleView{On: stored, Available: dynorg.MissionAccess(access)}
	if id, err := missionOpenSessionID(ctx, store, profileID, conv.ID); err != nil {
		v.On, v.Locked, v.Reason = true, true, missionUnreadableMessage(err)
	} else if id != 0 {
		v.On, v.Locked, v.SessionID = true, true, id
		v.Reason = missionLockedMessage(id)
	} else if !v.Available {
		v.Reason = missionNeedsAccess(access)
	}
	return v
}

func missionLockedMessage(session int64) string {
	return fmt.Sprintf("this chat is running a mission (session %d): stop or close that session first (`task session stop %d` or `task session close %d`; pausing keeps it open)", session, session, session)
}

// missionUnreadableMessage is why the toggle cannot be turned off when the store cannot say whether a
// mission is open: off would otherwise be allowed while a mission may be running.
func missionUnreadableMessage(err error) string {
	return fmt.Sprintf("the mission state of this chat could not be read, so the toggle stays as it is: %v", err)
}

// guardChatMode refuses a change of the mode the rules do not allow: mission and open need mission access, open also
// needs the open-ended mode to be available, and leaving a mode needs no open mission session. (A conversation with a
// message cannot change its mode at all: the lock of migration 163, see coderhost.ErrChatModeLocked.) q is the
// connection of the transaction that stores the change, so the answer holds until the change is committed: a mission
// session cannot be added in between (its creation recheck takes the same write lock, see missionCreateGuard).
func guardChatMode(ctx context.Context, q tasks.Queryer, profileID string, conv ai.Conversation, to string) error {
	if to != coderhost.ChatModeOff {
		if access := conv.EffectiveAccess(); !dynorg.MissionAccess(access) {
			return clicore.InvalidInput("%s", missionNeedsAccess(access))
		}
	}
	if to == coderhost.ChatModeOpen {
		if ok, reason := coderhost.OpenModeAvailability(); !ok {
			return clicore.InvalidInput("the open-ended chat mode is %s", reason)
		}
	}
	id, err := tasks.OpenMissionSessionIn(ctx, q, profileID, conv.ID)
	if err != nil {
		return clicore.InvalidInput("%s", missionUnreadableMessage(err))
	}
	if id != 0 {
		return clicore.InvalidInput("%s", missionLockedMessage(id))
	}
	return nil
}

// missionToggleAfterCheck, when set by a test, runs after a change of the toggle passed its check and before it is stored.
var missionToggleAfterCheck func()

// setSettingsAsOperator applies the operator's change of a conversation's settings (a --patch, --chat-mode and/or --mission)
// as one read-modify-write transaction (coderhost.UpdateSettings): the patch is applied to the settings as they
// are inside the transaction, and a change of the Mission toggle is checked there too, on the same connection,
// so no other writer's value is brought back and no mission session can appear between the check and the write.
// It returns the keys the change named.
func setSettingsAsOperator(cfg *Deps, cs *coderhost.Store, profileID, conversationID, patch, mission, chatMode, expect string) ([]string, error) {
	chat, _, closeDB, err := openChatHistory(cfg)
	if err != nil {
		return nil, err
	}
	conv, err := chat.GetConversation(conversationID, profileID)
	closeDB()
	if err != nil {
		return nil, chatStoreErr(err)
	}
	var keys []string
	_, err = cs.UpdateSettings(profileID, conversationID, func(ctx context.Context, tx *sql.Conn, cur coderhost.Settings) (coderhost.Settings, error) {
		if expect != "" && coderhost.SettingsDigest(cur) != expect {
			return cur, clicore.InvalidInput("%v", coderhost.ErrBaselineChanged)
		}
		next, k := cur, []string(nil)
		if patch != "" {
			var err error
			if next, k, err = cur.Apply([]byte(patch)); err != nil {
				return cur, clicore.InvalidInput("%v", err)
			}
		}
		if slices.Contains(k, "desktop_apps") {
			if err := guardDesktopApps(ctx, tx, profileID, conversationID, cur.DesktopApps, next.DesktopApps); err != nil {
				return cur, err
			}
		}
		if mission != "" { // the old spelling of chat_mode mission / off
			next.Mission = mission == "on"
			k = append(k, "mission")
		}
		if chatMode != "" {
			next.ChatMode = chatMode
			k = append(k, "chat_mode")
		}
		to, err := coderhost.ResolveChatMode(cur, next)
		if err != nil {
			return cur, clicore.InvalidInput("%v", err)
		}
		// The same mode needs no check, except an explicit off: the toggle is held on by a mission the card started.
		if to != cur.ChatMode || mission == "off" || chatMode == coderhost.ChatModeOff {
			if err := guardChatMode(ctx, tx, profileID, conv, to); err != nil {
				return cur, err
			}
			if missionToggleAfterCheck != nil {
				missionToggleAfterCheck()
			}
		}
		keys = k
		return next, nil
	})
	if errors.Is(err, coderhost.ErrChatModeLocked) {
		err = clicore.InvalidInput("%s", chatModeLockedMessage)
	}
	return keys, err
}

// missionCreateGuard is the recheck made inside the transaction that adds a mission session (the planner's
// mission_plan, via tasks.SessionInput.BeforeInsert). A mission that only the toggle confirmed may not start
// once the operator has turned the toggle off: the turn read it as on when it began, and a turn that is still
// running when the operator turns it off must not start a mission after all. A session the operator confirmed
// by hand (send --mission) does not depend on the toggle and is not rechecked. Refusing, not switching the
// toggle on, because the toggle is the operator's: nothing the planner does may set it.
func missionCreateGuard(profileID, conversationID string) func(context.Context, tasks.Queryer) error {
	return func(ctx context.Context, x tasks.Queryer) error {
		mode, err := coderhost.ChatModeIn(ctx, x, profileID, conversationID)
		if err != nil {
			return fmt.Errorf("the Mission toggle of this chat could not be read, so no mission starts: %w", err)
		}
		if mode != coderhost.ChatModeMission {
			return errors.New("the operator turned the Mission toggle off: no mission starts from this turn. Say so and carry on with the request without a mission")
		}
		return nil
	}
}

// chatModeOption is one choice of the selector: whether the mode can be chosen, and why not. Pending is an open mode
// whose availability has not been probed (the real probe is the operator-gated `doomsday probe`): it
// is not offered yet, and the person's action on it runs the operator-gated probe.
type chatModeOption struct {
	Mode      string `json:"mode"`
	Available bool   `json:"available"`
	Pending   bool   `json:"pending,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// chatModeView is what `settings get` says about the mode: the value, whether it is locked (the chat has a message)
// and why, and the options with the reason a disabled one is disabled.
type chatModeView struct {
	Mode    string           `json:"mode"`
	Locked  bool             `json:"locked"`
	Reason  string           `json:"reason,omitempty"`
	Options []chatModeOption `json:"options"`
}

const chatModeLockedMessage = "the chat mode is chosen before the first message and cannot change afterwards"

// chatModeOptions are the three choices at an access level: mission and open need mission access, open also needs the
// open-ended mode to be available (coderhost.OpenModeAvailability, the CHEAP check: chat paths are reachable by agents
// and never run the real probe). An open mode the cheap check lets through is Pending, not Available: the real probe is
// the operator-gated `doomsday probe`, which the app runs when the person acts on the selector.
func chatModeOptions(access string) []chatModeOption {
	needs := ""
	if !dynorg.MissionAccess(access) {
		needs = missionNeedsAccess(access)
	}
	open := chatModeOption{Mode: coderhost.ChatModeOpen, Available: false, Reason: needs}
	if needs == "" {
		if ok, reason := coderhost.OpenModeAvailability(); !ok {
			open.Reason = reason
		} else {
			open.Pending, open.Reason = true, "not checked yet"
		}
	}
	return []chatModeOption{
		{Mode: coderhost.ChatModeOff, Available: true},
		{Mode: coderhost.ChatModeMission, Available: needs == "", Reason: needs},
		open,
	}
}

func chatModeOf(ctx context.Context, db tasks.Queryer, profileID string, conv ai.Conversation, mode string) chatModeView {
	v := chatModeView{Mode: mode}
	if locked, err := coderhost.ChatModeLockedIn(ctx, db, profileID, conv.ID); err != nil {
		v.Locked, v.Reason = true, "the chat mode could not be checked, so it stays as it is: "+err.Error()
	} else if locked {
		v.Locked, v.Reason = true, chatModeLockedMessage
	}
	if v.Locked { // nothing can be chosen, so nothing is asked, not even the cheap check
		v.Options = []chatModeOption{{Mode: coderhost.ChatModeOff}, {Mode: coderhost.ChatModeMission}, {Mode: coderhost.ChatModeOpen, Reason: chatModeLockedMessage}}
		return v
	}
	v.Options = chatModeOptions(conv.EffectiveAccess())
	if mode == coderhost.ChatModeOpen {
		// This chat is the open-ended one: a run going in the profile is its own, not another, so the single-run reason is not
		// shown against it. Any other reason (access, binding, platform) stays; every other chat keeps the guard.
		for i, o := range v.Options {
			if o.Mode == coderhost.ChatModeOpen && !o.Available && strings.HasPrefix(o.Reason, coderhost.OpenRunActiveReason) {
				v.Options[i].Available, v.Options[i].Reason = true, ""
			}
		}
	}
	return v
}
