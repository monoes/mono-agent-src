-- 176_person_item_reason.sql
-- The reason a person item was raised for, for a kind that has one: a pursuit_waiting item stands for one reason the
-- pursuit waits for the person (#1833), and it is listed only while the pursuit still waits for that reason (#1862).
-- '' for every other kind.
--
-- Additive only: one column with a '' default. The pursuit items already there take the reason their mission records
-- now, so none of them is made again (and announced again) after the upgrade.
ALTER TABLE coder_session_person_items ADD COLUMN reason TEXT NOT NULL DEFAULT '';
UPDATE coder_session_person_items
    SET reason = COALESCE((SELECT w.waiting FROM mission_pursuit_state w WHERE w.session_id = coder_session_person_items.ref_id), '')
    WHERE kind = 'pursuit_waiting';
