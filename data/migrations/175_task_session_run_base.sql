-- 175_task_session_run_base.sql
-- What a boss session had already committed (spent, held and given to the sessions below it) when it was bound as the
-- boss of an open-ended run: the run's total counts only what came after (tasks.RunBudget). 0 for every other session,
-- and for a boss bound before this migration.
--
-- Additive only: one column with a 0 default.
ALTER TABLE task_sessions ADD COLUMN doomsday_base_usd REAL NOT NULL DEFAULT 0;
