-- SPEC-03 §3 Data: buildings, rooms, fees, dated charge rules and the activity log. All landlord-owned: forced RLS, and every
-- link carries landlord_id (database.md §1). The database alone keeps rules dated and non-overlapping, and logs every change.

-- +goose Up

-- Equality on uuid inside the GiST exclusions below. A trusted extension: the database owner may create it.
CREATE EXTENSION IF NOT EXISTS btree_gist;

CREATE TABLE buildings (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id uuid NOT NULL REFERENCES landlords,
    name        text NOT NULL CHECK (btrim(name) <> ''),
    address     text,
    UNIQUE (landlord_id, id),
    UNIQUE (landlord_id, name)
);

CREATE TABLE rooms (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id  uuid NOT NULL,
    building_id  uuid NOT NULL,
    name         text NOT NULL CHECK (btrim(name) <> ''),
    list_rent    bigint CHECK (list_rent BETWEEN 0 AND 1000000000), -- the asking price; a contract's rent is row 4's
    under_repair boolean NOT NULL DEFAULT false,
    archived_at  timestamptz,
    FOREIGN KEY (landlord_id, building_id) REFERENCES buildings (landlord_id, id),
    UNIQUE (landlord_id, id),
    UNIQUE (landlord_id, building_id, id)
);
-- An archived room's name may be used again (SPEC-03 §3).
CREATE UNIQUE INDEX rooms_name ON rooms (landlord_id, building_id, name) WHERE archived_at IS NULL;

CREATE TABLE fees (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id uuid NOT NULL,
    building_id uuid NOT NULL,
    name        text NOT NULL CHECK (btrim(name) <> ''),
    kind        text NOT NULL CHECK (kind IN ('electricity', 'water', 'other')),
    FOREIGN KEY (landlord_id, building_id) REFERENCES buildings (landlord_id, id),
    UNIQUE (landlord_id, id),
    UNIQUE (landlord_id, building_id, id),
    UNIQUE (landlord_id, building_id, name)
);
-- One electricity and one water fee per building, so rows 5-6 know which meter each one reads (SPEC-03 FR-4).
CREATE UNIQUE INDEX fees_one_electricity ON fees (landlord_id, building_id) WHERE kind = 'electricity';
CREATE UNIQUE INDEX fees_one_water ON fees (landlord_id, building_id) WHERE kind = 'water';

CREATE TABLE charge_rules (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id uuid NOT NULL,
    building_id uuid NOT NULL,
    fee_id      uuid NOT NULL,
    room_id     uuid, -- empty: the building's rule
    method      text NOT NULL CHECK (method IN ('metered_flat', 'metered_tiered', 'per_room', 'per_person', 'per_vehicle')),
    price       bigint CHECK (price BETWEEN 0 AND 1000000000), -- whole VND per unit, VAT included (Q-5 default)
    valid_from  date NOT NULL,
    valid_to    date, -- exclusive; empty = open
    -- metered_tiered takes the EVN tariff, so no price; every other method needs one (FR-5).
    CHECK ((method = 'metered_tiered') = (price IS NULL)),
    -- Rules start and end on the first day of a billing period, a calendar month while Q-6 keeps its default (FR-7, Q-24).
    CHECK (extract(day FROM valid_from) = 1),
    CHECK (valid_to IS NULL OR (extract(day FROM valid_to) = 1 AND valid_to > valid_from)),
    FOREIGN KEY (landlord_id, building_id) REFERENCES buildings (landlord_id, id),
    FOREIGN KEY (landlord_id, building_id, fee_id) REFERENCES fees (landlord_id, building_id, id),
    FOREIGN KEY (landlord_id, building_id, room_id) REFERENCES rooms (landlord_id, building_id, id), -- the room is in the fee's building
    UNIQUE (landlord_id, id),
    -- One building rule and one rule per room for a fee on any day (FR-9). A fee belongs to one building.
    EXCLUDE USING gist (landlord_id WITH =, fee_id WITH =, daterange(valid_from, valid_to) WITH &&) WHERE (room_id IS NULL),
    EXCLUDE USING gist (landlord_id WITH =, fee_id WITH =, room_id WITH =, daterange(valid_from, valid_to) WITH &&) WHERE (room_id IS NOT NULL)
);

-- No foreign keys, like account_audit: an entry outlives what it names, and testdb.Solo's TRUNCATE … CASCADE doesn't reach it.
CREATE TABLE activity_log (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id uuid NOT NULL,
    at          timestamptz NOT NULL DEFAULT now(),
    user_id     uuid, -- empty for the owner command
    action      text NOT NULL CHECK (action IN ('insert', 'update', 'delete')),
    entity      text NOT NULL,
    entity_id   uuid NOT NULL,
    before      jsonb,
    after       jsonb
);
CREATE INDEX activity_log_entity ON activity_log (landlord_id, entity, entity_id, at);

-- The method must suit the fee's kind (DEC-2): electricity by meter only, so row 6 always has usage for the EVN comparison.
-- +goose StatementBegin
CREATE FUNCTION charge_rules_method_for_kind() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
    k text;
BEGIN
    SELECT kind INTO k FROM fees WHERE id = NEW.fee_id AND landlord_id = NEW.landlord_id;
    IF k IS NOT NULL AND NOT (
           (k = 'electricity' AND NEW.method IN ('metered_flat', 'metered_tiered'))
        OR (k = 'water' AND NEW.method IN ('metered_flat', 'per_person', 'per_room'))
        OR (k = 'other' AND NEW.method IN ('per_room', 'per_person', 'per_vehicle'))) THEN
        RAISE EXCEPTION 'method % is not allowed for a % fee', NEW.method, k
            USING ERRCODE = 'check_violation', CONSTRAINT = 'charge_rules_method_for_kind';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER charge_rules_method_for_kind BEFORE INSERT ON charge_rules FOR EACH ROW EXECUTE FUNCTION charge_rules_method_for_kind();

-- A stored rule never changes except its end, set once (FR-6). Grants already keep app to valid_to; this holds for every role.
-- +goose StatementBegin
CREATE FUNCTION charge_rules_end_once() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    IF OLD.valid_to IS NULL AND NEW.valid_to IS NOT NULL AND to_jsonb(NEW) - 'valid_to' = to_jsonb(OLD) - 'valid_to' THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'charge_rules can''t change: only an open valid_to may be set, once';
END $$;
-- +goose StatementEnd
CREATE TRIGGER charge_rules_end_once BEFORE UPDATE ON charge_rules FOR EACH ROW EXECUTE FUNCTION charge_rules_end_once();

-- One entry per changed row, in the same transaction (FR-12, DEC-1). Runs as the caller, so the log's own policy applies.
-- +goose StatementBegin
CREATE FUNCTION log_change() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
    b jsonb := CASE WHEN TG_OP <> 'INSERT' THEN to_jsonb(OLD) END;
    a jsonb := CASE WHEN TG_OP <> 'DELETE' THEN to_jsonb(NEW) END;
    r jsonb := coalesce(a, b);
BEGIN
    INSERT INTO activity_log (landlord_id, user_id, action, entity, entity_id, before, after)
    VALUES ((r->>'landlord_id')::uuid, nullif(current_setting('app.user_id', true), '')::uuid, lower(TG_OP), TG_TABLE_NAME,
            (r->>'id')::uuid, b, a);
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER buildings_log AFTER INSERT OR UPDATE OR DELETE ON buildings FOR EACH ROW EXECUTE FUNCTION log_change();
CREATE TRIGGER rooms_log AFTER INSERT OR UPDATE OR DELETE ON rooms FOR EACH ROW EXECUTE FUNCTION log_change();
CREATE TRIGGER fees_log AFTER INSERT OR UPDATE OR DELETE ON fees FOR EACH ROW EXECUTE FUNCTION log_change();
CREATE TRIGGER charge_rules_log AFTER INSERT OR UPDATE OR DELETE ON charge_rules FOR EACH ROW EXECUTE FUNCTION log_change();

-- The log only grows, for every role.
-- +goose StatementBegin
CREATE FUNCTION activity_log_insert_only() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    RAISE EXCEPTION 'activity_log is insert-only';
END $$;
-- +goose StatementEnd
CREATE TRIGGER activity_log_no_change BEFORE UPDATE OR DELETE ON activity_log FOR EACH ROW EXECUTE FUNCTION activity_log_insert_only();
CREATE TRIGGER activity_log_no_truncate BEFORE TRUNCATE ON activity_log FOR EACH STATEMENT EXECUTE FUNCTION activity_log_insert_only();

-- Isolation: each table sees only the landlord set for the transaction; not set → no rows (database.md §1).
ALTER TABLE buildings ENABLE ROW LEVEL SECURITY;
ALTER TABLE buildings FORCE ROW LEVEL SECURITY;
CREATE POLICY buildings_own ON buildings
    USING (landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid)
    WITH CHECK (landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid);
ALTER TABLE rooms ENABLE ROW LEVEL SECURITY;
ALTER TABLE rooms FORCE ROW LEVEL SECURITY;
CREATE POLICY rooms_own ON rooms
    USING (landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid)
    WITH CHECK (landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid);
ALTER TABLE fees ENABLE ROW LEVEL SECURITY;
ALTER TABLE fees FORCE ROW LEVEL SECURITY;
CREATE POLICY fees_own ON fees
    USING (landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid)
    WITH CHECK (landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid);
ALTER TABLE charge_rules ENABLE ROW LEVEL SECURITY;
ALTER TABLE charge_rules FORCE ROW LEVEL SECURITY;
CREATE POLICY charge_rules_own ON charge_rules
    USING (landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid)
    WITH CHECK (landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid);
ALTER TABLE activity_log ENABLE ROW LEVEL SECURITY;
ALTER TABLE activity_log FORCE ROW LEVEL SECURITY;
CREATE POLICY activity_log_own ON activity_log
    USING (landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid)
    WITH CHECK (landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid);

-- Grants: exactly SPEC-03 §3, by column where a table may change. Nothing for PUBLIC.
REVOKE ALL ON buildings, rooms, fees, charge_rules, activity_log FROM PUBLIC;
REVOKE EXECUTE ON FUNCTION charge_rules_method_for_kind(), charge_rules_end_once(), log_change(), activity_log_insert_only() FROM PUBLIC;
GRANT SELECT, INSERT, DELETE, UPDATE (name, address) ON buildings TO app;
GRANT SELECT, INSERT, DELETE, UPDATE (name, list_rent, under_repair, archived_at) ON rooms TO app;
GRANT SELECT, INSERT, DELETE ON fees TO app;
GRANT SELECT, INSERT, DELETE, UPDATE (valid_to) ON charge_rules TO app;
GRANT SELECT, INSERT ON activity_log TO app;

-- +goose Down
DROP TABLE activity_log, charge_rules, fees, rooms, buildings;
DROP FUNCTION charge_rules_method_for_kind(), charge_rules_end_once(), log_change(), activity_log_insert_only();
DROP EXTENSION btree_gist;
