-- 178_org_worker_since_turn.sql
-- The turn a kept dynamic-org worker first ran in. A worker re-engaged in a
-- later turn is the same author of the chat cards it made then and may change
-- them; a card is owned by "<since turn>/<worker id>", which the host writes
-- (ui.surface's authorTurn), never the agent (#1792).
--
-- Additive only: one column with a '' default. A worker stored before it keeps
-- owning only the cards of the turn it runs in, as before.
ALTER TABLE ai_chat_org_workers ADD COLUMN since_turn TEXT NOT NULL DEFAULT '';
