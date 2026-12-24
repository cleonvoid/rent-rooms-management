-- +goose Up
-- Add occupant carries the request_id made when its form was shown (PROOF-04 review): a double tap returns the first add,
-- and two different people with the same name are never merged. Empty on rows made by New contract and representative changes.
ALTER TABLE contract_occupants ADD COLUMN request_id uuid;
CREATE UNIQUE INDEX contract_occupants_request ON contract_occupants (landlord_id, request_id);

-- +goose Down
DROP INDEX contract_occupants_request;
ALTER TABLE contract_occupants DROP COLUMN request_id;
