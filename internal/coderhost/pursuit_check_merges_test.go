package coderhost

import "testing"

// checkMergesDone is dynorg's mergesRemaining in SQL: the newest writer branch of a settled task counts until a merge of it
// is recorded, and the branch of a run that did not succeed (an attempt) is not waited for once the task is settled (#1862).
func TestCheckMergesDoneDoesNotWaitForTheBranchOfARunThatDidNotSucceed(t *testing.T) {
	w := newPursuitWorld(t)
	w.exec(`INSERT INTO tasks (id, profile_id, title, status, position, session_id, kind, created_at, updated_at) VALUES (900, 'p', 'a', 'done', 1, 77, 'task', 'x', 'x')`)
	art := func(kind, ref string) {
		w.exec(`INSERT INTO task_artifacts (task_id, kind, ref, note, at, actor) VALUES (900, ?, ?, '', 'x', 'host')`, kind, ref)
	}
	if !w.st.checkMergesDone(77) {
		t.Fatal("a task without a branch waits for a merge")
	}
	art("branch", "monoagent/t1/w1")
	if w.st.checkMergesDone(77) {
		t.Fatal("an unmerged branch of a done task reads merged")
	}
	art("attempt", "monoagent/t2/w1") // a later run failed, and the task was done without it
	if !w.st.checkMergesDone(77) {
		t.Fatal("the branch of a run that did not succeed is waited for after the task was done without it")
	}
	art("branch", "monoagent/t3/w1")
	if w.st.checkMergesDone(77) {
		t.Fatal("the newest branch, of a run that succeeded, is not waited for")
	}
	art("merge", "monoagent/t3/w1")
	if !w.st.checkMergesDone(77) {
		t.Fatal("a merged branch is still waited for")
	}
}
