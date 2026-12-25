-- FIX-29: the database refuses two deposit writes that only the app refused, and finds a bill's adjustments by index. No row
-- changes: the rules run on new entries only.

-- +goose Up

-- Migration 13's rules, and: an undo waits until the deposit the move-out applied is reversed (SPEC-10 FR-16).
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION move_outs_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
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
        IF EXISTS (SELECT 1 FROM deposit_entries e WHERE e.move_out_id = NEW.undoes_id
                   AND NOT EXISTS (SELECT 1 FROM deposit_entries r WHERE r.reverses_id = e.id)) THEN
            RAISE EXCEPTION 'reverse the deposit the move-out applied before undoing it';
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

-- Migration 13's rules, and: a moved-out contract's opening and received deposits aren't reversed (SPEC-10 FR-12).
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION moved_out_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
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
        IF out AND EXISTS (SELECT 1 FROM deposit_entries WHERE id = NEW.reverses_id AND type IN ('opening', 'received')) THEN
            RAISE EXCEPTION 'a moved-out contract''s received deposits never change';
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

-- Every balance adds up a bill's adjustments.
CREATE INDEX adjustments_bill ON adjustments (landlord_id, bill_id);

-- +goose Down
DROP INDEX adjustments_bill;

-- Migration 13's rules, unchanged.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION move_outs_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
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

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION moved_out_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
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
