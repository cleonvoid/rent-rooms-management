-- SPEC-06 §3 Data: EVN invoices, bills with their lines and reading links, adjustments, and what she stores before issuing
-- (rent overrides, room-check acknowledgements, mixed-building reviews, reconciliation dates). All landlord-owned: forced RLS,
-- every link carries landlord_id. The database alone keeps an issued bill from changing (FR-19), one live bill per contract
-- and month, readings under a live bill locked (FR-18), and contracts with bills from being cancelled, deleted or settled
-- against them (FR-22). Every change but a bill's lines and reading links (frozen in its snapshot) is logged (FR-24).

-- +goose Up

-- bill_readings links a reading through its contract, so a bill can't lock another contract's reading.
ALTER TABLE readings ADD CONSTRAINT readings_contract_id UNIQUE (landlord_id, contract_id, id);

CREATE TABLE evn_invoices (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id uuid NOT NULL,
    building_id uuid NOT NULL,
    period      date NOT NULL CHECK (extract(day FROM period) = 1),
    kwh         bigint NOT NULL CHECK (kwh BETWEEN 0 AND 100000000),
    amount      bigint NOT NULL CHECK (amount BETWEEN 1 AND 10000000000), -- with VAT, as the room charges (FR-10)
    version     int NOT NULL DEFAULT 1 CHECK (version >= 1),
    FOREIGN KEY (landlord_id, building_id) REFERENCES buildings (landlord_id, id),
    UNIQUE (landlord_id, id),
    UNIQUE (landlord_id, building_id, period)
);

CREATE TABLE bills (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id uuid NOT NULL,
    contract_id uuid NOT NULL,
    period      date NOT NULL CHECK (extract(day FROM period) = 1),
    type        text NOT NULL CHECK (type = 'monthly'), -- row 10 adds settlement
    total       bigint NOT NULL CHECK (total >= 0),
    snapshot    jsonb NOT NULL, -- ids and numbers only, never a name (FR-17)
    created_xid xid8 NOT NULL DEFAULT pg_current_xact_id(), -- the top-level transaction that issued it (FR-19)
    issued_at   timestamptz NOT NULL DEFAULT now(),
    issued_by   uuid NOT NULL,
    request_id  uuid NOT NULL,
    replaces_id uuid UNIQUE,
    voided_at   timestamptz,
    voided_by   uuid,
    void_reason text CHECK (void_reason IN ('wrong_reading', 'wrong_terms', 'issued_by_mistake')), -- DEC-4
    CHECK ((voided_at IS NULL) = (voided_by IS NULL) AND (voided_at IS NULL) = (void_reason IS NULL)),
    FOREIGN KEY (landlord_id, contract_id) REFERENCES contracts (landlord_id, id), -- a contract with bills can't be deleted
    FOREIGN KEY (landlord_id, contract_id, period, type, replaces_id) REFERENCES bills (landlord_id, contract_id, period, type, id),
    UNIQUE (landlord_id, id),
    UNIQUE (landlord_id, contract_id, id),
    UNIQUE (landlord_id, contract_id, period, type, id),
    UNIQUE (landlord_id, request_id, contract_id) -- a request issues a contract once (FR-16)
);
CREATE UNIQUE INDEX bills_one_live ON bills (landlord_id, contract_id, period, type) WHERE voided_at IS NULL;

CREATE TABLE bill_lines (
    id             uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id    uuid NOT NULL,
    bill_id        uuid NOT NULL,
    position       int NOT NULL CHECK (position >= 1),
    code           text NOT NULL CHECK (btrim(code) <> ''),
    fee_id         uuid,           -- empty on the rent line
    charge_rule_id uuid,           -- the rule the line used (SPEC-03 FR-11)
    quantity       text NOT NULL,  -- exact
    unit_price     bigint NOT NULL CHECK (unit_price >= 0),
    before_vat     bigint NOT NULL CHECK (before_vat >= 0),
    vat_bp         int NOT NULL CHECK (vat_bp BETWEEN 0 AND 10000),
    amount         bigint NOT NULL CHECK (amount >= 0),
    normal_rent    bigint CHECK (normal_rent >= 0), -- an overridden rent line: the amount without the override (FR-14)
    CHECK ((fee_id IS NULL) = (charge_rule_id IS NULL)),
    FOREIGN KEY (landlord_id, bill_id) REFERENCES bills (landlord_id, id),
    FOREIGN KEY (landlord_id, fee_id) REFERENCES fees (landlord_id, id),
    FOREIGN KEY (landlord_id, charge_rule_id) REFERENCES charge_rules (landlord_id, id), -- a used rule can't be deleted
    UNIQUE (landlord_id, id),
    UNIQUE (bill_id, position)
);

CREATE TABLE bill_readings (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id uuid NOT NULL,
    bill_id     uuid NOT NULL,
    contract_id uuid NOT NULL,
    reading_id  uuid NOT NULL,
    role        text NOT NULL CHECK (role IN ('start', 'previous', 'new')),
    FOREIGN KEY (landlord_id, contract_id, bill_id) REFERENCES bills (landlord_id, contract_id, id),
    FOREIGN KEY (landlord_id, contract_id, reading_id) REFERENCES readings (landlord_id, contract_id, id),
    UNIQUE (landlord_id, id),
    UNIQUE (bill_id, reading_id, role)
);
CREATE INDEX bill_readings_reading ON bill_readings (reading_id);

CREATE TABLE adjustments (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id uuid NOT NULL,
    contract_id uuid NOT NULL,
    bill_id     uuid NOT NULL,
    amount      bigint NOT NULL CHECK (amount <> 0 AND amount BETWEEN -1000000000 AND 1000000000),
    reason      text NOT NULL CHECK (reason IN ('discount', 'fee_waived', 'rent_correction', 'water_correction', 'other_fee')), -- Q-41
    request_id  uuid NOT NULL,
    adjusted_by uuid NOT NULL,
    at          timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (landlord_id, contract_id, bill_id) REFERENCES bills (landlord_id, contract_id, id),
    UNIQUE (landlord_id, id),
    UNIQUE (landlord_id, request_id)
);

CREATE TABLE rent_overrides (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id uuid NOT NULL,
    contract_id uuid NOT NULL,
    period      date NOT NULL CHECK (extract(day FROM period) = 1),
    amount      bigint NOT NULL CHECK (amount BETWEEN 0 AND 1000000000),
    reason      text NOT NULL CHECK (reason IN ('agreed_discount', 'partial_month', 'other')), -- DEC-4
    FOREIGN KEY (landlord_id, contract_id) REFERENCES contracts (landlord_id, id) ON DELETE CASCADE,
    UNIQUE (landlord_id, id),
    UNIQUE (landlord_id, contract_id, period)
);

CREATE TABLE room_check_acks (
    id                uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id       uuid NOT NULL,
    contract_id       uuid NOT NULL,
    period            date NOT NULL CHECK (extract(day FROM period) = 1),
    flat_amount       bigint NOT NULL CHECK (flat_amount >= 0),
    comparison_amount bigint NOT NULL CHECK (comparison_amount >= 0),
    acked_by          uuid NOT NULL,
    acked_at          timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (landlord_id, contract_id) REFERENCES contracts (landlord_id, id) ON DELETE CASCADE,
    UNIQUE (landlord_id, id)
);

CREATE TABLE invoice_reviews (
    id              uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id     uuid NOT NULL,
    invoice_id      uuid NOT NULL,
    invoice_version int NOT NULL CHECK (invoice_version >= 1),
    basis           text NOT NULL CHECK (basis IN ('own_evn_contract', 'family_point_b', 'checked_with_evn', 'other_checked')), -- DEC-2
    reviewed_by     uuid NOT NULL,
    reviewed_at     timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (landlord_id, invoice_id) REFERENCES evn_invoices (landlord_id, id),
    UNIQUE (landlord_id, id)
);

-- Every counted charge the review saw (FR-12): it is current only while the counted set is exactly this one.
CREATE TABLE invoice_review_items (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id uuid NOT NULL,
    review_id   uuid NOT NULL,
    contract_id uuid NOT NULL,
    amount      bigint NOT NULL CHECK (amount >= 0),
    covered     boolean NOT NULL,
    FOREIGN KEY (landlord_id, review_id) REFERENCES invoice_reviews (landlord_id, id),
    FOREIGN KEY (landlord_id, contract_id) REFERENCES contracts (landlord_id, id) ON DELETE RESTRICT, -- part of the record that let the other bills issue
    UNIQUE (landlord_id, id),
    UNIQUE (review_id, contract_id)
);

CREATE TABLE reconciliation_dates (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id uuid NOT NULL,
    contract_id uuid NOT NULL,
    period      date NOT NULL CHECK (extract(day FROM period) = 1),
    agreed_on   date NOT NULL, -- inside the VAT window of a whole month, [last day of M, day 7 of M+1] (SPEC-02 FR-11)
    CHECK (agreed_on >= period + interval '1 month' - interval '1 day' AND agreed_on < period + interval '1 month' + interval '7 days'),
    entered_by  uuid NOT NULL,
    entered_at  timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (landlord_id, contract_id) REFERENCES contracts (landlord_id, id) ON DELETE CASCADE,
    UNIQUE (landlord_id, id)
);

-- A bill: only for a contract neither cancelled nor settled; a replacement only of a voided bill; afterwards only voided,
-- once, while its contract isn't settled (FR-19, FR-20, DEC-6); never deleted.
-- +goose StatementBegin
CREATE FUNCTION bills_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
    void_cols text[] := ARRAY['voided_at', 'voided_by', 'void_reason'];
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'an issued bill is never deleted';
    END IF;
    IF EXISTS (SELECT 1 FROM contracts WHERE id = NEW.contract_id AND cancelled_at IS NOT NULL) OR contract_settled(NEW.contract_id) THEN
        RAISE EXCEPTION 'the contract is settled or cancelled';
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF NEW.voided_at IS NOT NULL THEN
            RAISE EXCEPTION 'a bill is issued live';
        END IF;
        IF NEW.replaces_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM bills WHERE id = NEW.replaces_id AND voided_at IS NOT NULL) THEN
            RAISE EXCEPTION 'a bill replaces a voided bill';
        END IF;
        RETURN NEW;
    END IF;
    IF OLD.voided_at IS NULL AND NEW.voided_at IS NOT NULL AND to_jsonb(NEW) - void_cols = to_jsonb(OLD) - void_cols THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'an issued bill never changes: it is only voided, once';
END $$;
-- +goose StatementEnd
CREATE TRIGGER bills_rules BEFORE INSERT OR UPDATE OR DELETE ON bills FOR EACH ROW EXECUTE FUNCTION bills_rules();

-- A bill's lines and reading links are written only in the transaction that issued it, so nothing is added later, a void
-- included (FR-19, PLAN-06 §4).
-- +goose StatementBegin
CREATE FUNCTION bill_part_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    IF TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION '% of an issued bill never change', TG_TABLE_NAME;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM bills WHERE id = NEW.bill_id AND created_xid = pg_current_xact_id()) THEN
        RAISE EXCEPTION '% are written only with their bill', TG_TABLE_NAME;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER bill_lines_rules BEFORE INSERT OR UPDATE OR DELETE ON bill_lines FOR EACH ROW EXECUTE FUNCTION bill_part_rules();
CREATE TRIGGER bill_readings_rules BEFORE INSERT OR UPDATE OR DELETE ON bill_readings FOR EACH ROW EXECUTE FUNCTION bill_part_rules();

-- At commit, an issued bill has at least one line and its lines add up to its total (FR-3, FR-19).
-- +goose StatementBegin
CREATE FUNCTION bill_lines_add_up() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM bill_lines WHERE bill_id = NEW.id)
            OR (SELECT sum(amount) FROM bill_lines WHERE bill_id = NEW.id) <> NEW.total THEN
        RAISE EXCEPTION 'a bill''s lines add up to its total' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE CONSTRAINT TRIGGER bills_lines_add_up AFTER INSERT ON bills DEFERRABLE INITIALLY DEFERRED FOR EACH ROW
    EXECUTE FUNCTION bill_lines_add_up();

-- An adjustment only on a live bill of a contract neither settled nor cancelled, never taking the bill below 0 (FR-21).
-- Callers lock the contract and then the bill first, so two adjustments or an adjustment and a void never cross.
-- +goose StatementBegin
CREATE FUNCTION adjustments_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
    b bills;
BEGIN
    SELECT * INTO b FROM bills WHERE id = NEW.bill_id;
    IF b.id IS NULL THEN
        RETURN NEW; -- the foreign key refuses it
    END IF;
    IF b.voided_at IS NOT NULL THEN
        RAISE EXCEPTION 'the bill is voided';
    END IF;
    IF contract_settled(NEW.contract_id) OR EXISTS (SELECT 1 FROM contracts WHERE id = NEW.contract_id AND cancelled_at IS NOT NULL) THEN
        RAISE EXCEPTION 'the contract is settled or cancelled';
    END IF;
    IF b.total + (SELECT coalesce(sum(amount), 0) FROM adjustments WHERE bill_id = b.id) + NEW.amount < 0 THEN
        RAISE EXCEPTION 'the bill would go below 0' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER adjustments_rules BEFORE INSERT ON adjustments FOR EACH ROW EXECUTE FUNCTION adjustments_rules();
CREATE TRIGGER adjustments_insert_only BEFORE UPDATE OR DELETE ON adjustments FOR EACH ROW EXECUTE FUNCTION insert_only();

-- An override is set or removed only while the month has no live bill (FR-14). A deleted contract has no bill, so the
-- cascade passes.
-- +goose StatementBegin
CREATE FUNCTION rent_overrides_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
    r rent_overrides := coalesce(NEW, OLD);
BEGIN
    IF EXISTS (SELECT 1 FROM bills WHERE contract_id = r.contract_id AND period = r.period AND voided_at IS NULL) THEN
        RAISE EXCEPTION 'the month already has a live bill';
    END IF;
    RETURN r;
END $$;
-- +goose StatementEnd
CREATE TRIGGER rent_overrides_rules BEFORE INSERT OR UPDATE OR DELETE ON rent_overrides FOR EACH ROW EXECUTE FUNCTION rent_overrides_rules();

-- A review item names a contract of the invoice's building only (FR-12).
-- +goose StatementBegin
CREATE FUNCTION invoice_review_items_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM invoice_reviews r JOIN evn_invoices i ON i.id = r.invoice_id JOIN contracts c ON c.building_id = i.building_id
                   WHERE r.id = NEW.review_id AND c.id = NEW.contract_id) THEN
        RAISE EXCEPTION 'the contract is not in the invoice''s building';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER invoice_review_items_rules BEFORE INSERT ON invoice_review_items FOR EACH ROW EXECUTE FUNCTION invoice_review_items_rules();

-- Acknowledgements, reviews and dates are never edited: a newer one replaces an older one. Acknowledgements and dates go with
-- a mistaken contract; a review item blocks its delete.
CREATE TRIGGER evn_invoices_no_delete BEFORE DELETE ON evn_invoices FOR EACH ROW EXECUTE FUNCTION insert_only();
CREATE TRIGGER room_check_acks_insert_only BEFORE UPDATE ON room_check_acks FOR EACH ROW EXECUTE FUNCTION insert_only();
CREATE TRIGGER invoice_reviews_insert_only BEFORE UPDATE OR DELETE ON invoice_reviews FOR EACH ROW EXECUTE FUNCTION insert_only();
CREATE TRIGGER invoice_review_items_insert_only BEFORE UPDATE OR DELETE ON invoice_review_items FOR EACH ROW EXECUTE FUNCTION insert_only();
CREATE TRIGGER reconciliation_dates_insert_only BEFORE UPDATE ON reconciliation_dates FOR EACH ROW EXECUTE FUNCTION insert_only();

-- A reading is locked while a live bill links it as either end of a usage (SPEC-05 FR-11, FR-18).
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION reading_locked(r uuid) RETURNS boolean LANGUAGE sql STABLE SET search_path = public, pg_temp AS $$
    SELECT EXISTS (SELECT 1 FROM bill_readings l JOIN bills b ON b.id = l.bill_id WHERE l.reading_id = r AND b.voided_at IS NULL)
$$;
-- +goose StatementEnd

-- Migration 5's contract rules, plus: no cancel while the contract has a live bill (FR-22).
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION contracts_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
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
    IF TG_OP = 'UPDATE' AND NEW.cancelled_at IS NOT NULL AND OLD.cancelled_at IS NULL
            AND EXISTS (SELECT 1 FROM bills WHERE contract_id = NEW.id AND voided_at IS NULL) THEN
        RAISE EXCEPTION 'a contract can''t be cancelled while it has a live bill';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- Migration 5's settlement rules, plus: no settlement whose move-out month or a later one has a live bill (FR-22, Q-35).
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION paper_settlements_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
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
    IF NEW.undoes_id IS NULL AND EXISTS (SELECT 1 FROM bills WHERE contract_id = NEW.contract_id AND voided_at IS NULL
            AND period >= date_trunc('month', NEW.moved_out_on)::date) THEN
        RAISE EXCEPTION 'the move-out month already has a live bill';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd

CREATE TRIGGER evn_invoices_log AFTER INSERT OR UPDATE ON evn_invoices FOR EACH ROW EXECUTE FUNCTION log_change();
CREATE TRIGGER bills_log AFTER INSERT OR UPDATE ON bills FOR EACH ROW EXECUTE FUNCTION log_change();
CREATE TRIGGER adjustments_log AFTER INSERT ON adjustments FOR EACH ROW EXECUTE FUNCTION log_change();
CREATE TRIGGER rent_overrides_log AFTER INSERT OR UPDATE OR DELETE ON rent_overrides FOR EACH ROW EXECUTE FUNCTION log_change();
CREATE TRIGGER room_check_acks_log AFTER INSERT OR DELETE ON room_check_acks FOR EACH ROW EXECUTE FUNCTION log_change();
CREATE TRIGGER invoice_reviews_log AFTER INSERT ON invoice_reviews FOR EACH ROW EXECUTE FUNCTION log_change();
CREATE TRIGGER invoice_review_items_log AFTER INSERT ON invoice_review_items FOR EACH ROW EXECUTE FUNCTION log_change();
CREATE TRIGGER reconciliation_dates_log AFTER INSERT OR DELETE ON reconciliation_dates FOR EACH ROW EXECUTE FUNCTION log_change();

-- +goose StatementBegin
DO $$
DECLARE
    t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['evn_invoices', 'bills', 'bill_lines', 'bill_readings', 'adjustments', 'rent_overrides',
                             'room_check_acks', 'invoice_reviews', 'invoice_review_items', 'reconciliation_dates'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format($p$CREATE POLICY %I ON %I
            USING (landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid)
            WITH CHECK (landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid)$p$, t || '_own', t);
    END LOOP;
END $$;
-- +goose StatementEnd

-- Grants: exactly SPEC-06 §3. Nothing for PUBLIC.
REVOKE ALL ON evn_invoices, bills, bill_lines, bill_readings, adjustments, rent_overrides, room_check_acks, invoice_reviews,
    invoice_review_items, reconciliation_dates FROM PUBLIC;
REVOKE EXECUTE ON FUNCTION bills_rules(), bill_part_rules(), bill_lines_add_up(), adjustments_rules(), rent_overrides_rules(), invoice_review_items_rules() FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE (kwh, amount, version) ON evn_invoices TO app;
GRANT SELECT, INSERT, UPDATE (voided_at, voided_by, void_reason) ON bills TO app;
GRANT SELECT, INSERT ON bill_lines, bill_readings, adjustments, room_check_acks, invoice_reviews, invoice_review_items,
    reconciliation_dates TO app;
GRANT SELECT, INSERT, DELETE ON rent_overrides TO app;

-- +goose Down
-- Refused while any bill exists: migration 9 can't hold them. FORCE is lifted to see every landlord's bills; an exception
-- rolls the whole Down back, FORCE included.
-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE bills NO FORCE ROW LEVEL SECURITY;
    IF EXISTS (SELECT 1 FROM bills) THEN
        RAISE EXCEPTION 'migration 9 can''t hold bills';
    END IF;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION reading_locked(r uuid) RETURNS boolean LANGUAGE sql STABLE SET search_path = public, pg_temp AS $$
    SELECT false
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION contracts_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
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

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION paper_settlements_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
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

DROP TABLE reconciliation_dates, invoice_review_items, invoice_reviews, room_check_acks, rent_overrides, adjustments,
    bill_readings, bill_lines, bills, evn_invoices;
DROP FUNCTION bills_rules(), bill_part_rules(), bill_lines_add_up(), adjustments_rules(), rent_overrides_rules(), invoice_review_items_rules();
ALTER TABLE readings DROP CONSTRAINT readings_contract_id;
