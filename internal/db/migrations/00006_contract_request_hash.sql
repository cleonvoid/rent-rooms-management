-- +goose Up
-- The fingerprint of the New contract form a request_id first saved (C-04-006 review): a retry with the same request_id and
-- the same fingerprint returns the first contract; other content is refused. Rent, tenants and readings can change later, so
-- comparing with the stored rows can't tell a retry from an edited resubmission. An HMAC keyed from ID_KEY, never a plain hash:
-- the form holds an ID number. Empty on rows made outside CreateContract (test fixtures), which no request can replay.
ALTER TABLE contracts ADD COLUMN request_hash bytea;

-- +goose Down
ALTER TABLE contracts DROP COLUMN request_hash;
