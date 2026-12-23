-- SPEC-02 §3 Data: dated tariffs, tiers and VAT rates. Shared reference data, not landlord-owned (database.md §1 exception 2):
-- owner writes them in migrations only (DEC-7), app reads them. No VAT row is seeded (DEC-6): never seed an unconfirmed rate.

-- +goose Up

CREATE TABLE tariffs (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    decision   text NOT NULL CHECK (btrim(decision) <> ''),
    valid_from date NOT NULL,
    valid_to   date, -- empty = open
    CHECK (valid_to IS NULL OR valid_to > valid_from), -- daterange(d, d) is empty and would overlap nothing
    EXCLUDE USING gist (daterange(valid_from, valid_to) WITH &&)
);

-- Rules across a tariff's tiers (1..n without a gap, rising limits, at least two tiers) are checked when rates are loaded.
CREATE TABLE tariff_tiers (
    tariff_id uuid NOT NULL REFERENCES tariffs,
    tier      int NOT NULL CHECK (tier >= 1),
    upper_kwh bigint CHECK (upper_kwh IS NULL OR upper_kwh > 0), -- per full quota; empty for the last tier
    price     bigint NOT NULL CHECK (price > 0), -- VND/kWh before VAT
    PRIMARY KEY (tariff_id, tier)
);
CREATE UNIQUE INDEX tariff_tiers_one_last ON tariff_tiers (tariff_id) WHERE upper_kwh IS NULL;

CREATE TABLE vat_rates (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    rate_bp      int NOT NULL CHECK (rate_bp BETWEEN 0 AND 10000), -- 800 = 8%
    valid_from   date NOT NULL,
    valid_to     date, -- empty = open
    source       text NOT NULL CHECK (btrim(source) <> ''),
    confirmed_on date NOT NULL,
    CHECK (valid_to IS NULL OR valid_to > valid_from),
    EXCLUDE USING gist (daterange(valid_from, valid_to) WITH &&)
);

-- A price a bill used never changes. The one change allowed: setting an empty valid_to, once, to a day after valid_from.
-- +goose StatementBegin
CREATE FUNCTION rates_close_only() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF OLD.valid_to IS NULL AND NEW.valid_to > OLD.valid_from
           AND to_jsonb(NEW) - 'valid_to' = to_jsonb(OLD) - 'valid_to' THEN
            RETURN NEW;
        END IF;
    END IF;
    RAISE EXCEPTION '% can''t change: only an open valid_to may be closed, once', TG_TABLE_NAME;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION tariff_tiers_no_change() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    RAISE EXCEPTION 'tariff_tiers can''t change';
END $$;
-- +goose StatementEnd
CREATE TRIGGER tariffs_close_only BEFORE UPDATE OR DELETE ON tariffs FOR EACH ROW EXECUTE FUNCTION rates_close_only();
CREATE TRIGGER tariffs_no_truncate BEFORE TRUNCATE ON tariffs FOR EACH STATEMENT EXECUTE FUNCTION rates_close_only();
CREATE TRIGGER vat_rates_close_only BEFORE UPDATE OR DELETE ON vat_rates FOR EACH ROW EXECUTE FUNCTION rates_close_only();
CREATE TRIGGER vat_rates_no_truncate BEFORE TRUNCATE ON vat_rates FOR EACH STATEMENT EXECUTE FUNCTION rates_close_only();
CREATE TRIGGER tariff_tiers_no_change BEFORE UPDATE OR DELETE ON tariff_tiers FOR EACH ROW EXECUTE FUNCTION tariff_tiers_no_change();
CREATE TRIGGER tariff_tiers_no_truncate BEFORE TRUNCATE ON tariff_tiers FOR EACH STATEMENT EXECUTE FUNCTION tariff_tiers_no_change();

-- Grants: app reads only. Nothing for PUBLIC.
REVOKE ALL ON tariffs, tariff_tiers, vat_rates FROM PUBLIC;
REVOKE EXECUTE ON FUNCTION rates_close_only(), tariff_tiers_no_change() FROM PUBLIC;
GRANT SELECT ON tariffs, tariff_tiers, vat_rates TO app;

-- Seed: Decision 2892/QĐ-BCT, residential, from 2026-11-01, before VAT (domain.md §5, figures supplied by the owner).
WITH t AS (
    INSERT INTO tariffs (decision, valid_from) VALUES ('Decision 2892/QĐ-BCT, residential, before VAT', '2026-11-01') RETURNING id
)
INSERT INTO tariff_tiers (tariff_id, tier, upper_kwh, price)
SELECT t.id, v.tier, v.upper_kwh, v.price
FROM t, (VALUES (1, 100::bigint, 1901::bigint), (2, 200, 2289), (3, 400, 2894), (4, 700, 3456), (5, NULL, 3844)) AS v (tier, upper_kwh, price);

-- +goose Down
DROP TABLE tariff_tiers, tariffs, vat_rates;
DROP FUNCTION rates_close_only(), tariff_tiers_no_change();
