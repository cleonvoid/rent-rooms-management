-- SPEC-05 §3 Data: monthly readings beside row 4's start readings, on one table. A monthly row is its cell's version holder
-- (FR-9); a meter replacement is stored on it (DEC-1); a cleared value stays as an empty row (DEC-2). The database refuses
-- writes to a cancelled, settled or locked cell's rows (FR-11) and changes of what a reading is.

-- +goose Up

ALTER TABLE readings
    ADD COLUMN period         date,   -- the month the reading belongs to, day 1 (Q-6)
    ADD COLUMN version        int,    -- monthly only: the cell's version, from 1
    ADD COLUMN edit_id        uuid,   -- monthly only: the edit that made the version
    ADD COLUMN old_final      bigint, -- monthly only: the replaced meter's final reading (FR-7)
    ADD COLUMN new_start      bigint, -- monthly only: the new meter's start reading (FR-7)
    ADD COLUMN accepted_usage bigint; -- monthly only: the high usage she accepted (FR-5)

-- Backfill under forced RLS (SPEC-05 §3, revision 3): owner is NOBYPASSRLS, and each update writes a log entry that
-- activity_log's policy accepts only under its row's landlord. FORCE is lifted only to list the landlords; each landlord's rows
-- are then updated with app.landlord_id set for this transaction.
-- +goose StatementBegin
DO $$
DECLARE
    ls uuid[];
    l  uuid;
BEGIN
    ALTER TABLE readings NO FORCE ROW LEVEL SECURITY;
    SELECT coalesce(array_agg(DISTINCT landlord_id), '{}') INTO ls FROM readings;
    ALTER TABLE readings FORCE ROW LEVEL SECURITY;
    FOREACH l IN ARRAY ls LOOP
        PERFORM set_config('app.landlord_id', l::text, true);
        UPDATE readings SET period = date_trunc('month', read_on)::date;
    END LOOP;
    PERFORM set_config('app.landlord_id', '', true);
END $$;
-- +goose StatementEnd

DROP INDEX readings_one_start;
ALTER TABLE readings
    ALTER COLUMN period SET NOT NULL,
    ALTER COLUMN value DROP NOT NULL,
    DROP CONSTRAINT readings_type_check,
    ADD CONSTRAINT readings_type_check CHECK (type IN ('start', 'monthly')),
    ADD CONSTRAINT readings_period_day_1 CHECK (extract(day FROM period) = 1),
    ADD CONSTRAINT readings_start_fields CHECK (type = 'monthly' OR (value IS NOT NULL AND version IS NULL AND edit_id IS NULL
        AND old_final IS NULL AND new_start IS NULL AND accepted_usage IS NULL)),
    ADD CONSTRAINT readings_monthly_version CHECK (type = 'start' OR (version IS NOT NULL AND version >= 1 AND edit_id IS NOT NULL)),
    ADD CONSTRAINT readings_old_final_check CHECK (old_final BETWEEN 0 AND 100000000),
    ADD CONSTRAINT readings_new_start_check CHECK (new_start BETWEEN 0 AND 100000000),
    ADD CONSTRAINT readings_accepted_usage_check CHECK (accepted_usage >= 0),
    ADD CONSTRAINT readings_one_per_month UNIQUE (landlord_id, contract_id, meter_id, period, type);

-- Whether a reading is used by a live bill as either end of a usage (FR-11). No bills yet: row 6 replaces this.
-- +goose StatementBegin
CREATE FUNCTION reading_locked(r uuid) RETURNS boolean LANGUAGE sql STABLE SET search_path = public, pg_temp AS $$
    SELECT false
$$;
-- +goose StatementEnd

-- A reading never changes what it is, a start never its date, and nothing is written to a cancelled, settled or locked cell.
-- +goose StatementBegin
CREATE FUNCTION readings_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    IF TG_OP = 'UPDATE' AND (NEW.id, NEW.landlord_id, NEW.type, NEW.contract_id, NEW.meter_id, NEW.room_id, NEW.period)
            IS DISTINCT FROM (OLD.id, OLD.landlord_id, OLD.type, OLD.contract_id, OLD.meter_id, OLD.room_id, OLD.period) THEN
        RAISE EXCEPTION 'a reading''s id, landlord, type, contract, meter, room and month never change';
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.type = 'start' AND NEW.read_on <> OLD.read_on THEN
        RAISE EXCEPTION 'a start reading''s date never changes';
    END IF;
    IF EXISTS (SELECT 1 FROM contracts WHERE id = NEW.contract_id AND cancelled_at IS NOT NULL) OR contract_settled(NEW.contract_id) THEN
        RAISE EXCEPTION 'the contract is settled or cancelled';
    END IF;
    IF reading_locked(NEW.id) THEN
        RAISE EXCEPTION 'the reading is used by a live bill';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER readings_rules BEFORE INSERT OR UPDATE ON readings FOR EACH ROW EXECUTE FUNCTION readings_rules();

REVOKE EXECUTE ON FUNCTION reading_locked(uuid), readings_rules() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION reading_locked(uuid) TO app;
GRANT UPDATE (value, version, edit_id, read_on, old_final, new_start, accepted_usage) ON readings TO app;

-- +goose Down
-- Migration 8 holds one start per contract and meter and no monthly rows: refuse otherwise, changing nothing. FORCE is lifted
-- first, or owner would see no rows; an exception rolls the whole Down back, FORCE included.
-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE readings NO FORCE ROW LEVEL SECURITY;
    IF EXISTS (SELECT 1 FROM readings WHERE type <> 'start')
            OR EXISTS (SELECT 1 FROM readings GROUP BY landlord_id, contract_id, meter_id HAVING count(*) > 1) THEN
        RAISE EXCEPTION 'migration 8 can''t hold monthly readings or a second start reading per contract and meter';
    END IF;
    ALTER TABLE readings FORCE ROW LEVEL SECURITY;
END $$;
-- +goose StatementEnd
REVOKE UPDATE (value, version, edit_id, read_on, old_final, new_start, accepted_usage) ON readings FROM app;
DROP TRIGGER readings_rules ON readings;
DROP FUNCTION readings_rules(), reading_locked(uuid);
ALTER TABLE readings
    DROP CONSTRAINT readings_one_per_month,
    DROP CONSTRAINT readings_type_check,
    ADD CONSTRAINT readings_type_check CHECK (type = 'start'),
    ALTER COLUMN value SET NOT NULL,
    DROP COLUMN period, DROP COLUMN version, DROP COLUMN edit_id, DROP COLUMN old_final, DROP COLUMN new_start,
    DROP COLUMN accepted_usage;
CREATE UNIQUE INDEX readings_one_start ON readings (landlord_id, contract_id, meter_id) WHERE type = 'start';
