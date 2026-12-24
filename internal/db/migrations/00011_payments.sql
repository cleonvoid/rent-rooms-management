-- SPEC-07 §3 Data: payments, deposits applied to a debt, one formula for the deposit held, and the pairing of an application
-- with its payment. Date bounds (FR-4) need the clock and are checked in Go, never here.

-- +goose Up

-- A deposit can now be applied to a debt (FR-9); a reversal may name an applied entry (FR-10). The composite key lets a
-- payment name an entry of its own contract only.
ALTER TABLE deposit_entries DROP CONSTRAINT deposit_entries_type_check;
ALTER TABLE deposit_entries ADD CONSTRAINT deposit_entries_type_check CHECK (type IN ('opening', 'received', 'applied', 'reversal'));
ALTER TABLE deposit_entries ADD CONSTRAINT deposit_entries_contract_id UNIQUE (landlord_id, contract_id, id);

-- Held = opening + received - applied - reversals of opening or received + reversals of applied (FR-11). The one formula:
-- deposit_entries_rules(), contracts_rules() and rental.held() all call it.
-- +goose StatementBegin
CREATE FUNCTION deposit_held(c uuid) RETURNS bigint LANGUAGE sql STABLE SET search_path = public, pg_temp AS $$
    SELECT coalesce(sum(CASE
            WHEN e.type IN ('opening', 'received') THEN e.amount
            WHEN e.type = 'applied' THEN -e.amount
            WHEN t.type = 'applied' THEN e.amount
            ELSE -e.amount END), 0)::bigint
    FROM deposit_entries e LEFT JOIN deposit_entries t ON t.id = e.reverses_id
    WHERE e.contract_id = c
$$;
-- +goose StatementEnd

-- Migration 5's entry rules, plus: a reversal may name an applied entry, and no entry may leave held below 0 (FR-11).
-- Callers hold the contract row lock, so two entries never pass this check together.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION deposit_entries_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
    target deposit_entries;
    delta  bigint;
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
    delta := CASE WHEN NEW.type IN ('opening', 'received') THEN NEW.amount ELSE -NEW.amount END;
    IF NEW.type = 'reversal' AND NEW.reverses_id IS NOT NULL THEN
        SELECT * INTO target FROM deposit_entries WHERE id = NEW.reverses_id;
        -- Not found includes a reversal naming its own id, which the foreign key would accept.
        IF target.id IS NULL OR (target.contract_id <> NEW.contract_id OR target.type = 'reversal' OR target.amount <> NEW.amount) THEN
            RAISE EXCEPTION 'a reversal names an opening, received or applied entry of its contract, for the same amount';
        END IF;
        IF target.type = 'applied' THEN
            delta := NEW.amount;
        END IF;
    END IF;
    -- A second reversal of one entry is left to its unique key (23505), as in migration 5.
    IF deposit_held(NEW.contract_id) + delta < 0
            AND NOT (NEW.type = 'reversal' AND EXISTS (SELECT 1 FROM deposit_entries WHERE reverses_id = NEW.reverses_id)) THEN
        RAISE EXCEPTION 'the deposit held can''t go below 0';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- Money received for a contract (FR-3). Insert-only; a wrong one is corrected by one reversal (FR-8). A deposit payment links
-- its applied entry, and its reversal links the entry's reversal (FR-10). Nothing here says which bill a payment paid (FR-1).
CREATE TABLE payments (
    id               uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id      uuid NOT NULL,
    contract_id      uuid NOT NULL,
    amount           bigint NOT NULL CHECK (amount BETWEEN 1 AND 1000000000),
    method           text NOT NULL CHECK (method IN ('cash', 'transfer', 'deposit')),
    received_on      date NOT NULL,
    reverses_id      uuid UNIQUE, -- reversed at most once
    deposit_entry_id uuid UNIQUE,
    request_id       uuid NOT NULL,
    recorded_by      uuid NOT NULL,
    at               timestamptz NOT NULL DEFAULT now(),
    CHECK ((method = 'deposit') = (deposit_entry_id IS NOT NULL)),
    FOREIGN KEY (landlord_id, contract_id) REFERENCES contracts (landlord_id, id) ON DELETE RESTRICT,
    FOREIGN KEY (landlord_id, contract_id, reverses_id) REFERENCES payments (landlord_id, contract_id, id),
    FOREIGN KEY (landlord_id, contract_id, deposit_entry_id) REFERENCES deposit_entries (landlord_id, contract_id, id),
    UNIQUE (landlord_id, contract_id, id),
    UNIQUE (landlord_id, request_id)
);
CREATE INDEX payments_contract ON payments (contract_id);

-- No payment on a closed contract (FR-13); a reversal names a payment that isn't a reversal, for its amount and method (FR-8).
-- +goose StatementBegin
CREATE FUNCTION payments_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
    target payments;
BEGIN
    IF EXISTS (SELECT 1 FROM contracts WHERE id = NEW.contract_id AND cancelled_at IS NOT NULL) OR contract_settled(NEW.contract_id) THEN
        RAISE EXCEPTION 'the contract is settled or cancelled';
    END IF;
    IF NEW.reverses_id IS NOT NULL THEN
        SELECT * INTO target FROM payments WHERE id = NEW.reverses_id;
        IF target.id IS NULL OR target.reverses_id IS NOT NULL OR target.amount <> NEW.amount OR target.method <> NEW.method THEN
            RAISE EXCEPTION 'a reversal names a payment that isn''t a reversal, for the same amount and method';
        END IF;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER payments_rules BEFORE INSERT ON payments FOR EACH ROW EXECUTE FUNCTION payments_rules();
CREATE TRIGGER payments_insert_only BEFORE UPDATE OR DELETE ON payments FOR EACH ROW EXECUTE FUNCTION insert_only();
CREATE TRIGGER payments_log AFTER INSERT ON payments FOR EACH ROW EXECUTE FUNCTION log_change();

-- At commit (FR-10): a deposit payment links an applied entry of the same amount, and its reversal links that entry's
-- reversal; every applied entry, and every reversal of one, has exactly that payment. The keys make it "exactly one" and
-- "the same contract"; this checks that the other side exists and matches.
-- +goose StatementBegin
CREATE FUNCTION deposit_payment_pairs() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
    e deposit_entries;
    p payments;
BEGIN
    IF TG_TABLE_NAME = 'payments' THEN
        IF NEW.method <> 'deposit' THEN
            RETURN NULL;
        END IF;
        SELECT * INTO e FROM deposit_entries WHERE id = NEW.deposit_entry_id;
        IF e.amount <> NEW.amount THEN
            RAISE EXCEPTION 'a deposit payment and its deposit entry differ in amount';
        END IF;
        IF NEW.reverses_id IS NULL AND e.type <> 'applied' THEN
            RAISE EXCEPTION 'a deposit payment links an applied entry';
        END IF;
        IF NEW.reverses_id IS NOT NULL AND (e.type <> 'reversal'
                OR e.reverses_id IS DISTINCT FROM (SELECT deposit_entry_id FROM payments WHERE id = NEW.reverses_id)) THEN
            RAISE EXCEPTION 'a deposit payment''s reversal links the reversal of that payment''s entry';
        END IF;
        RETURN NULL;
    END IF;
    IF NEW.type = 'applied' THEN
        SELECT * INTO p FROM payments WHERE deposit_entry_id = NEW.id;
        IF p.id IS NULL OR p.reverses_id IS NOT NULL THEN
            RAISE EXCEPTION 'an applied entry needs its deposit payment';
        END IF;
    ELSIF NEW.type = 'reversal' AND EXISTS (SELECT 1 FROM deposit_entries WHERE id = NEW.reverses_id AND type = 'applied') THEN
        SELECT * INTO p FROM payments WHERE deposit_entry_id = NEW.id;
        IF p.id IS NULL OR p.reverses_id IS NULL THEN
            RAISE EXCEPTION 'an applied entry''s reversal needs its payment reversal';
        END IF;
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE CONSTRAINT TRIGGER payments_pairs AFTER INSERT ON payments
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION deposit_payment_pairs();
CREATE CONSTRAINT TRIGGER deposit_entries_pairs AFTER INSERT ON deposit_entries
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION deposit_payment_pairs();

-- Migration 10's contract rules, with held from deposit_held() and, new, no cancel while a payment isn't reversed (FR-14).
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
    IF TG_OP = 'UPDATE' AND NEW.cancelled_at IS NOT NULL AND OLD.cancelled_at IS NULL AND deposit_held(NEW.id) <> 0 THEN
        RAISE EXCEPTION 'a contract can''t be cancelled while a deposit is held';
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.cancelled_at IS NOT NULL AND OLD.cancelled_at IS NULL
            AND EXISTS (SELECT 1 FROM bills WHERE contract_id = NEW.id AND voided_at IS NULL) THEN
        RAISE EXCEPTION 'a contract can''t be cancelled while it has a live bill';
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.cancelled_at IS NOT NULL AND OLD.cancelled_at IS NULL
            AND EXISTS (SELECT 1 FROM payments p WHERE p.contract_id = NEW.id AND p.reverses_id IS NULL
                        AND NOT EXISTS (SELECT 1 FROM payments r WHERE r.reverses_id = p.id)) THEN
        RAISE EXCEPTION 'a contract can''t be cancelled while a payment isn''t reversed';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd

ALTER TABLE payments ENABLE ROW LEVEL SECURITY;
ALTER TABLE payments FORCE ROW LEVEL SECURITY;
CREATE POLICY payments_own ON payments
    USING (landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid)
    WITH CHECK (landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid);

-- Grants: exactly SPEC-07 §3. Nothing for PUBLIC.
REVOKE ALL ON payments FROM PUBLIC;
REVOKE EXECUTE ON FUNCTION deposit_held(uuid), payments_rules(), deposit_payment_pairs() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION deposit_held(uuid) TO app;
GRANT SELECT, INSERT ON payments TO app;

-- +goose Down
-- Refused while any payment or applied entry exists: migration 10 can't hold them. FORCE is lifted to see every landlord's
-- rows and put back on deposit_entries; an exception rolls the whole Down back, FORCE included.
-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE payments NO FORCE ROW LEVEL SECURITY;
    ALTER TABLE deposit_entries NO FORCE ROW LEVEL SECURITY;
    IF EXISTS (SELECT 1 FROM payments) OR EXISTS (SELECT 1 FROM deposit_entries WHERE type = 'applied') THEN
        RAISE EXCEPTION 'migration 10 can''t hold payments or applied deposits';
    END IF;
    ALTER TABLE deposit_entries FORCE ROW LEVEL SECURITY;
END $$;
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
    IF TG_OP = 'UPDATE' AND NEW.cancelled_at IS NOT NULL AND OLD.cancelled_at IS NULL
            AND EXISTS (SELECT 1 FROM bills WHERE contract_id = NEW.id AND voided_at IS NULL) THEN
        RAISE EXCEPTION 'a contract can''t be cancelled while it has a live bill';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION deposit_entries_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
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

DROP TRIGGER deposit_entries_pairs ON deposit_entries;
DROP TABLE payments;
DROP FUNCTION payments_rules(), deposit_payment_pairs(), deposit_held(uuid);
ALTER TABLE deposit_entries DROP CONSTRAINT deposit_entries_contract_id;
ALTER TABLE deposit_entries DROP CONSTRAINT deposit_entries_type_check;
ALTER TABLE deposit_entries ADD CONSTRAINT deposit_entries_type_check CHECK (type IN ('opening', 'received', 'reversal'));
