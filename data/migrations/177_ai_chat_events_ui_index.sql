-- 177_ai_chat_events_ui_index.sql
-- The card events of a conversation (ui.surface and ui.action) on their own.
-- `chat ui sync-hil`, which an open chat view runs every 10 seconds, and the
-- reads of a chat's cards rebuild its cards from these events alone; without
-- this index they read every event of the conversation (text deltas, tool
-- calls, ...) to find them (#1792). The rows of this partial index are in rowid
-- order within a conversation, so a read in journal order needs no sort.
--
-- Additive only: one index, no data changed. A query uses it only when it names
-- the two types as these literals (internal/ai.UIEvents).
CREATE INDEX IF NOT EXISTS idx_ai_chat_events_ui
    ON ai_chat_events(profile_id, conversation_id)
    WHERE type IN ('ui.surface', 'ui.action');
