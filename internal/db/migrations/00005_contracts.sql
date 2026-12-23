-- SPEC-04 §3 Data: setup, tenants, contracts with their dated terms, meters and start readings, paper settlements and deposit
-- entries. All landlord-owned: forced RLS, and every link carries landlord_id (database.md §1). The database alone keeps
-- contracts from overlapping, money entries insert-only, the setup fixed once used, and logs every change but tenants'.

-- +goose Up

CREATE TABLE rental_setup (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id  uuid NOT NULL REFERENCES landlords,
    first_period date NOT NULL CHECK (extract(day FROM first_period) = 1), -- the first month billed in the app (Q-15)
    deposit_mode text NOT NULL CHECK (deposit_mode IN ('app', 'notebook')), -- old deposits: entered, or kept on paper (Q-16)
    UNIQUE (landlord_id),
    UNIQUE (landlord_id, id)
);

-- Personal data: never logged (no log trigger), the ID number only as AES-GCM ciphertext (SPEC-04 DEC-1).
CREATE TABLE tenants (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id uuid NOT NULL REFERENCES landlords,
    full_name   text NOT NULL CHECK (btrim(full_name) <> ''),
    phone       text,
    id_number   bytea,
    UNIQUE (landlord_id, id)
);

CREATE TABLE contracts (
    id                uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id       uuid NOT NULL,
    building_id       uuid NOT NULL,
    room_id           uuid NOT NULL,
    start_date        date NOT NULL,          -- the real move-in date, kept for existing rentals (Q-15)
    moved_out_on      date,                   -- exclusive: the next tenant may move in that day (Q-7)
    existing          boolean NOT NULL,       -- moved in before the first period
    opening_confirmed boolean NOT NULL DEFAULT false, -- confirmed 0 đ held from before, with no live opening entry (FR-4)
    cancelled_at      timestamptz,
    cancel_reason     text CHECK (cancel_reason IN ('entered_by_mistake', 'wrong_room', 'duplicate')), -- no free text (DEC-5)
    request_id        uuid NOT NULL,
    CHECK (moved_out_on > start_date),
    CHECK ((cancelled_at IS NULL) = (cancel_reason IS NULL)),
    FOREIGN KEY (landlord_id, building_id, room_id) REFERENCES rooms (landlord_id, building_id, id),
    UNIQUE (landlord_id, id),
    UNIQUE (landlord_id, room_id, id),
    UNIQUE (landlord_id, request_id),
    -- One live contract per room on any day; a cancelled one steps aside (FR-10).
    EXCLUDE USING gist (landlord_id WITH =, room_id WITH =, daterange(start_date, moved_out_on) WITH &&) WHERE (cancelled_at IS NULL)
);

-- A paper settlement (FR-11, DEC-5 (b)). An undo is its own entry naming the settlement it undoes, at most once.
CREATE TABLE paper_settlements (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id  uuid NOT NULL,
    contract_id  uuid NOT NULL,
    moved_out_on date,  -- set on a settlement, empty on an undo
    undoes_id    uuid UNIQUE,
    request_id   uuid NOT NULL,
    at           timestamptz NOT NULL DEFAULT now(),
    CHECK ((undoes_id IS NULL) = (moved_out_on IS NOT NULL)),
    FOREIGN KEY (landlord_id, contract_id) REFERENCES contracts (landlord_id, id),
    FOREIGN KEY (landlord_id, contract_id, undoes_id) REFERENCES paper_settlements (landlord_id, contract_id, id),
    UNIQUE (landlord_id, contract_id, id),
    UNIQUE (landlord_id, request_id)
);

-- Dated terms of a contract (FR-8, FR-9). valid_to is exclusive; empty = open. Deleted with a mistaken contract (FR-12).
CREATE TABLE contract_rents (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id uuid NOT NULL,
    contract_id uuid NOT NULL,
    rent        bigint NOT NULL CHECK (rent BETWEEN 0 AND 1000000000),
    valid_from  date NOT NULL,
    valid_to    date CHECK (valid_to > valid_from),
    FOREIGN KEY (landlord_id, contract_id) REFERENCES contracts (landlord_id, id) ON DELETE CASCADE,
    UNIQUE (landlord_id, id),
    EXCLUDE USING gist (landlord_id WITH =, contract_id WITH =, daterange(valid_from, valid_to) WITH &&)
);

CREATE TABLE contract_vehicles (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id uuid NOT NULL,
    contract_id uuid NOT NULL,
    count       bigint NOT NULL CHECK (count BETWEEN 0 AND 1000),
    valid_from  date NOT NULL,
    valid_to    date CHECK (valid_to > valid_from),
    FOREIGN KEY (landlord_id, contract_id) REFERENCES contracts (landlord_id, id) ON DELETE CASCADE,
    UNIQUE (landlord_id, id),
    EXCLUDE USING gist (landlord_id WITH =, contract_id WITH =, daterange(valid_from, valid_to) WITH &&)
);

CREATE TABLE contract_occupants (
    id             uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id    uuid NOT NULL,
    contract_id    uuid NOT NULL,
    tenant_id      uuid NOT NULL,
    valid_from     date NOT NULL,
    valid_to       date CHECK (valid_to > valid_from),
    representative boolean NOT NULL DEFAULT false,
    FOREIGN KEY (landlord_id, contract_id) REFERENCES contracts (landlord_id, id) ON DELETE CASCADE,
    FOREIGN KEY (landlord_id, tenant_id) REFERENCES tenants (landlord_id, id), -- a tenant in a contract can't be deleted
    UNIQUE (landlord_id, id),
    EXCLUDE USING gist (landlord_id WITH =, contract_id WITH =, tenant_id WITH =, daterange(valid_from, valid_to) WITH &&),
    EXCLUDE USING gist (landlord_id WITH =, contract_id WITH =, daterange(valid_from, valid_to) WITH &&) WHERE (representative)
);

-- Empty is "not known yet", never "no" (Q-29). Lease start is the contract's start_date.
CREATE TABLE contract_evn_facts (
    id              uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id     uuid NOT NULL,
    contract_id     uuid NOT NULL,
    valid_from      date NOT NULL,
    valid_to        date CHECK (valid_to > valid_from),
    category        text CHECK (category IN ('family', 'student', 'worker', 'other')),
    fully_declared  boolean,
    declared_people bigint CHECK (declared_people BETWEEN 0 AND 100),
    direct_supplier boolean,
    lease_end       date,
    FOREIGN KEY (landlord_id, contract_id) REFERENCES contracts (landlord_id, id) ON DELETE CASCADE,
    UNIQUE (landlord_id, id),
    EXCLUDE USING gist (landlord_id WITH =, contract_id WITH =, daterange(valid_from, valid_to) WITH &&)
);

-- A room's meter, kept for the next contract; its readings carry the values. Row 5 adds replacement (DEC-3).
CREATE TABLE meters (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id uuid NOT NULL,
    building_id uuid NOT NULL,
    room_id     uuid NOT NULL,
    kind        text NOT NULL CHECK (kind IN ('electricity', 'water')),
    FOREIGN KEY (landlord_id, building_id, room_id) REFERENCES rooms (landlord_id, building_id, id),
    UNIQUE (landlord_id, id),
    UNIQUE (landlord_id, room_id, id),
    UNIQUE (landlord_id, room_id, kind)
);

-- Start readings in this row (FR-6); row 5 adds monthly readings. Contract and meter share the reading's room.
CREATE TABLE readings (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id uuid NOT NULL,
    room_id     uuid NOT NULL,
    contract_id uuid NOT NULL,
    meter_id    uuid NOT NULL,
    type        text NOT NULL CHECK (type = 'start'),
    value       bigint NOT NULL CHECK (value BETWEEN 0 AND 100000000),
    read_on     date NOT NULL,
    FOREIGN KEY (landlord_id, room_id, contract_id) REFERENCES contracts (landlord_id, room_id, id) ON DELETE CASCADE,
    FOREIGN KEY (landlord_id, room_id, meter_id) REFERENCES meters (landlord_id, room_id, id),
    UNIQUE (landlord_id, id)
);
CREATE UNIQUE INDEX readings_one_start ON readings (landlord_id, contract_id, meter_id) WHERE type = 'start';

-- Held money (domain.md §8). Insert-only: a wrong entry is corrected by one reversal of the same amount (FR-5).
CREATE TABLE deposit_entries (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id uuid NOT NULL,
    contract_id uuid NOT NULL,
    type        text NOT NULL CHECK (type IN ('opening', 'received', 'reversal')),
    amount      bigint NOT NULL CHECK (amount BETWEEN 1 AND 1000000000),
    entry_date  date NOT NULL,
    reverses_id uuid UNIQUE, -- reversed at most once
    request_id  uuid NOT NULL,
    at          timestamptz NOT NULL DEFAULT now(),
    CHECK ((type = 'reversal') = (reverses_id IS NOT NULL)),
    FOREIGN KEY (landlord_id, contract_id) REFERENCES contracts (landlord_id, id), -- a contract with entries can't be deleted
    FOREIGN KEY (landlord_id, reverses_id) REFERENCES deposit_entries (landlord_id, id),
    UNIQUE (landlord_id, id),
    UNIQUE (landlord_id, request_id)
);

-- A contract is settled on paper while its latest settlement isn't undone (FR-11).
-- +goose StatementBegin
CREATE FUNCTION contract_settled(c uuid) RETURNS boolean LANGUAGE sql STABLE SET search_path = public, pg_temp AS $$
    SELECT EXISTS (SELECT 1 FROM paper_settlements s WHERE s.contract_id = c AND s.undoes_id IS NULL
                   AND NOT EXISTS (SELECT 1 FROM paper_settlements u WHERE u.undoes_id = s.id))
$$;
-- +goose StatementEnd

-- Setup is fixed for good once any contract exists, cancelled ones included (FR-1, Q-30).
-- +goose StatementBegin
CREATE FUNCTION rental_setup_fixed() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM contracts WHERE landlord_id = OLD.landlord_id) THEN
        RAISE EXCEPTION 'rental_setup is fixed once a contract exists';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER rental_setup_fixed BEFORE UPDATE ON rental_setup FOR EACH ROW EXECUTE FUNCTION rental_setup_fixed();

-- opening_confirmed only for an existing contract in app mode and never beside a live opening entry (FR-4); a settled
-- contract can't be cancelled, nor one holding a deposit, and a cancelled one never changes again (FR-11, FR-12).
-- +goose StatementBegin
CREATE FUNCTION contracts_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    IF TG_OP = 'UPDATE' AND OLD.cancelled_at IS NOT NULL THEN
        RAISE EXCEPTION 'a cancelled contract can''t change';
    END IF;
    IF NEW.opening_confirmed AND EXISTS (SELECT 1 FROM deposit_entries e WHERE e.contract_id = NEW.id AND e.type = 'opening'
            AND NOT EXISTS (SELECT 1 FROM deposit_entries r WHERE r.reverses_id = e.id)) THEN
        RAISE EXCEPTION 'a confirmed 0 can''t stand beside a live opening deposit';
    END IF;
    IF NEW.opening_confirmed AND NOT (NEW.existing AND EXISTS (
            SELECT 1 FROM rental_setup WHERE landlord_id = NEW.landlord_id AND deposit_mode = 'app')) THEN
        RAISE EXCEPTION 'an opening deposit is only for an existing contract in app mode';
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.cancelled_at IS NOT NULL AND OLD.cancelled_at IS NULL AND contract_settled(NEW.id) THEN
        RAISE EXCEPTION 'a contract settled on paper can''t be cancelled';
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.cancelled_at IS NOT NULL AND OLD.cancelled_at IS NULL AND (SELECT coalesce(sum(CASE WHEN type = 'reversal'
            THEN -amount ELSE amount END), 0) FROM deposit_entries WHERE contract_id = NEW.id) <> 0 THEN
        RAISE EXCEPTION 'a contract can''t be cancelled while a deposit is held';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER contracts_rules BEFORE INSERT OR UPDATE ON contracts FOR EACH ROW EXECUTE FUNCTION contracts_rules();

-- A room with a live or coming contract can't be archived (FR-7). Archiving holds the room's row lock; creating a contract and
-- undoing a settlement lock the room FOR SHARE and refuse an archived room, so the two never cross.
-- +goose StatementBegin
CREATE FUNCTION rooms_archive_free() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    IF NEW.archived_at IS NOT NULL AND OLD.archived_at IS NULL AND EXISTS (
            SELECT 1 FROM contracts WHERE landlord_id = NEW.landlord_id AND room_id = NEW.id AND cancelled_at IS NULL
            AND (moved_out_on IS NULL OR moved_out_on > (now() AT TIME ZONE 'Asia/Ho_Chi_Minh')::date)) THEN
        RAISE EXCEPTION 'a room with a live or coming contract can''t be archived';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER rooms_archive_free BEFORE UPDATE OF archived_at ON rooms FOR EACH ROW EXECUTE FUNCTION rooms_archive_free();

-- A settlement only for a contract that isn't cancelled or settled already; an undo only of a settlement (FR-11, DEC-5).
-- +goose StatementBegin
CREATE FUNCTION paper_settlements_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    IF NEW.undoes_id IS NULL AND EXISTS (SELECT 1 FROM contracts WHERE id = NEW.contract_id AND cancelled_at IS NOT NULL) THEN
        RAISE EXCEPTION 'a cancelled contract can''t be settled';
    END IF;
    IF NEW.undoes_id IS NULL AND contract_settled(NEW.contract_id) THEN
        RAISE EXCEPTION 'the contract is settled already';
    END IF;
    -- Not found includes an undo naming its own id, which the foreign key would accept.
    IF NEW.undoes_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM paper_settlements WHERE id = NEW.undoes_id AND undoes_id IS NULL) THEN
        RAISE EXCEPTION 'an undo names an existing settlement, not an undo';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER paper_settlements_rules BEFORE INSERT ON paper_settlements FOR EACH ROW EXECUTE FUNCTION paper_settlements_rules();

-- contracts.moved_out_on is the live settlement's date, or empty without one (FR-11). Checked at commit, so the code may write
-- either row first. shortcut: holds while settling on paper is the only move-out; row 10's settlement must extend it.
-- +goose StatementBegin
CREATE FUNCTION contract_move_out_agrees() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
    c uuid := coalesce((to_jsonb(NEW)->>'contract_id')::uuid, NEW.id);
BEGIN
    IF EXISTS (SELECT 1 FROM contracts k WHERE k.id = c AND k.moved_out_on IS DISTINCT FROM (
            SELECT s.moved_out_on FROM paper_settlements s WHERE s.contract_id = c AND s.undoes_id IS NULL
            AND NOT EXISTS (SELECT 1 FROM paper_settlements u WHERE u.undoes_id = s.id))) THEN
        RAISE EXCEPTION 'the contract''s move-out date disagrees with its settlement' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE CONSTRAINT TRIGGER contracts_move_out_agrees AFTER INSERT OR UPDATE OF moved_out_on ON contracts
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION contract_move_out_agrees();
CREATE CONSTRAINT TRIGGER paper_settlements_move_out_agrees AFTER INSERT ON paper_settlements
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION contract_move_out_agrees();

-- Deposit entries: none on a closed contract; an opening only for an existing app-mode contract and one live at a time; a
-- reversal of an opening or received entry of the same contract, for its amount (FR-4, FR-5). The CHECKs run after this.
-- +goose StatementBegin
CREATE FUNCTION deposit_entries_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
    target deposit_entries;
BEGIN
    IF EXISTS (SELECT 1 FROM contracts WHERE id = NEW.contract_id AND cancelled_at IS NOT NULL) OR contract_settled(NEW.contract_id) THEN
        RAISE EXCEPTION 'the contract is settled or cancelled';
    END IF;
    IF NEW.type = 'opening' THEN
        IF NOT EXISTS (SELECT 1 FROM contracts c JOIN rental_setup s ON s.landlord_id = c.landlord_id
                       WHERE c.id = NEW.contract_id AND c.existing AND s.deposit_mode = 'app') THEN
            RAISE EXCEPTION 'an opening deposit is only for an existing contract in app mode';
        END IF;
        IF EXISTS (SELECT 1 FROM deposit_entries e WHERE e.contract_id = NEW.contract_id AND e.type = 'opening'
                   AND NOT EXISTS (SELECT 1 FROM deposit_entries r WHERE r.reverses_id = e.id)) THEN
            RAISE EXCEPTION 'the contract already has a live opening deposit';
        END IF;
        IF EXISTS (SELECT 1 FROM contracts WHERE id = NEW.contract_id AND opening_confirmed) THEN
            RAISE EXCEPTION 'clear the confirmed 0 before entering an opening deposit';
        END IF;
    END IF;
    IF NEW.type = 'reversal' AND NEW.reverses_id IS NOT NULL THEN
        SELECT * INTO target FROM deposit_entries WHERE id = NEW.reverses_id;
        -- Not found includes a reversal naming its own id, which the foreign key would accept.
        IF target.id IS NULL OR (target.contract_id <> NEW.contract_id OR target.type = 'reversal' OR target.amount <> NEW.amount) THEN
            RAISE EXCEPTION 'a reversal names an opening or received entry of its contract, for the same amount';
        END IF;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER deposit_entries_rules BEFORE INSERT ON deposit_entries FOR EACH ROW EXECUTE FUNCTION deposit_entries_rules();

-- Money and settlement entries only grow, for every role. Not on TRUNCATE: testdb.Solo empties the solo database with it.
-- +goose StatementBegin
CREATE FUNCTION insert_only() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    RAISE EXCEPTION '% is insert-only', TG_TABLE_NAME;
END $$;
-- +goose StatementEnd
CREATE TRIGGER deposit_entries_insert_only BEFORE UPDATE OR DELETE ON deposit_entries FOR EACH ROW EXECUTE FUNCTION insert_only();
CREATE TRIGGER paper_settlements_insert_only BEFORE UPDATE OR DELETE ON paper_settlements FOR EACH ROW EXECUTE FUNCTION insert_only();

-- Only start readings go with a deleted contract; row 5's readings block the delete instead (FR-12).
-- +goose StatementBegin
CREATE FUNCTION readings_delete_start_only() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    IF OLD.type <> 'start' THEN
        RAISE EXCEPTION 'only start readings are deleted with a contract';
    END IF;
    RETURN OLD;
END $$;
-- +goose StatementEnd
CREATE TRIGGER readings_delete_start_only BEFORE DELETE ON readings FOR EACH ROW EXECUTE FUNCTION readings_delete_start_only();

-- Dated rows start inside their contract; a rent starts on move-in or a day 1 (Q-28); a lease ends after move-in.
-- +goose StatementBegin
CREATE FUNCTION dated_inside_contract() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
    s date;
    o date;
    lease date := (to_jsonb(NEW)->>'lease_end')::date;
BEGIN
    SELECT start_date, moved_out_on INTO s, o FROM contracts WHERE id = NEW.contract_id AND landlord_id = NEW.landlord_id;
    IF s IS NULL THEN
        RETURN NEW; -- the foreign key refuses it
    END IF;
    IF NEW.valid_from < s OR NEW.valid_from >= o THEN
        RAISE EXCEPTION 'a dated row starts inside its contract' USING ERRCODE = 'check_violation';
    END IF;
    IF TG_TABLE_NAME = 'contract_rents' AND NEW.valid_from <> s AND extract(day FROM NEW.valid_from) <> 1 THEN
        RAISE EXCEPTION 'a new rent starts on the first day of a month' USING ERRCODE = 'check_violation';
    END IF;
    IF lease <= s THEN
        RAISE EXCEPTION 'a lease ends after move-in' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER contract_rents_inside BEFORE INSERT ON contract_rents FOR EACH ROW EXECUTE FUNCTION dated_inside_contract();
CREATE TRIGGER contract_vehicles_inside BEFORE INSERT ON contract_vehicles FOR EACH ROW EXECUTE FUNCTION dated_inside_contract();
CREATE TRIGGER contract_occupants_inside BEFORE INSERT ON contract_occupants FOR EACH ROW EXECUTE FUNCTION dated_inside_contract();
CREATE TRIGGER contract_evn_facts_inside BEFORE INSERT ON contract_evn_facts FOR EACH ROW EXECUTE FUNCTION dated_inside_contract();

-- A dated row never changes except its end, set once, as charge_rules (SPEC-03 FR-6).
-- +goose StatementBegin
CREATE FUNCTION dated_end_once() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    IF OLD.valid_to IS NULL AND NEW.valid_to IS NOT NULL AND to_jsonb(NEW) - 'valid_to' = to_jsonb(OLD) - 'valid_to' THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION '% can''t change: only an open valid_to may be set, once', TG_TABLE_NAME;
END $$;
-- +goose StatementEnd
CREATE TRIGGER contract_rents_end_once BEFORE UPDATE ON contract_rents FOR EACH ROW EXECUTE FUNCTION dated_end_once();
CREATE TRIGGER contract_vehicles_end_once BEFORE UPDATE ON contract_vehicles FOR EACH ROW EXECUTE FUNCTION dated_end_once();
CREATE TRIGGER contract_occupants_end_once BEFORE UPDATE ON contract_occupants FOR EACH ROW EXECUTE FUNCTION dated_end_once();
CREATE TRIGGER contract_evn_facts_end_once BEFORE UPDATE ON contract_evn_facts FOR EACH ROW EXECUTE FUNCTION dated_end_once();

-- One log entry per changed row (FR-14, Q-25). Never on tenants: names, phones and ID numbers stay out of the log.
CREATE TRIGGER rental_setup_log AFTER INSERT OR UPDATE OR DELETE ON rental_setup FOR EACH ROW EXECUTE FUNCTION log_change();
CREATE TRIGGER contracts_log AFTER INSERT OR UPDATE OR DELETE ON contracts FOR EACH ROW EXECUTE FUNCTION log_change();
CREATE TRIGGER paper_settlements_log AFTER INSERT ON paper_settlements FOR EACH ROW EXECUTE FUNCTION log_change();
CREATE TRIGGER contract_rents_log AFTER INSERT OR UPDATE OR DELETE ON contract_rents FOR EACH ROW EXECUTE FUNCTION log_change();
CREATE TRIGGER contract_vehicles_log AFTER INSERT OR UPDATE OR DELETE ON contract_vehicles FOR EACH ROW EXECUTE FUNCTION log_change();
CREATE TRIGGER contract_occupants_log AFTER INSERT OR UPDATE OR DELETE ON contract_occupants FOR EACH ROW EXECUTE FUNCTION log_change();
CREATE TRIGGER contract_evn_facts_log AFTER INSERT OR UPDATE OR DELETE ON contract_evn_facts FOR EACH ROW EXECUTE FUNCTION log_change();
CREATE TRIGGER meters_log AFTER INSERT OR UPDATE OR DELETE ON meters FOR EACH ROW EXECUTE FUNCTION log_change();
CREATE TRIGGER readings_log AFTER INSERT OR UPDATE OR DELETE ON readings FOR EACH ROW EXECUTE FUNCTION log_change();
CREATE TRIGGER deposit_entries_log AFTER INSERT ON deposit_entries FOR EACH ROW EXECUTE FUNCTION log_change();

-- Isolation: each table sees only the landlord set for the transaction; not set → no rows (database.md §1).
-- +goose StatementBegin
DO $$
DECLARE
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['rental_setup', 'tenants', 'contracts', 'paper_settlements', 'contract_rents', 'contract_vehicles',
                             'contract_occupants', 'contract_evn_facts', 'meters', 'readings', 'deposit_entries'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY %I ON %I
            USING (landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid)
            WITH CHECK (landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid)$p$, t || '_own', t);
    END LOOP;
END $$;
-- +goose StatementEnd

-- Grants: exactly SPEC-04 §3, by column where a table may change. Nothing for PUBLIC.
REVOKE ALL ON rental_setup, tenants, contracts, paper_settlements, contract_rents, contract_vehicles, contract_occupants,
    contract_evn_facts, meters, readings, deposit_entries FROM PUBLIC;
REVOKE EXECUTE ON FUNCTION contract_settled(uuid), rental_setup_fixed(), contracts_rules(), rooms_archive_free(),
    paper_settlements_rules(), deposit_entries_rules(), insert_only(), readings_delete_start_only(), dated_inside_contract(),
    dated_end_once(), contract_move_out_agrees() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION contract_settled(uuid) TO app;
GRANT SELECT, INSERT, UPDATE (first_period, deposit_mode) ON rental_setup TO app;
GRANT SELECT, INSERT, DELETE, UPDATE (full_name, phone, id_number) ON tenants TO app;
GRANT SELECT, INSERT, DELETE, UPDATE (moved_out_on, opening_confirmed, cancelled_at, cancel_reason) ON contracts TO app;
GRANT SELECT, INSERT ON paper_settlements, meters, readings, deposit_entries TO app;
GRANT SELECT, INSERT, DELETE, UPDATE (valid_to) ON contract_rents, contract_vehicles, contract_occupants, contract_evn_facts TO app;

-- +goose Down
DROP TRIGGER rooms_archive_free ON rooms;
DROP TABLE deposit_entries, readings, meters, contract_evn_facts, contract_occupants, contract_vehicles, contract_rents,
    paper_settlements, contracts, tenants, rental_setup;
DROP FUNCTION contract_settled(uuid), rental_setup_fixed(), contracts_rules(), rooms_archive_free(), paper_settlements_rules(),
    deposit_entries_rules(), insert_only(), readings_delete_start_only(), dated_inside_contract(), dated_end_once(),
    contract_move_out_agrees();
