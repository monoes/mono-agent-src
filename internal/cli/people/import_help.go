package people

// importHelp is the long help of `people import`: the file schema.
const importHelp = `Imports people and contacts from a JSON array of objects or a CSV file with a
header row (the format follows the extension; --format json|csv overrides it).
Everything runs in one transaction: a row with invalid data fails the whole
import and nothing is saved.

Fields (JSON keys, or CSV column names):
  platform_username (or username)  the person's handle on the platform
  platform           used when --platform is not given; default generic
  id                 updates the person of this profile with this id; for a
                     new person, used as its id unless another one has it
  full_name, kind (person|company), company, job_title, website, address,
  city, country, location, external_id, source, image_url, contact_details,
  introduction, category, content_count, follower_count, following_count,
  is_verified (true|false)
  emails, phones     JSON: an array or one string (email and phone are accepted
                     too); CSV: several values separated by ";" or "|". A value
                     that is not an email address, or a phone number with
                     fewer than 5 digits, is ignored
  custom_fields      JSON: an object of text values (null removes a key);
                     CSV: one column per field, named custom.<key>
  consent            unknown, granted or withdrawn; unknown never replaces a
                     stored consent
  consent_at         RFC 3339 time or YYYY-MM-DD; set to now when consent is
                     granted or withdrawn and no consent_at is given
  suppressed         true|false: never contact this person. An import sets it
                     but never lifts it, nor changes a withdrawn consent; the
                     rest of such a row is imported and the report names it.
                     people unsuppress and people consent --set change them

A generic contact (no social platform) is keyed on external_id, else its first
email, phone or website; a row with none of them is skipped and reported.

Updating a person: a field the row names overwrites the stored value (an empty
JSON value clears it); a field it leaves out keeps the stored value. In CSV an
empty cell leaves the stored value as it is. emails, phones and custom_fields
are merged into what the person has, never replaced.

--match-on email|phone|external_id merges a row into the person of this
profile that already holds one of its emails, phones or its external_id, on
any platform, instead of creating a new one.

--dry-run runs the import and rolls it back. Both report how many people were
created, merged and skipped, why each skipped row was skipped, and each row
whose do-not-contact state was kept (rows are numbered from 1, the CSV header
not counted). With --json the report is JSON.

Example CSV:
  full_name,kind,emails,phones,website,city,source,consent,custom.tier
  Praxis Weber,company,info@weber.example;dr@weber.example,+49 30 1234567,https://weber.example,Berlin,crawl,unknown,gold`
