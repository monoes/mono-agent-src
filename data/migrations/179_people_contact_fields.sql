-- Contact fields on people, for contacts that are not (only) a social
-- profile: businesses from a directory, senders from an inbox, sign-ups
-- (#1929).
--
-- Reused, not added: website (001), location (053), kind ('company' for a
-- business, 066) and profile_details (054). A contact with no social
-- platform is stored with platform 'GENERIC' (peoplecontact.PlatformGeneric);
-- platform and platform_username stay NOT NULL, so no table rebuild.
--
-- 1. Contact details:
--    emails        - JSON array of addresses, trimmed and lowercased
--    phones        - JSON array of phone numbers, as given
--    address, city, country, company - plain text
--    external_id   - the contact's id in the system it came from (a
--                    directory listing slug, a CRM id); unique per source
--                    is up to the importer, so it is indexed, not UNIQUE
--    custom_fields - JSON object of string keys to string values
-- 2. Where the contact came from and whether we may contact them:
--    source        - free text: signup, crawl, inbox, ...
--    consent       - unknown | granted | withdrawn
--    consent_at    - when consent was last given or withdrawn
--    suppressed    - 1 = do not contact, whatever consent says
--
-- Additive only: existing rows get NULL contact fields, consent 'unknown'
-- and suppressed 0.
ALTER TABLE people ADD COLUMN emails TEXT;
ALTER TABLE people ADD COLUMN phones TEXT;
ALTER TABLE people ADD COLUMN address TEXT;
ALTER TABLE people ADD COLUMN city TEXT;
ALTER TABLE people ADD COLUMN country TEXT;
ALTER TABLE people ADD COLUMN company TEXT;
ALTER TABLE people ADD COLUMN external_id TEXT;
ALTER TABLE people ADD COLUMN custom_fields TEXT;
ALTER TABLE people ADD COLUMN source TEXT;
ALTER TABLE people ADD COLUMN consent TEXT NOT NULL DEFAULT 'unknown';
ALTER TABLE people ADD COLUMN consent_at TIMESTAMP;
ALTER TABLE people ADD COLUMN suppressed INTEGER NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS idx_people_profile_external_id ON people(profile_id, external_id);
