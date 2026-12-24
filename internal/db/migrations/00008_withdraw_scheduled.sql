-- +goose Up
-- A change scheduled for a later day can be withdrawn (PROOF-04 review, owner's choice): the later row is deleted and the row
-- it ended becomes open again. So besides setting an open end once, a dated row may clear its end when that end is still in
-- the future (Asia/Ho_Chi_Minh) and no later row of the same series exists: nothing billed or in force ever changes.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION dated_end_once() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
    later boolean;
BEGIN
    IF to_jsonb(NEW) - 'valid_to' <> to_jsonb(OLD) - 'valid_to' THEN
        RAISE EXCEPTION '% can''t change: only valid_to may', TG_TABLE_NAME;
    END IF;
    IF OLD.valid_to IS NULL AND NEW.valid_to IS NOT NULL THEN
        RETURN NEW;
    END IF;
    IF OLD.valid_to IS NOT NULL AND NEW.valid_to IS NULL
       AND OLD.valid_to > (now() AT TIME ZONE 'Asia/Ho_Chi_Minh')::date THEN
        IF TG_TABLE_NAME = 'contract_occupants' THEN
            EXECUTE format('SELECT EXISTS (SELECT 1 FROM %I WHERE contract_id = $1 AND tenant_id = $2::uuid AND id <> $3 AND valid_from >= $4)',
                TG_TABLE_NAME) INTO later USING OLD.contract_id, to_jsonb(OLD)->>'tenant_id', OLD.id, OLD.valid_to;
        ELSE
            EXECUTE format('SELECT EXISTS (SELECT 1 FROM %I WHERE contract_id = $1 AND id <> $2 AND valid_from >= $3)', TG_TABLE_NAME)
                INTO later USING OLD.contract_id, OLD.id, OLD.valid_to;
        END IF;
        IF NOT later THEN
            RETURN NEW;
        END IF;
    END IF;
    RAISE EXCEPTION '% can''t change: an end is set once, or cleared only while it is still ahead with nothing after it', TG_TABLE_NAME;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION dated_end_once() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    IF OLD.valid_to IS NULL AND NEW.valid_to IS NOT NULL AND to_jsonb(NEW) - 'valid_to' = to_jsonb(OLD) - 'valid_to' THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION '% can''t change: only an open valid_to may be set, once', TG_TABLE_NAME;
END $$;
-- +goose StatementEnd
