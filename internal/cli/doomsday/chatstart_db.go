package doomsday

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/monoes/mono-agent/internal/coderhost"
	"github.com/monoes/mono-agent/internal/daemonhb"
	"github.com/monoes/mono-agent/internal/tasks"
)

// DBChatStart is the ChatStarter over the profile's database. The first turn is not this package's to queue (it belongs to the
// chat commands): Queue is handed in by the CLI wiring.
type DBChatStart struct {
	Open    func() (*sql.DB, func(), error)
	Profile func() string
	// LockPath is the profile's start lock file (nil: the lock cannot be taken and every start is refused).
	LockPath func() string
	Queue    func(ctx context.Context, bossConversation string, in FirstTurn) error
}

// Lock takes the start lock without waiting: a second start of the profile gets daemonhb.ErrHeld.
func (s DBChatStart) Lock(context.Context) (func(), error) {
	if s.LockPath == nil {
		return nil, errors.New("this install has no start lock")
	}
	return daemonhb.LockFile(s.LockPath())
}

// MakeBoss is makeBoss: it reuses the chat's unstamped boss, so a start repeated after a dead one makes no second.
func (s DBChatStart) MakeBoss(ctx context.Context, chat, goal string) (BossRef, error) {
	db, closeDB, err := s.Open()
	if err != nil {
		return BossRef{}, err
	}
	defer closeDB()
	return makeBoss(ctx, db, s.Profile(), strings.TrimSpace(chat), goal)
}

// SetBossBudget sets the exact budget, 0 included: a reused boss must not keep the ceiling of an earlier attempt. The run's
// budget is the boss session's (tasks.RunBudget: it counts the boss, its sessions and the judge), and the same amount is the
// cap of the boss's coder session, so its turns run under what is left of it. Both are written in one transaction, and
// restore puts back what both held before (for a start whose run was not entered).
func (s DBChatStart) SetBossBudget(ctx context.Context, session int64, usd float64) (restore func(context.Context) error, err error) {
	var taskBefore, coderBefore float64
	if err := s.setBossBudgets(ctx, session, usd, usd, &taskBefore, &coderBefore); err != nil {
		return nil, err
	}
	return func(ctx context.Context) error {
		return s.setBossBudgets(ctx, session, taskBefore, coderBefore, nil, nil)
	}, nil
}

// setBossBudgets sets the boss session's budget to task and its coder session's cap to coder in one transaction, and
// reports what they were before when asked.
func (s DBChatStart) setBossBudgets(ctx context.Context, session int64, task, coder float64, taskBefore, coderBefore *float64) error {
	db, closeDB, err := s.Open()
	if err != nil {
		return err
	}
	defer closeDB()
	_, err = tasks.NewStore(db).UpdateSessionWith(ctx, s.Profile(), session, tasks.SessionUpdate{BudgetUSD: &task}, bossActor,
		func(ctx context.Context, x tasks.Queryer, before tasks.Session) error {
			if before.ConversationID == "" {
				return errors.New("the boss session has no conversation, so its turns cannot be capped")
			}
			prev, err := coderhost.NewStore(db).SetBudgetTx(ctx, x, s.Profile(), before.ConversationID, coder)
			if err == nil && taskBefore != nil {
				*taskBefore, *coderBefore = before.BudgetUSD, prev
			}
			return err
		})
	return err
}

// EndBoss stops the boss session and archives it, by the store's own guarded paths (no raw write). A session that is already
// stopped or archived is not an error, so a repeated cleanup is safe.
func (s DBChatStart) EndBoss(ctx context.Context, session int64) error {
	db, closeDB, err := s.Open()
	if err != nil {
		return err
	}
	defer closeDB()
	ts := tasks.NewStore(db)
	if _, err := ts.StopSession(ctx, s.Profile(), session, bossActor); err != nil && !errors.Is(err, tasks.ErrNotReady) {
		return err
	}
	se, err := ts.GetSession(ctx, s.Profile(), session, bossActor)
	if err != nil {
		return err
	}
	if se.Archived {
		return nil
	}
	_, err = ts.ArchiveSession(ctx, s.Profile(), session, bossActor)
	return err
}

// QueueFirstTurn hands the first turn to the chat commands' queue.
func (s DBChatStart) QueueFirstTurn(ctx context.Context, bossConversation string, in FirstTurn) error {
	if s.Queue == nil {
		return errors.New("this install cannot queue the boss's first turn")
	}
	return s.Queue(ctx, bossConversation, in)
}

// BossConversation is the conversation of a boss session, for `start --boss-session`.
func (s DBChatStart) BossConversation(ctx context.Context, session int64) (string, error) {
	db, closeDB, err := s.Open()
	if err != nil {
		return "", err
	}
	defer closeDB()
	se, err := tasks.NewStore(db).GetSession(ctx, s.Profile(), session, bossActor)
	if err != nil {
		return "", err
	}
	if se.ConversationID == "" {
		return "", errors.New("the boss session has no conversation")
	}
	return se.ConversationID, nil
}
