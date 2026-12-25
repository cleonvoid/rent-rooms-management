-- SPEC-10 §3 Data: a move-out recorded in the app, the settlement bill, deductions, deposit refunds and credit returns. A
-- contract is moved out while it has a live move-out (contract_moved_out); unlike a paper settlement (contract_settled), it
-- still takes payments, refunds and credit returns (FR-12). Date bounds against today are checked in Go, never here.

-- +goose Up

-- A move-out (DEC-1). An undo is its own entry naming the move-out it undoes, at most once (FR-16). Deductions are reason
-- codes and amounts only, kept for the replay check (FR-11, SPEC-10 C1).
CREATE TABLE move_outs (
    id                    uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id           uuid NOT NULL,
    contract_id           uuid NOT NULL,
    moved_out_on          date,  -- set on a move-out, empty on an undo
    undoes_id             uuid UNIQUE,
    notebook_checked      boolean NOT NULL DEFAULT false, -- FR-15
    electricity_unchecked boolean NOT NULL DEFAULT false, -- FR-6
    deductions            jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(deductions) = 'object'
                              AND deductions - ARRAY['damage', 'cleaning', 'other_fee'] = '{}'::jsonb),
    request_id            uuid NOT NULL,
    recorded_by           uuid NOT NULL,
    recorded_at           timestamptz NOT NULL DEFAULT now(),
    CHECK ((undoes_id IS NULL) = (moved_out_on IS NOT NULL)),
    FOREIGN KEY (landlord_id, contract_id) REFERENCES contracts (landlord_id, id) ON DELETE RESTRICT,
    FOREIGN KEY (landlord_id, contract_id, undoes_id) REFERENCES move_outs (landlord_id, contract_id, id),
    UNIQUE (landlord_id, contract_id, id),
    UNIQUE (landlord_id, request_id)
);

-- +goose StatementBegin
CREATE FUNCTION contract_moved_out(c uuid) RETURNS boolean LANGUAGE sql STABLE SET search_path = public, pg_temp AS $$
    SELECT EXISTS (SELECT 1 FROM move_outs m WHERE m.contract_id = c AND m.undoes_id IS NULL
                   AND NOT EXISTS (SELECT 1 FROM move_outs u WHERE u.undoes_id = m.id))
$$;
-- +goose StatementEnd

-- A move-out only for a contract that is open (not cancelled, settled on paper or moved out already), and not inside or before
-- a month with a live monthly bill (FR-10); an undo only of a move-out (FR-16).
-- +goose StatementBegin
CREATE FUNCTION move_outs_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    IF NEW.undoes_id IS NOT NULL THEN
        -- Not found includes an undo naming its own id, which the foreign key would accept.
        IF NOT EXISTS (SELECT 1 FROM move_outs WHERE id = NEW.undoes_id AND undoes_id IS NULL) THEN
            RAISE EXCEPTION 'an undo names an existing move-out, not an undo';
        END IF;
        -- FR-16: the settlement is voided first, and a refund or credit return reversed first.
        IF EXISTS (SELECT 1 FROM bills WHERE contract_id = NEW.contract_id AND type = 'settlement' AND voided_at IS NULL) THEN
            RAISE EXCEPTION 'void the settlement bill before undoing the move-out';
        END IF;
        IF EXISTS (SELECT 1 FROM deposit_entries e WHERE e.contract_id = NEW.contract_id AND e.type = 'refunded'
                   AND NOT EXISTS (SELECT 1 FROM deposit_entries r WHERE r.reverses_id = e.id))
                OR EXISTS (SELECT 1 FROM payments p WHERE p.contract_id = NEW.contract_id AND p.kind = 'credit_return'
                   AND p.reverses_id IS NULL AND NOT EXISTS (SELECT 1 FROM payments r WHERE r.reverses_id = p.id)) THEN
            RAISE EXCEPTION 'reverse the refund or credit return before undoing the move-out';
        END IF;
        RETURN NEW;
    END IF;
    IF EXISTS (SELECT 1 FROM contracts WHERE id = NEW.contract_id AND cancelled_at IS NOT NULL) OR contract_settled(NEW.contract_id) THEN
        RAISE EXCEPTION 'the contract is settled or cancelled';
    END IF;
    IF contract_moved_out(NEW.contract_id) THEN
        RAISE EXCEPTION 'the contract has moved out already';
    END IF;
    IF EXISTS (SELECT 1 FROM bills WHERE contract_id = NEW.contract_id AND type = 'monthly' AND voided_at IS NULL
            AND period >= date_trunc('month', NEW.moved_out_on)::date) THEN
        RAISE EXCEPTION 'the move-out month already has a live bill';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER move_outs_rules BEFORE INSERT ON move_outs FOR EACH ROW EXECUTE FUNCTION move_outs_rules();
CREATE TRIGGER move_outs_insert_only BEFORE UPDATE OR DELETE ON move_outs FOR EACH ROW EXECUTE FUNCTION insert_only();
CREATE TRIGGER move_outs_log AFTER INSERT ON move_outs FOR EACH ROW EXECUTE FUNCTION log_change();

-- contracts.moved_out_on is the live paper settlement's date or the live move-out's date, or empty with neither. Checked at
-- commit, so the code may write either row first. Replaces migration 5's shortcut.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION contract_move_out_agrees() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
    c uuid := coalesce((to_jsonb(NEW)->>'contract_id')::uuid, NEW.id);
BEGIN
    IF EXISTS (SELECT 1 FROM contracts k WHERE k.id = c AND k.moved_out_on IS DISTINCT FROM coalesce(
            (SELECT s.moved_out_on FROM paper_settlements s WHERE s.contract_id = c AND s.undoes_id IS NULL
             AND NOT EXISTS (SELECT 1 FROM paper_settlements u WHERE u.undoes_id = s.id)),
            (SELECT m.moved_out_on FROM move_outs m WHERE m.contract_id = c AND m.undoes_id IS NULL
             AND NOT EXISTS (SELECT 1 FROM move_outs u WHERE u.undoes_id = m.id)))) THEN
        RAISE EXCEPTION 'the contract''s move-out date disagrees with its settlement' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE CONSTRAINT TRIGGER move_outs_move_out_agrees AFTER INSERT ON move_outs
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION contract_move_out_agrees();

-- Bills: a settlement too, one live per contract whatever its period (domain.md §6).
ALTER TABLE bills DROP CONSTRAINT bills_type_check;
ALTER TABLE bills ADD CONSTRAINT bills_type_check CHECK (type IN ('monthly', 'settlement'));
CREATE UNIQUE INDEX bills_one_live_settlement ON bills (landlord_id, contract_id) WHERE type = 'settlement' AND voided_at IS NULL;
ALTER TABLE bills ADD CONSTRAINT bills_settlement_no_replaces CHECK (type <> 'settlement' OR replaces_id IS NULL);

-- Deposits: a refund (FR-13), with how it was paid; the application a move-out made names it (SPEC-10 C2).
ALTER TABLE deposit_entries DROP CONSTRAINT deposit_entries_type_check;
ALTER TABLE deposit_entries ADD CONSTRAINT deposit_entries_type_check CHECK (type IN ('opening', 'received', 'applied', 'reversal', 'refunded'));
ALTER TABLE deposit_entries
    ADD COLUMN method text CHECK (method IN ('cash', 'transfer')),
    ADD COLUMN move_out_id uuid UNIQUE, -- one automatic application per move-out
    ADD CONSTRAINT deposit_entries_refund_method CHECK ((type = 'refunded') = (method IS NOT NULL)),
    ADD CONSTRAINT deposit_entries_move_out_applied CHECK (move_out_id IS NULL OR type = 'applied'),
    ADD CONSTRAINT deposit_entries_move_out FOREIGN KEY (landlord_id, contract_id, move_out_id) REFERENCES move_outs (landlord_id, contract_id, id);

-- Held = opening + received - applied - refunded - reversals of opening or received + reversals of applied or refunded.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION deposit_held(c uuid) RETURNS bigint LANGUAGE sql STABLE SET search_path = public, pg_temp AS $$
    SELECT coalesce(sum(CASE
            WHEN e.type IN ('opening', 'received') THEN e.amount
            WHEN e.type IN ('applied', 'refunded') THEN -e.amount
            WHEN t.type IN ('applied', 'refunded') THEN e.amount
            ELSE -e.amount END), 0)::bigint
    FROM deposit_entries e LEFT JOIN deposit_entries t ON t.id = e.reverses_id
    WHERE e.contract_id = c
$$;
-- +goose StatementEnd

-- Migration 11's entry rules; a reversal of a refund puts the money back, as a reversal of an application does.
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
            RAISE EXCEPTION 'a reversal names an opening, received, applied or refunded entry of its contract, for the same amount';
        END IF;
        IF target.type IN ('applied', 'refunded') THEN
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

-- Payments: a credit return (FR-14, DEC-2) keeps cash or transfer in method; a reversal copies kind and method.
ALTER TABLE payments
    ADD COLUMN kind text NOT NULL DEFAULT 'payment' CHECK (kind IN ('payment', 'credit_return')),
    ADD CONSTRAINT payments_credit_return_method CHECK (kind = 'payment' OR method IN ('cash', 'transfer'));

-- What a moved-out contract refuses and allows (FR-12 to FR-14), on every table it touches, beside each table's own rules.
-- Callers hold the contract row lock, so two writes never pass these checks together.
-- +goose StatementBegin
CREATE FUNCTION moved_out_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
    c       uuid := coalesce((to_jsonb(NEW)->>'contract_id')::uuid, (to_jsonb(OLD)->>'contract_id')::uuid);
    out     boolean;
    b       bills;
    target  payments;
    net     bigint;
    due     bigint;
BEGIN
    IF TG_TABLE_NAME = 'contracts' THEN
        c := NEW.id;
    END IF;
    out := contract_moved_out(c);
    CASE TG_TABLE_NAME
    WHEN 'contract_rents', 'contract_vehicles', 'contract_occupants', 'contract_evn_facts', 'readings' THEN
        IF out THEN
            RAISE EXCEPTION '% of a moved-out contract never change', TG_TABLE_NAME;
        END IF;
    WHEN 'contracts' THEN
        IF out AND NEW.cancelled_at IS NOT NULL AND OLD.cancelled_at IS NULL THEN
            RAISE EXCEPTION 'a moved-out contract can''t be cancelled';
        END IF;
    WHEN 'paper_settlements' THEN
        IF out AND NEW.undoes_id IS NULL THEN
            RAISE EXCEPTION 'a moved-out contract can''t be settled on paper';
        END IF;
    WHEN 'deposit_entries' THEN
        IF out AND NEW.type IN ('opening', 'received') THEN
            RAISE EXCEPTION 'a moved-out contract takes no new deposit';
        END IF;
        IF NOT out AND NEW.type = 'refunded' THEN
            RAISE EXCEPTION 'a deposit is refunded only after the move-out';
        END IF;
    WHEN 'bills' THEN
        IF TG_OP = 'INSERT' AND NEW.type = 'settlement' AND NOT out THEN
            RAISE EXCEPTION 'a settlement bill needs a live move-out';
        END IF;
        IF NEW.type = 'monthly' AND out THEN
            RAISE EXCEPTION 'a moved-out contract''s monthly bills never change';
        END IF;
    WHEN 'adjustments' THEN
        SELECT * INTO b FROM bills WHERE id = NEW.bill_id;
        IF out AND b.type = 'monthly' THEN
            RAISE EXCEPTION 'a moved-out contract''s monthly bills never change';
        END IF;
    WHEN 'payments' THEN
        IF NEW.reverses_id IS NOT NULL THEN
            SELECT * INTO target FROM payments WHERE id = NEW.reverses_id;
            IF target.kind IS DISTINCT FROM NEW.kind THEN
                RAISE EXCEPTION 'a reversal has the kind of the payment it reverses';
            END IF;
        ELSIF NEW.kind = 'credit_return' AND NOT out THEN
            RAISE EXCEPTION 'credit is returned only after the move-out';
        END IF;
        -- Net paid after this row: payments and reversals of credit returns add; credit returns and reversals of payments take.
        SELECT coalesce(sum(CASE WHEN (p.kind = 'payment') = (p.reverses_id IS NULL) THEN p.amount ELSE -p.amount END), 0)
            INTO net FROM payments p WHERE p.contract_id = c;
        net := net + CASE WHEN (NEW.kind = 'payment') = (NEW.reverses_id IS NULL) THEN NEW.amount ELSE -NEW.amount END;
        -- A second reversal of one payment is left to its unique key (23505), as deposit_entries_rules() does.
        IF net < 0 AND NOT (NEW.reverses_id IS NOT NULL AND EXISTS (SELECT 1 FROM payments WHERE reverses_id = NEW.reverses_id)) THEN
            RAISE EXCEPTION 'net paid can''t go below 0: the credit was returned' USING ERRCODE = 'check_violation';
        END IF;
        IF NEW.kind = 'credit_return' AND NEW.reverses_id IS NULL THEN
            SELECT coalesce(sum(x.total + coalesce((SELECT sum(a.amount) FROM adjustments a WHERE a.bill_id = x.id), 0)), 0)
                INTO due FROM bills x WHERE x.contract_id = c AND x.voided_at IS NULL;
            IF due - net > 0 THEN
                RAISE EXCEPTION 'a credit return can''t exceed the credit' USING ERRCODE = 'check_violation';
            END IF;
        END IF;
    END CASE;
    RETURN coalesce(NEW, OLD);
END $$;
-- +goose StatementEnd
CREATE TRIGGER contract_rents_moved_out BEFORE INSERT OR UPDATE OR DELETE ON contract_rents FOR EACH ROW EXECUTE FUNCTION moved_out_rules();
CREATE TRIGGER contract_vehicles_moved_out BEFORE INSERT OR UPDATE OR DELETE ON contract_vehicles FOR EACH ROW EXECUTE FUNCTION moved_out_rules();
CREATE TRIGGER contract_occupants_moved_out BEFORE INSERT OR UPDATE OR DELETE ON contract_occupants FOR EACH ROW EXECUTE FUNCTION moved_out_rules();
CREATE TRIGGER contract_evn_facts_moved_out BEFORE INSERT OR UPDATE OR DELETE ON contract_evn_facts FOR EACH ROW EXECUTE FUNCTION moved_out_rules();
CREATE TRIGGER readings_moved_out BEFORE INSERT OR UPDATE ON readings FOR EACH ROW EXECUTE FUNCTION moved_out_rules();
CREATE TRIGGER contracts_moved_out BEFORE UPDATE ON contracts FOR EACH ROW EXECUTE FUNCTION moved_out_rules();
CREATE TRIGGER paper_settlements_moved_out BEFORE INSERT ON paper_settlements FOR EACH ROW EXECUTE FUNCTION moved_out_rules();
CREATE TRIGGER deposit_entries_moved_out BEFORE INSERT ON deposit_entries FOR EACH ROW EXECUTE FUNCTION moved_out_rules();
CREATE TRIGGER bills_moved_out BEFORE INSERT OR UPDATE ON bills FOR EACH ROW EXECUTE FUNCTION moved_out_rules();
CREATE TRIGGER adjustments_moved_out BEFORE INSERT ON adjustments FOR EACH ROW EXECUTE FUNCTION moved_out_rules();
CREATE TRIGGER payments_moved_out BEFORE INSERT ON payments FOR EACH ROW EXECUTE FUNCTION moved_out_rules();

ALTER TABLE move_outs ENABLE ROW LEVEL SECURITY;
ALTER TABLE move_outs FORCE ROW LEVEL SECURITY;
CREATE POLICY move_outs_own ON move_outs
    USING (landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid)
    WITH CHECK (landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid);

-- Grants: exactly SPEC-10 §3. Nothing for PUBLIC.
REVOKE ALL ON move_outs FROM PUBLIC;
REVOKE EXECUTE ON FUNCTION contract_moved_out(uuid), move_outs_rules(), moved_out_rules() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION contract_moved_out(uuid) TO app;
GRANT SELECT, INSERT ON move_outs TO app;

-- +goose Down
-- Refused while any move-out exists: migration 12 can't hold one, and every settlement bill, refund and credit return needs one
-- (move_outs is insert-only, so an undone move-out stays too). FORCE is lifted to see every landlord's rows and put back.
-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE move_outs NO FORCE ROW LEVEL SECURITY;
    IF EXISTS (SELECT 1 FROM move_outs) THEN
        RAISE EXCEPTION 'migration 12 can''t hold move-outs';
    END IF;
    ALTER TABLE move_outs FORCE ROW LEVEL SECURITY;
END $$;
-- +goose StatementEnd

DROP TRIGGER contract_rents_moved_out ON contract_rents;
DROP TRIGGER contract_vehicles_moved_out ON contract_vehicles;
DROP TRIGGER contract_occupants_moved_out ON contract_occupants;
DROP TRIGGER contract_evn_facts_moved_out ON contract_evn_facts;
DROP TRIGGER readings_moved_out ON readings;
DROP TRIGGER contracts_moved_out ON contracts;
DROP TRIGGER paper_settlements_moved_out ON paper_settlements;
DROP TRIGGER deposit_entries_moved_out ON deposit_entries;
DROP TRIGGER bills_moved_out ON bills;
DROP TRIGGER adjustments_moved_out ON adjustments;
DROP TRIGGER payments_moved_out ON payments;
DROP FUNCTION moved_out_rules();

ALTER TABLE payments DROP CONSTRAINT payments_credit_return_method, DROP COLUMN kind;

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

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION deposit_held(c uuid) RETURNS bigint LANGUAGE sql STABLE SET search_path = public, pg_temp AS $$
    SELECT coalesce(sum(CASE
            WHEN e.type IN ('opening', 'received') THEN e.amount
            WHEN e.type = 'applied' THEN -e.amount
            WHEN t.type = 'applied' THEN e.amount
            ELSE -e.amount END), 0)::bigint
    FROM deposit_entries e LEFT JOIN deposit_entries t ON t.id = e.reverses_id
    WHERE e.contract_id = c
$$;
-- +goose StatementEnd

ALTER TABLE deposit_entries DROP CONSTRAINT deposit_entries_move_out, DROP CONSTRAINT deposit_entries_move_out_applied,
    DROP CONSTRAINT deposit_entries_refund_method, DROP COLUMN move_out_id, DROP COLUMN method;
ALTER TABLE deposit_entries DROP CONSTRAINT deposit_entries_type_check;
ALTER TABLE deposit_entries ADD CONSTRAINT deposit_entries_type_check CHECK (type IN ('opening', 'received', 'applied', 'reversal'));

DROP INDEX bills_one_live_settlement;
ALTER TABLE bills DROP CONSTRAINT bills_settlement_no_replaces;
ALTER TABLE bills DROP CONSTRAINT bills_type_check;
ALTER TABLE bills ADD CONSTRAINT bills_type_check CHECK (type = 'monthly');

DROP TRIGGER move_outs_move_out_agrees ON move_outs;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION contract_move_out_agrees() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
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

DROP TABLE move_outs;
DROP FUNCTION move_outs_rules(), contract_moved_out(uuid);
