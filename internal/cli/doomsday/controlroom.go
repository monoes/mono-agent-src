package doomsday

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/monoes/mono-agent/internal/cli/clicore"
	"github.com/monoes/mono-agent/internal/doomsday/store"
)

// The read-only verbs of the control room (see controlroom_types.go for the contract). They carry the same gate as the
// verbs that act: the feed shows the internals of a run, so an agent, a marker or a coder turn is refused as
// operator_only. They never write, and never start, approve, pause, resume or grant anything.

// now is the clock of generated_at; a test replaces it.
var now = time.Now

// readView asks the engine for the snapshot. unavailable is the reason of available:false ("" when there is a view);
// code is the error_code when that reason is "error". A failure to read is never the mode off: err is then non-nil and
// the caller prints the error document before returning it.
func (d Deps) readView(ctx context.Context, q store.ViewQuery) (v store.View, unavailable, code string, err error) {
	v, _, unavailable, code, err = d.readViewOf(ctx, q)
	return v, unavailable, code, err
}

// readViewOf is readView that also returns the engine it read through, so the overview can read more of the same run.
func (d Deps) readViewOf(ctx context.Context, q store.ViewQuery) (v store.View, eng Engine, unavailable, code string, err error) {
	eng = d.statusEngine()
	v, unavailable, code, err = viewOf(ctx, eng, q)
	return v, eng, unavailable, code, err
}

func viewOf(ctx context.Context, eng Engine, q store.ViewQuery) (v store.View, unavailable, code string, err error) {
	vr, ok := eng.(ViewReader)
	if !ok {
		return store.View{}, ReasonOff, "", nil
	}
	v, err = vr.ReadView(ctx, q)
	switch {
	case err == nil:
		return v, "", "", nil
	case errors.Is(err, ErrOff):
		return store.View{}, ReasonOff, "", nil
	case errors.Is(err, store.ErrNoRun):
		return store.View{}, ReasonNoRun, "", nil
	case errors.Is(err, store.ErrUnverifiable):
		// The run or charter row does not verify: report the badge, nothing else.
		return store.View{Chain: store.ChainState{Reason: store.ReasonDoesNotVerify}}, "", "", nil
	case errors.Is(err, ErrUnreadable):
		return store.View{}, ReasonError, ErrCodeDBUnavailable, err
	case errors.Is(err, store.ErrViewTimeout):
		return store.View{}, ReasonError, ErrCodeReadTimeout, err
	}
	return store.View{}, ReasonError, ErrCodeReadFailed, err
}

func (d Deps) newOverview() *cobra.Command {
	return &cobra.Command{
		Use:   "overview",
		Short: "Control room: the run's state, tree clusters, spend and integrity (read-only)",
		Long: "Control room: the run's state, tree clusters, spend and integrity (read-only; available:false when the mode is off, " +
			"there is no run, or the read failed: reason error and a non-zero exit). integrity.chain_verified is yes only when the audit " +
			"chain verified AND its head is consistent with the stop witness (not \"latest\": rolling back both the database and the " +
			"witness file to an older matching pair also reads yes; the read itself creates and migrates nothing and never creates monoagent.db, but process start may create automations/index.json, .lock and .claude_init in a fresh HOME and the operator gate may still touch the database file). " +
			"Limits of the off state: deleting the witness AND the database (or the doomsday tables) reads off while a run may be live; a witness left behind after a manual database reset makes that profile read db_unavailable until its witness directory is removed; unanchored means consistent but not compared with the witness " +
			"(not healthy). Spend totals are not authenticated (spend.counters_authenticated is false). " + clicore.OperatorOnlyHelp,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := d.operatorGate("read the open-ended run's control room"); err != nil {
				return err
			}
			v, eng, why, code, err := d.readViewOf(cmd.Context(), store.ViewQuery{FeedLimit: 1})
			o := unavailableOverview(why, code)
			if why == "" {
				o = BuildOverview(v, now().Unix())
				if d.ModelSpend != nil && o.Run != nil { // a reading apart from the verified view: an unreadable one is left out and never fails the overview
					if ms, merr := d.ModelSpend(cmd.Context()); merr == nil {
						o.ModelSpend = ms
					}
				}
				d.addRunDetail(cmd.Context(), eng, v, &o)
			}
			if perr := printControlRoom(cmd.OutOrStdout(), d.json(), o, func(w io.Writer) { overviewText(w, o) }); perr != nil {
				return perr
			}
			return reportedRead(err) // a failed read is the document above AND a non-zero exit, and nothing after it
		},
	}
}

func (d Deps) newFeed() *cobra.Command {
	var before int64
	var limit int
	c := &cobra.Command{
		Use:   "feed",
		Short: "Control room: the decision feed, newest first, redacted (read-only)",
		Long: "Control room: the decision feed, newest first. Rows show the class, amounts and references of a decision, never " +
			"its text. Read-only (the read creates and migrates nothing and never creates monoagent.db; process start may create automations/index.json, .lock and .claude_init in a fresh HOME); available:false when the mode is off, there is no run, or the read failed (reason error, non-zero exit). " +
			"Deleting the witness AND the database reads off while a run may be live; a witness left after a manual database reset reads db_unavailable until its witness directory is removed. " + clicore.OperatorOnlyHelp,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := d.operatorGate("read the open-ended run's decision feed"); err != nil {
				return err
			}
			if before < 0 || limit < 0 || limit > store.MaxFeedLimit {
				return clicore.InvalidInput("--limit must be 1..%d and --before not negative", store.MaxFeedLimit)
			}
			v, why, code, err := d.readView(cmd.Context(), store.ViewQuery{FeedBefore: before, FeedLimit: limit})
			p := unavailableFeed(why, code)
			if why == "" {
				p = BuildFeed(v, now().Unix())
			}
			if perr := printControlRoom(cmd.OutOrStdout(), d.json(), p, func(w io.Writer) { feedText(w, p) }); perr != nil {
				return perr
			}
			return reportedRead(err)
		},
	}
	c.Flags().Int64Var(&before, "before", 0, "Page cursor: only rows with a lower seq (next_before of the previous page)")
	c.Flags().IntVar(&limit, "limit", store.DefaultFeedLimit, "Rows per page (1..200)")
	return c
}

// addRunDetail adds the finish and the goal to an overview whose chain is consistent, and says whether the run needs the
// person. Both are readings beside the verified view: an unreadable goal is left out, and an unreadable finish of a
// finishing run is state unknown (it still needs the person); neither fails the overview.
func (d Deps) addRunDetail(ctx context.Context, eng Engine, v store.View, o *Overview) {
	if r, ok := eng.(runDetailReader); ok && o.Run != nil && v.Chain.Verified {
		o.Finish, _ = r.FinishOf(ctx, v.Run)
		if g, err := r.GoalOf(ctx, v.Run.Generation); err == nil {
			if d.ReadStrategyReader != nil {
				if sr := d.ReadStrategyReader(); sr != nil {
					if sv, err := sr.ReadStatus(ctx, v.Run.Generation); err == nil && sv.Progress != nil {
						g.Progress = sv.Progress
					}
				}
			}
			o.Goal = g
		}
	}
	o.NeedsAttention = needsAttention(*o)
}

// reportedRead marks a failed read as already reported: its document is on stdout, so main adds no second one.
func reportedRead(err error) error {
	if err == nil {
		return nil
	}
	return clicore.Reported{Err: err}
}

func printControlRoom(out io.Writer, asJSON bool, doc any, text func(io.Writer)) error {
	if asJSON {
		return json.NewEncoder(out).Encode(doc)
	}
	text(out)
	return nil
}

func overviewText(w io.Writer, o Overview) {
	if !o.Available {
		fmt.Fprintf(w, "no control room (%s%s)\n", o.Reason, errSuffix(o.ErrorCode))
		return
	}
	fmt.Fprintf(w, "run %s: %s; chain verified: %s\n", o.Run.RunID, o.Run.State, o.Integrity.ChainVerified)
	if o.Tree != nil {
		fmt.Fprintf(w, "members: %d live of %d in %d kinds\n", o.Tree.Live, o.Tree.Total, len(o.Tree.Clusters))
	}
	if o.Spend != nil {
		fmt.Fprintf(w, "spend: %d micro used (asks and grants only; the sessions' own model turns, the boss's included, are not counted here)\n", o.Spend.UsedMicro)
	}
	writeModelSpend(w, o.ModelSpend)
	if f := o.Finish; f != nil {
		fmt.Fprintf(w, "finish: %s%s\n", f.State, finishDetail(Status{FinishRound: f.Round, FinishReason: f.Reason}))
		if len(f.RubricsWaiting) > 0 {
			fmt.Fprintf(w, "waiting for your decision on: %s (see `doomsday rubric`)\n", strings.Join(f.RubricsWaiting, ", "))
		}
	}
	if o.Run != nil && !o.Run.Active && o.NeedsAttention {
		fmt.Fprintln(w, "the run has ended but still needs you (a finish to verify, or a run that cannot be verified)")
	}
}

func feedText(w io.Writer, p FeedPage) {
	if !p.Available {
		fmt.Fprintf(w, "no control room (%s%s)\n", p.Reason, errSuffix(p.ErrorCode))
		return
	}
	if p.Integrity != nil && p.Integrity.ChainVerified != VerifiedYes {
		if p.Integrity.ChainVerified != VerifiedUnanchored {
			fmt.Fprintf(w, "the audit chain does not verify (%s): no rows shown\n", p.Integrity.ChainVerified)
			return
		}
		fmt.Fprintf(w, "the audit chain is consistent but unanchored (%s): not compared with the witness\n", p.Integrity.Reason)
	}
	for _, r := range p.Items {
		fmt.Fprintln(w, feedRowText(r))
	}
}

func feedRowText(r FeedRow) string {
	parts := []string{fmt.Sprintf("%d", r.Seq), r.Class, r.Kind}
	if r.Op != "" && r.Op != r.Kind {
		parts = append(parts, r.Op)
	}
	if r.Result != "" {
		parts = append(parts, r.Result)
	}
	if r.AmountMicro != nil {
		parts = append(parts, fmt.Sprintf("$%.6f", float64(*r.AmountMicro)/1e6))
	}
	if r.Count != nil {
		parts = append(parts, fmt.Sprintf("count=%d", *r.Count))
	}
	if r.Ref != "" {
		parts = append(parts, "ref="+r.Ref)
	}
	if len(r.Exceeded) > 0 {
		parts = append(parts, "exceeded="+strings.Join(r.Exceeded, ","))
	}
	return strings.Join(parts, " ")
}

func errSuffix(code string) string {
	if code == "" {
		return ""
	}
	return ": " + code
}
