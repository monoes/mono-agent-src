package action

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// executeLoop runs a single loop definition. It resolves the iterator to a
// slice, then executes the loop's steps for each item starting from
// the action's reached index. If the loop declares a maxItems cap, at most
// that many items are processed per session before the loop exits with a
// "cap reached" note.
func (ae *ActionExecutor) executeLoop(ctx context.Context, loop LoopDef, allSteps []StepDef) error {
	// Resolve the iterator to get the collection to iterate over.
	items := ae.resolveIterator(loop.Iterator)
	if items == nil {
		ae.logger.Warn().
			Str("loopID", loop.ID).
			Str("iterator", loop.Iterator).
			Msg("loop iterator resolved to nil, skipping loop")
		return nil
	}

	collection := toSlice(items)
	ae.execCtx.enterLoop()
	defer ae.execCtx.leaveLoop()
	if len(collection) == 0 {
		// toSlice yields nil both for a genuinely empty collection and for a
		// value that simply isn't one (a string, a number). Only the first is
		// legitimately zero work; the second is a misconfigured iterator that
		// otherwise runs no steps, produces nothing, and still reports
		// success — how a Gemini batch whose prompts rendered to the string
		// "null" came back green with no images.
		if !isIterable(items) {
			return fmt.Errorf("loop %q: iterator %q resolved to %T (%v), which cannot be iterated — expected an array",
				loop.ID, loop.Iterator, items, truncateForError(items))
		}
		ae.logger.Info().Str("loopID", loop.ID).Msg("loop collection is empty")
		return nil
	}

	// Determine the starting index (for resume support), keyed per loop ID:
	// a loop that has already run in this execution resumes from its own
	// progress; a loop's first run seeds from the action-level reached index.
	startIdx := 0
	if reached, ok := ae.reachedIndexByLoop[loop.ID]; ok {
		startIdx = reached
	} else if ae.action != nil && ae.action.ReachedIndex > 0 {
		startIdx = ae.action.ReachedIndex
	}

	loopSteps := ae.getStepsByIDs(allSteps, loop.Steps)
	targets := ae.iteratesTargets(loop.Iterator)
	sideEffect := hasSideEffect(loopSteps)
	gate := ae.ItemGate != nil && !targets && sideEffect

	// Resolve the per-session item cap. On side-effect loops, an explicit
	// cap that resolves to an unparseable or non-positive value is an error
	// rather than silently becoming unlimited.
	maxItems, err := ae.resolveLoopCapFor(loop.ID, loop.MaxItems, sideEffect)
	if err != nil {
		return err
	}

	// Resolve the daily cap (same strictness on side-effect loops). The daily
	// counter persists across separate action runs (unlike maxItems, which
	// resets every run), so it requires storage; with no db configured (e.g.
	// some tests) the daily cap is a no-op, same as the session cap already
	// is in that case.
	dailyCap, err := ae.resolveLoopCapFor(loop.ID, loop.MaxItemsPerDay, sideEffect)
	if err != nil {
		return err
	}

	ae.logger.Info().
		Str("loopID", loop.ID).
		Int("total", len(collection)).
		Int("startIndex", startIdx).
		Int("maxItems", maxItems).
		Int("dailyCap", dailyCap).
		Int("stepCount", len(loopSteps)).
		Msg("starting loop execution")

	processed := 0
	if targets && ae.InitialProcessed > 0 {
		processed = ae.InitialProcessed
	}
	for idx := startIdx; idx < len(collection); idx++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		// Per-session cap: stop before processing more items than allowed.
		if maxItems > 0 && processed >= maxItems {
			ae.noteLoopCapReached(loop, maxItems, idx, len(collection), processed, targets)
			ae.reachedIndexByLoop[loop.ID] = idx
			// Persist the cap boundary so a later run (e.g. with a raised
			// cap) resumes from here instead of redoing capped items.
			if ae.db != nil && ae.action != nil {
				if err := ae.db.UpdateActionReachedIndex(ae.action.ID, idx); err != nil {
					ae.logger.Warn().Err(err).Int("index", idx).Msg("failed to update reached index at cap")
				}
			}
			return nil
		}

		// Daily cap: stop before processing more items than allowed today
		// (UTC), across however many separate action runs got here.
		if dailyCap > 0 && ae.db != nil && ae.action != nil {
			count, err := ae.db.GetDailyActionCount(ae.action.Type)
			if err != nil {
				if sideEffect {
					return fmt.Errorf("loop %q: reading daily action count: %w", loop.ID, err)
				}
				ae.logger.Warn().Err(err).Msg("failed to read daily action count; treating as unlimited for this iteration")
			} else if count >= dailyCap {
				ae.noteDailyCapReached(loop, dailyCap, count, idx, len(collection), processed, targets)
				ae.reachedIndexByLoop[loop.ID] = idx
				if err := ae.db.UpdateActionReachedIndex(ae.action.ID, idx); err != nil {
					ae.logger.Warn().Err(err).Int("index", idx).Msg("failed to update reached index at daily cap")
				}
				return nil
			}
		}

		item := collection[idx]

		// Set loop variables.
		ae.execCtx.SetVariable("item", item)
		ae.execCtx.SetVariable(loop.IndexVar, idx)
		ae.execCtx.SetVariable("loopIndex", idx)
		ae.execCtx.SetVariable("loopTotal", len(collection))

		ae.emitEvent(ExecutionEvent{
			Type:     "loop_iteration",
			ActionID: ae.action.ID,
			StepID:   loop.ID,
			Index:    idx,
			Total:    len(collection),
			Message:  fmt.Sprintf("Loop %s: item %d/%d", loop.ID, idx+1, len(collection)),
		})

		if gate {
			reason, err := ae.ItemGate(ctx, item)
			if err != nil {
				return fmt.Errorf("loop %q: checking who may be contacted: %w", loop.ID, err)
			}
			if reason != "" {
				// Not contacted: nothing runs for this item, it does not
				// count against the caps, and the output says so.
				ae.logger.Warn().Str("loopID", loop.ID).Int("index", idx).Str("reason", reason).Msg("item skipped: not to be contacted")
				ae.execCtx.AddRecord(map[string]interface{}{
					"success": false, "skipped": true, "status": "not sent", "message": "Not sent: " + reason + ".", "item_index": idx,
				})
				ae.reachedIndexByLoop[loop.ID] = idx + 1
				if ae.db != nil && ae.action != nil && (sideEffect || (idx+1)%50 == 0 || idx == len(collection)-1) {
					if err := ae.db.UpdateActionReachedIndex(ae.action.ID, idx+1); err != nil {
						ae.logger.Warn().Err(err).Int("index", idx+1).Msg("failed to update reached index after skipped item")
					}
				}
				continue
			}
		}

		failedBefore := ae.execCtx.FailedItemsCount()
		stepErr := ae.runTarget(targets, idx, func() error { return ae.executeSteps(ctx, loopSteps) })
		if stepErr != nil {
			if isHalt(stepErr) || isContextError(stepErr) {
				return stepErr
			}
			ae.logger.Warn().
				Err(stepErr).
				Int("index", idx).
				Str("loopID", loop.ID).
				Msg("loop iteration failed")
		}

		// Only a successfully completed iteration counts against the daily
		// cap — a failed step (e.g. a follow button that never appeared, or
		// a mark_failed onError handler) didn't actually perform the
		// rate-limited action.
		if stepErr == nil && ae.execCtx.FailedItemsCount() == failedBefore && dailyCap > 0 && ae.db != nil && ae.action != nil {
			if _, err := ae.db.IncrementDailyActionCount(ae.action.Type); err != nil {
				ae.logger.Warn().Err(err).Msg("failed to increment daily action count")
			}
		}

		processed++
		ae.reachedIndexByLoop[loop.ID] = idx + 1

		// Update reached index in storage for resume support.
		// Side-effect loops persist on every completed iteration so a mid-run
		// abort or cancel never replays already-sent items; read-only loops
		// batch every 50 iterations or on the last item to avoid N+1 DB writes.
		if ae.db != nil && ae.action != nil {
			if sideEffect || (idx+1)%50 == 0 || idx == len(collection)-1 {
				if err := ae.db.UpdateActionReachedIndex(ae.action.ID, idx+1); err != nil {
					ae.logger.Warn().Err(err).Int("index", idx+1).Msg("failed to update reached index")
				}
			}
		}
	}

	return nil
}

// resolveLoopCapFor resolves a loop's maxItems / maxItemsPerDay template to
// an integer cap. On side-effect loops, an explicit template that resolves to
// an unparseable or non-positive value returns an error instead of silently
// disabling the limit. On non-side-effect loops, 0 or unparseable values
// remain unlimited (0).
func (ae *ActionExecutor) resolveLoopCapFor(loopID, template string, sideEffect bool) (int, error) {
	if strings.TrimSpace(template) == "" {
		return 0, nil
	}
	val := ae.resolver.ResolveValue(template)
	n, ok := parseCapInt(val)
	if sideEffect {
		if !ok {
			return 0, fmt.Errorf("loop %q: invalid cap %q (resolved to %q)", loopID, template, truncateForError(val))
		}
		if n <= 0 {
			return 0, fmt.Errorf("loop %q: cap %q must be positive, got %d", loopID, template, n)
		}
		return n, nil
	}
	if !ok || n <= 0 {
		return 0, nil
	}
	return n, nil
}

// toInt coerces common numeric types (including numeric strings from CLI
// params) to an int, returning 0 for anything unrecognised.
func toInt(v interface{}) int {
	n, ok := parseCapInt(v)
	if !ok {
		return 0
	}
	return n
}

func parseCapInt(v interface{}) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	case string:
		i, err := strconv.Atoi(strings.TrimSpace(n))
		if err != nil {
			return 0, false
		}
		return i, true
	default:
		return 0, false
	}
}

// LoopCapInfo describes an early loop stop due to a per-session (maxItems) or
// daily (maxItemsPerDay) cap.
type LoopCapInfo struct {
	LoopID             string `json:"loop_id"`
	Reason             string `json:"reason"`
	Cap                int    `json:"cap"`
	Count              int    `json:"count,omitempty"`
	StartIndex         int    `json:"start_index"`
	Total              int    `json:"total"`
	Processed          int    `json:"processed"`
	UnprocessedIndexes []int  `json:"unprocessed_indexes"`
	IteratesTargets    bool   `json:"iterates_targets"`
}

// LoopCapInfo returns the cap details if any loop stopped early due to a
// per-session or daily cap, or nil if no loop hit a cap.
func (ae *ActionExecutor) LoopCapInfo() *LoopCapInfo {
	if ae == nil || ae.execCtx == nil {
		return nil
	}
	v, ok := ae.execCtx.GetData("loopCapInfo")
	if !ok {
		return nil
	}
	info, _ := v.(*LoopCapInfo)
	return info
}

func unprocessedRange(startIdx, total int) []int {
	if startIdx >= total {
		return nil
	}
	if startIdx < 0 {
		startIdx = 0
	}
	out := make([]int, 0, total-startIdx)
	for i := startIdx; i < total; i++ {
		out = append(out, i)
	}
	return out
}

// noteLoopCapReached records that a loop exited early because its per-session
// cap was reached. The note is logged, emitted as an event for monitors, and
// stored in the execution context (Data + Variables) so it surfaces in the
// action's result metadata.
func (ae *ActionExecutor) noteLoopCapReached(loop LoopDef, cap, idx, total, processed int, iteratesTargets bool) {
	unprocessed := unprocessedRange(idx, total)
	info := &LoopCapInfo{
		LoopID:             loop.ID,
		Reason:             "per-session cap reached",
		Cap:                cap,
		StartIndex:         idx,
		Total:              total,
		Processed:          processed,
		UnprocessedIndexes: unprocessed,
		IteratesTargets:    iteratesTargets,
	}
	note := map[string]interface{}{
		"loopId":             loop.ID,
		"cap":                cap,
		"startIndex":         idx,
		"total":              total,
		"processed":          processed,
		"unprocessedIndexes": unprocessed,
		"reason":             info.Reason,
	}
	ae.execCtx.SetData("loopCapReached", note)
	ae.execCtx.SetData("loopCapInfo", info)
	ae.execCtx.SetVariable("capReached", loop.ID)
	ae.logger.Info().
		Str("loopID", loop.ID).
		Int("cap", cap).
		Int("index", idx).
		Int("unprocessed", len(unprocessed)).
		Msg("loop stopped: per-session cap reached")
	ae.emitEvent(ExecutionEvent{
		Type:     "loop_cap_reached",
		ActionID: ae.action.ID,
		StepID:   loop.ID,
		Index:    idx,
		Total:    total,
		Message:  fmt.Sprintf("Loop %s stopped at item %d/%d: per-session cap of %d reached (%d unprocessed)", loop.ID, idx, total, cap, len(unprocessed)),
	})
}

// noteDailyCapReached records that a loop exited early because its
// persisted daily cap (across action runs, resetting at UTC midnight) was
// reached — the counterpart to noteLoopCapReached's per-session cap.
func (ae *ActionExecutor) noteDailyCapReached(loop LoopDef, cap, count, idx, total, processed int, iteratesTargets bool) {
	unprocessed := unprocessedRange(idx, total)
	info := &LoopCapInfo{
		LoopID:             loop.ID,
		Reason:             "daily cap reached",
		Cap:                cap,
		Count:              count,
		StartIndex:         idx,
		Total:              total,
		Processed:          processed,
		UnprocessedIndexes: unprocessed,
		IteratesTargets:    iteratesTargets,
	}
	note := map[string]interface{}{
		"loopId":             loop.ID,
		"cap":                cap,
		"count":              count,
		"startIndex":         idx,
		"total":              total,
		"processed":          processed,
		"unprocessedIndexes": unprocessed,
		"reason":             info.Reason,
	}
	ae.execCtx.SetData("dailyCapReached", note)
	ae.execCtx.SetData("loopCapInfo", info)
	ae.execCtx.SetVariable("dailyCapReached", loop.ID)
	ae.logger.Info().
		Str("loopID", loop.ID).
		Int("cap", cap).
		Int("count", count).
		Int("index", idx).
		Int("unprocessed", len(unprocessed)).
		Msg("loop stopped: daily cap reached")
	ae.emitEvent(ExecutionEvent{
		Type:     "loop_cap_reached",
		ActionID: ae.action.ID,
		StepID:   loop.ID,
		Index:    idx,
		Total:    total,
		Message:  fmt.Sprintf("daily cap reached: %d/%d %s today (%d unprocessed)", count, cap, ae.action.Type, len(unprocessed)),
	})
}

// resolveIterator resolves the loop iterator path to its underlying value.
func (ae *ActionExecutor) resolveIterator(iteratorPath string) interface{} {
	return ae.resolver.ResolvePath(iteratorPath)
}

// toSlice converts various collection types to []interface{}.
// isIterable reports whether val is one of the collection shapes toSlice
// understands — i.e. whether an empty result from toSlice means "no items"
// rather than "not a collection at all".
func isIterable(val interface{}) bool {
	switch val.(type) {
	case []interface{}, []string, []map[string]interface{}:
		return true
	}
	return false
}

// truncateForError keeps a misconfigured iterator's value readable in an
// error without pasting a whole document into it.
func truncateForError(v interface{}) string {
	s := fmt.Sprintf("%v", v)
	if len(s) > 80 {
		return s[:80] + "…"
	}
	return s
}

func toSlice(val interface{}) []interface{} {
	switch v := val.(type) {
	case []interface{}:
		return v
	case []string:
		result := make([]interface{}, len(v))
		for i, s := range v {
			result[i] = s
		}
		return result
	case []map[string]interface{}:
		result := make([]interface{}, len(v))
		for i, m := range v {
			result[i] = m
		}
		return result
	default:
		return nil
	}
}

// getAllReferencedIDs collects all step IDs referenced by a loop, including
// those in then/else branches of condition steps.
func (ae *ActionExecutor) getAllReferencedIDs(loop LoopDef, allSteps []StepDef) []string {
	// Build a lookup map once instead of scanning allSteps per ID.
	stepMap := make(map[string]StepDef, len(allSteps))
	for _, step := range allSteps {
		stepMap[step.ID] = step
	}

	seen := make(map[string]bool)
	// Iterative BFS instead of recursion to avoid stack overflow on deeply nested actions.
	queue := make([]string, len(loop.Steps))
	copy(queue, loop.Steps)

	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if seen[id] {
			continue
		}
		seen[id] = true
		if step, ok := stepMap[id]; ok {
			if len(step.Then) > 0 {
				queue = append(queue, step.Then...)
			}
			if len(step.Else) > 0 {
				queue = append(queue, step.Else...)
			}
			// Inline nested steps (e.g. for_each.Steps) may themselves contain
			// condition branches referencing top-level step IDs.
			var collectInlineRefs func([]StepDef)
			collectInlineRefs = func(nested []StepDef) {
				for _, ns := range nested {
					if len(ns.Then) > 0 {
						queue = append(queue, ns.Then...)
					}
					if len(ns.Else) > 0 {
						queue = append(queue, ns.Else...)
					}
					if len(ns.Steps) > 0 {
						collectInlineRefs(ns.Steps)
					}
				}
			}
			if len(step.Steps) > 0 {
				collectInlineRefs(step.Steps)
			}
		}
	}

	result := make([]string, 0, len(seen))
	for id := range seen {
		result = append(result, id)
	}
	return result
}

// getStepsByIDs returns step definitions from allSteps matching the given IDs,
// preserving the order of the ids slice.
func (ae *ActionExecutor) getStepsByIDs(allSteps []StepDef, ids []string) []StepDef {
	stepMap := make(map[string]StepDef, len(allSteps))
	for _, step := range allSteps {
		stepMap[step.ID] = step
	}

	result := make([]StepDef, 0, len(ids))
	for _, id := range ids {
		if step, ok := stepMap[id]; ok {
			result = append(result, step)
		} else {
			ae.logger.Warn().
				Str("stepID", id).
				Msg("referenced step id has no definition, dropping reference")
		}
	}
	return result
}

// hasSideEffect reports whether any of the steps writes, sends or deletes.
func hasSideEffect(steps []StepDef) bool {
	for _, s := range steps {
		if s.SideEffect {
			return true
		}
	}
	return false
}
