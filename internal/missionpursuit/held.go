package missionpursuit

// The one rule for work a blocked task holds back. A task that waits, directly or through other tasks, on an open blocked task
// can never start until the person acts on the blocked one, so it is not open work: the pursuit snapshot (inputs) and the
// check-in digest (coderhost) both count it with this SQL, so they cannot differ.

// HeldByBlockedCTE starts a query with the set held_by_blocked: the ids of the tasks that depend, directly or transitively, on
// a task of the session that is blocked and not done or archived. It binds one parameter, the session id.
const HeldByBlockedCTE = `WITH RECURSIVE held_by_blocked(id) AS (
	SELECT d.task_id FROM task_deps d JOIN tasks b ON b.id = d.depends_on_task_id
	 WHERE b.session_id = ? AND b.blocked = 1 AND b.status NOT IN ('done', 'archived')
	UNION SELECT d.task_id FROM task_deps d JOIN held_by_blocked h ON d.depends_on_task_id = h.id) `

// HeldByBlockedCol is, for a row of tasks in a query that starts with HeldByBlockedCTE, 1 when the task is held back, else 0.
const HeldByBlockedCol = `(tasks.id IN (SELECT id FROM held_by_blocked))`
