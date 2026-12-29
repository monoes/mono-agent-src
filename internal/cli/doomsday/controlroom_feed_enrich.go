package doomsday

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/monoes/mono-agent/internal/doomsday/ops"
	"github.com/monoes/mono-agent/internal/doomsday/store"
	"github.com/monoes/mono-agent/internal/doomsday/strategy/types"
)

// Additional feed classes surfaced by the CLI control room for verified audit rows that the
// store's base redactor leaves as "(redacted)" (strategy lifecycle/ops and merge journal rows).
const (
	feedClassStrategy store.FeedClass = "strategy"
	feedClassMerge    store.FeedClass = "merge"
)

const maxEnrichPayloadBytes = 64 << 10

var (
	feedRefPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,63}$`)

	strategyOpNames = map[string]bool{
		ops.OpStrategyPropose: true,
		ops.OpStrategyReport:  true,
		ops.OpStrategyEpoch:   true,
	}
	strategyOpResults = map[string]bool{
		"approved": true,
		"parked":   true,
		"refused":  true,
		"denied":   true,
	}
	strategyCounterKinds = map[string]bool{
		ops.KindStrategyProposals: true,
		ops.KindStrategyReports:   true,
	}
	strategyDirectionStates = map[string]bool{
		string(types.DirProposed): true,
		string(types.DirActive):   true,
		string(types.DirStalled):  true,
		string(types.DirFinished): true,
		string(types.DirPruned):   true,
	}
	strategyEpochStates = map[string]bool{
		string(types.EpochOpen):        true,
		string(types.EpochJudged):      true,
		string(types.EpochApplied):     true,
		string(types.EpochBadJudgment): true,
		string(types.EpochAbandoned):   true,
	}
	strategyNoveltyOutcomes = map[string]bool{
		string(types.NoveltyAccepted):          true,
		string(types.NoveltyAcceptedUnchecked): true,
		string(types.NoveltyRefusedLedger):     true,
		string(types.NoveltyRefusedDirection):  true,
		string(types.NoveltyRefusedCorpus):     true,
	}
	strategyEpochTriggers = map[string]bool{
		"timer":     true,
		"milestone": true,
		"manual":    true,
		"stalled":   true,
		"finish":    true,
	}
	mergeAuditKinds = map[string]bool{
		"merge.begin":    true,
		"merge.step":     true,
		"merge.step2":    true,
		"merge.step3":    true,
		"merge.step4":    true,
		"merge.pin":      true,
		"merge.unproven": true,
		"merge.end":      true,
		"merge.cleared":  true,
		"merge.revisit":  true,
	}
)

func safeFeedRef(s string) string {
	if feedRefPattern.MatchString(s) {
		return s
	}
	return ""
}

// enrichRedactedFeed replaces "(redacted)" feed rows with safe, closed-set event metadata for known
// system audit kinds (strategy.*, ops.strategy.*, strategy counter consumes, merge.*) after the
// store has verified the audit chain. Unknown kinds and free-text payloads stay redacted.
func (e *StoreEngine) enrichRedactedFeed(ctx context.Context, v *store.View) {
	if e.DB == nil || !v.Chain.Verified || len(v.Feed) == 0 || v.Run.Generation <= 0 {
		return
	}
	idxBySeq := make(map[int64]int)
	args := make([]any, 0, len(v.Feed)+2)
	args = append(args, e.Profile, v.Run.Generation)
	placeholders := make([]string, 0, len(v.Feed))
	for i, it := range v.Feed {
		if it.Kind != store.RedactedKind {
			continue
		}
		idxBySeq[it.Seq] = i
		args = append(args, it.Seq)
		placeholders = append(placeholders, "?")
	}
	if len(idxBySeq) == 0 {
		return
	}
	query := `SELECT seq, kind, payload FROM doomsday_audit WHERE profile = ? AND generation = ? AND seq IN (` +
		strings.Join(placeholders, ",") + `)`
	rows, err := e.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var seq int64
		var kind, payload string
		if err := rows.Scan(&seq, &kind, &payload); err != nil {
			continue
		}
		idx, ok := idxBySeq[seq]
		if !ok {
			continue
		}
		if enriched, ok := classifySafeAuditRow(seq, kind, payload); ok {
			v.Feed[idx] = enriched
		}
	}
}

// classifySafeAuditRow maps known non-sensitive audit kinds onto safe FeedItems. Default deny:
// anything outside the explicit allowlist returns ok=false so the row stays "(redacted)".
// Never copies free text, secrets, or PII from payload.
func classifySafeAuditRow(seq int64, kind, payload string) (store.FeedItem, bool) {
	if len(payload) > maxEnrichPayloadBytes {
		return store.FeedItem{}, false
	}
	switch {
	case types.IsReserved(kind):
		return classifyStrategyAudit(seq, kind, payload), true
	case strings.HasPrefix(kind, "ops."):
		return classifyStrategyOpAudit(seq, kind, payload)
	case kind == "counter.consume":
		return classifyStrategyCounter(seq, payload)
	case mergeAuditKinds[kind]:
		return store.FeedItem{
			Seq:   seq,
			Kind:  kind,
			Class: feedClassMerge,
			Op:    strings.TrimPrefix(kind, "merge."),
		}, true
	default:
		return store.FeedItem{}, false
	}
}

func classifyStrategyAudit(seq int64, kind, payload string) store.FeedItem {
	it := store.FeedItem{
		Seq:   seq,
		Kind:  kind,
		Class: feedClassStrategy,
		Op:    strings.TrimPrefix(kind, types.KindPrefix),
	}
	var p struct {
		Direction string `json:"direction"`
		Epoch     string `json:"epoch"`
		Outcome   string `json:"outcome"`
		To        string `json:"to"`
		Trigger   string `json:"trigger"`
	}
	if json.Unmarshal([]byte(payload), &p) != nil {
		return it
	}
	if ref := safeFeedRef(p.Direction); ref != "" {
		it.Ref = ref
	} else if ref := safeFeedRef(p.Epoch); ref != "" {
		it.Ref = ref
	}
	switch kind {
	case types.KindNovelty:
		if strategyNoveltyOutcomes[p.Outcome] {
			it.Result = p.Outcome
		}
	case types.KindDirectionState:
		if strategyDirectionStates[p.To] {
			it.Result = p.To
		}
	case types.KindEpochBegin:
		if strategyEpochTriggers[p.Trigger] {
			it.Result = p.Trigger
		}
	case types.KindEpochEnd, types.KindBadJudgment:
		if strategyEpochStates[p.To] {
			it.Result = p.To
		}
	}
	return it
}

func classifyStrategyOpAudit(seq int64, kind, payload string) (store.FeedItem, bool) {
	rest := strings.TrimPrefix(kind, "ops.")
	i := strings.LastIndex(rest, ".")
	if i < 0 {
		return store.FeedItem{}, false
	}
	op, result := rest[:i], rest[i+1:]
	if !strategyOpNames[op] || !strategyOpResults[result] {
		return store.FeedItem{}, false
	}
	it := store.FeedItem{
		Seq:    seq,
		Kind:   kind,
		Class:  feedClassStrategy,
		Op:     op,
		Result: result,
	}
	var p struct {
		ApprovalID string `json:"approvalid"`
	}
	if json.Unmarshal([]byte(payload), &p) == nil {
		it.Ref = safeFeedRef(p.ApprovalID)
	}
	return it, true
}

func classifyStrategyCounter(seq int64, payload string) (store.FeedItem, bool) {
	f := strings.Split(payload, " ")
	if len(f) != 3 || !strategyCounterKinds[f[0]] {
		return store.FeedItem{}, false
	}
	n, err := strconv.ParseInt(f[2], 10, 64)
	if err != nil || n < 0 {
		return store.FeedItem{}, false
	}
	return store.FeedItem{
		Seq:   seq,
		Kind:  "counter.consume",
		Class: store.ClassSpend,
		Op:    f[0],
		Ref:   safeFeedRef(f[1]),
		Count: &n,
	}, true
}
