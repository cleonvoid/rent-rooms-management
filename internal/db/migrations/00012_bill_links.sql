-- SPEC-09 §3 Data (revision 2): banks for VietQR, a building's bank details, bills' public links and the token lookup.

-- +goose Up

-- Reference data like vat_rates: owner writes it in migrations only, app reads it. Keyed by code because a BIN isn't unique in
-- the list (BAOKIM and VICASSO share 971022). The rows are the transferSupported = 1 entries of https://api.vietqr.io/v2/banks,
-- fetched 2026-12-25 (DEC-3, C3): a third-party list, approved by the owner; the 28 others say VietQR transfers aren't supported.
CREATE TABLE banks (
    code       text PRIMARY KEY CHECK (code <> ''),
    bin        text NOT NULL CHECK (bin ~ '^[0-9]{6}$'),
    short_name text NOT NULL CHECK (short_name <> ''),
    name       text NOT NULL CHECK (name <> '')
);
INSERT INTO banks (code, bin, short_name, name) VALUES
    ('ABB', '970425', 'ABBANK', 'Ngân hàng TMCP An Bình'),
    ('ACB', '970416', 'ACB', 'Ngân hàng TMCP Á Châu'),
    ('BAB', '970409', 'BacABank', 'Ngân hàng TMCP Bắc Á'),
    ('BAOKIM', '971022', 'BaoKim', 'Công ty Cổ phần Thương mại Điện tử Bảo Kim'),
    ('BIDV', '970418', 'BIDV', 'Ngân hàng TMCP Đầu tư và Phát triển Việt Nam'),
    ('BVB', '970438', 'BaoVietBank', 'Ngân hàng TMCP Bảo Việt'),
    ('CAKE', '546034', 'CAKE', 'TMCP Việt Nam Thịnh Vượng - Ngân hàng số CAKE by VPBank'),
    ('CBB', '970444', 'CBBank', 'Ngân hàng Thương mại trách nhiệm hữu hạn một thành viên Ngoại thương Công nghệ số (Vietcombank Neo Limited)'),
    ('CIMB', '422589', 'CIMB', 'Ngân hàng TNHH MTV CIMB Việt Nam'),
    ('COOPBANK', '970446', 'COOPBANK', 'Ngân hàng Hợp tác xã Việt Nam'),
    ('EIB', '970431', 'Eximbank', 'Ngân hàng TMCP Xuất Nhập khẩu Việt Nam'),
    ('HDB', '970437', 'HDBank', 'Ngân hàng TMCP Phát triển Thành phố Hồ Chí Minh'),
    ('ICB', '970415', 'VietinBank', 'Ngân hàng TMCP Công thương Việt Nam'),
    ('IVB', '970434', 'IndovinaBank', 'Ngân hàng TNHH Indovina'),
    ('KBHCM', '970463', 'KookminHCM', 'Ngân hàng Kookmin - Chi nhánh Thành phố Hồ Chí Minh'),
    ('KBHN', '970462', 'KookminHN', 'Ngân hàng Kookmin - Chi nhánh Hà Nội'),
    ('KBank', '668888', 'KBank', 'Ngân hàng Đại chúng TNHH Kasikornbank'),
    ('KLB', '970452', 'KienLongBank', 'Ngân hàng TMCP Kiên Long'),
    ('LPB', '970449', 'LPBank', 'Ngân hàng TMCP Lộc Phát Việt Nam'),
    ('MB', '970422', 'MBBank', 'Ngân hàng TMCP Quân đội'),
    ('MBV', '970414', 'MBV', 'Ngân hàng TNHH MTV Việt Nam Hiện Đại'),
    ('MSB', '970426', 'MSB', 'Ngân hàng TMCP Hàng Hải'),
    ('MVAS', '971032', 'MVAS', 'Trung tâm Dịch vụ số Mobifone – Chi nhánh Tổng Công ty viễn thông Mobifone'),
    ('NAB', '970428', 'NamABank', 'Ngân hàng TMCP Nam Á'),
    ('NCB', '970419', 'NCB', 'Ngân hàng TMCP Quốc Dân'),
    ('OCB', '970448', 'OCB', 'Ngân hàng TMCP Phương Đông'),
    ('PGB', '970430', 'PGBank', 'Ngân hàng TMCP Thịnh vượng và Phát triển'),
    ('PVCB', '970412', 'PVcomBank', 'Ngân hàng TMCP Đại Chúng Việt Nam'),
    ('PVDB', '971133', 'PVcomBank Pay', 'Ngân hàng số PVcomBank'),
    ('SCB', '970429', 'SCB', 'Ngân hàng TMCP Sài Gòn'),
    ('SEAB', '970440', 'SeABank', 'Ngân hàng TMCP Đông Nam Á'),
    ('SGICB', '970400', 'SaigonBank', 'Ngân hàng TMCP Sài Gòn Công Thương'),
    ('SHB', '970443', 'SHB', 'Ngân hàng TMCP Sài Gòn - Hà Nội'),
    ('SHBVN', '970424', 'ShinhanBank', 'Ngân hàng TNHH MTV Shinhan Việt Nam'),
    ('STB', '970403', 'Sacombank', 'Ngân hàng TMCP Sài Gòn Tài Lộc'),
    ('TCB', '970407', 'Techcombank', 'Ngân hàng TMCP Kỹ thương Việt Nam'),
    ('TIMO', '963388', 'Timo', 'Ngân hàng số Timo by Ban Viet Bank (Timo by Ban Viet Bank)'),
    ('TPB', '970423', 'TPBank', 'Ngân hàng TMCP Tiên Phong'),
    ('Ubank', '546035', 'Ubank', 'TMCP Việt Nam Thịnh Vượng - Ngân hàng số Ubank by VPBank'),
    ('VAB', '970427', 'VietABank', 'Ngân hàng TMCP Việt Á'),
    ('VBA', '970405', 'Agribank', 'Ngân hàng Nông nghiệp và Phát triển Nông thôn Việt Nam'),
    ('VCB', '970436', 'Vietcombank', 'Ngân hàng TMCP Ngoại Thương Việt Nam'),
    ('VCCB', '970454', 'VietCapitalBank', 'Ngân hàng TMCP Bản Việt'),
    ('VIB', '970441', 'VIB', 'Ngân hàng TMCP Quốc tế Việt Nam'),
    ('VICASSO', '971022', 'ViCasso', 'Ví Casso by Bảo Kim'),
    ('VIETBANK', '970433', 'VietBank', 'Ngân hàng TMCP Việt Nam Thương Tín'),
    ('VPB', '970432', 'VPBank', 'Ngân hàng TMCP Việt Nam Thịnh Vượng'),
    ('WVN', '970457', 'Woori', 'Ngân hàng TNHH MTV Woori Việt Nam'),
    ('ZALOPAY', '971101', 'ZaloPay', 'Ví điện tử ZaloPay'),
    ('momo', '971025', 'MoMo', 'CTCP Dịch Vụ Di Động Trực Tuyến');

-- FR-1: all three or none. The holder is stored trimmed, as she typed it otherwise.
ALTER TABLE buildings
    ADD COLUMN bank_code    text REFERENCES banks,
    ADD COLUMN bank_account text CHECK (bank_account ~ '^[0-9]{1,19}$'),
    ADD COLUMN bank_holder  text CHECK (bank_holder = btrim(bank_holder) AND bank_holder <> '' AND char_length(bank_holder) <= 50),
    ADD CONSTRAINT buildings_bank_all_or_none
        CHECK ((bank_code IS NULL) = (bank_account IS NULL) AND (bank_code IS NULL) = (bank_holder IS NULL));

-- FR-3, FR-5 to FR-7. One live link per bill; a request id makes one link however often it is retried.
CREATE TABLE bill_links (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    landlord_id uuid NOT NULL,
    bill_id     uuid NOT NULL,
    token       text NOT NULL UNIQUE CHECK (token ~ '^[A-Za-z0-9_-]{43}$'),
    created_at  timestamptz NOT NULL DEFAULT now(),
    revoked_at  timestamptz,
    request_id  uuid NOT NULL,
    FOREIGN KEY (landlord_id, bill_id) REFERENCES bills (landlord_id, id),
    UNIQUE (landlord_id, id),
    UNIQUE (landlord_id, request_id)
);
CREATE UNIQUE INDEX bill_links_one_live ON bill_links (bill_id) WHERE revoked_at IS NULL;

-- A link is made only for a live bill of a contract neither cancelled nor settled on paper; afterwards only revoked_at
-- changes, once, on any contract. Never deleted. Callers lock the contract first (PLAN-06 §4), as a void does.
-- +goose StatementBegin
CREATE FUNCTION bill_links_rules() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
    b bills;
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'bill_links can''t be deleted';
    END IF;
    IF TG_OP = 'UPDATE' THEN
        IF OLD.revoked_at IS NOT NULL OR NEW.revoked_at IS NULL
                OR (to_jsonb(NEW) - 'revoked_at') IS DISTINCT FROM (to_jsonb(OLD) - 'revoked_at') THEN
            RAISE EXCEPTION 'a link only gets revoked, once';
        END IF;
        RETURN NEW;
    END IF;
    IF NEW.revoked_at IS NOT NULL THEN
        RAISE EXCEPTION 'a new link is live';
    END IF;
    SELECT * INTO b FROM bills WHERE id = NEW.bill_id;
    IF b.id IS NULL THEN
        RETURN NEW; -- the foreign key refuses it
    END IF;
    IF b.voided_at IS NOT NULL THEN
        RAISE EXCEPTION 'the bill is voided';
    END IF;
    IF contract_settled(b.contract_id) OR EXISTS (SELECT 1 FROM contracts WHERE id = b.contract_id AND cancelled_at IS NOT NULL) THEN
        RAISE EXCEPTION 'the contract is settled or cancelled';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER bill_links_rules BEFORE INSERT OR UPDATE OR DELETE ON bill_links FOR EACH ROW EXECUTE FUNCTION bill_links_rules();
CREATE TRIGGER bill_links_log AFTER INSERT OR UPDATE ON bill_links FOR EACH ROW EXECUTE FUNCTION log_change();

-- FR-19, C2: the log keeps no token, account number or holder name; it records which of them changed.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION log_change() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
    b jsonb := CASE WHEN TG_OP <> 'INSERT' THEN to_jsonb(OLD) END;
    a jsonb := CASE WHEN TG_OP <> 'DELETE' THEN to_jsonb(NEW) END;
    r jsonb := coalesce(a, b);
    k text;
    changed jsonb := '[]';
BEGIN
    FOREACH k IN ARRAY ARRAY['token', 'bank_account', 'bank_holder'] LOOP
        IF r ? k THEN
            IF coalesce(b->k, 'null') IS DISTINCT FROM coalesce(a->k, 'null') THEN
                changed := changed || to_jsonb(k);
            END IF;
            b := b - k;
            a := a - k;
        END IF;
    END LOOP;
    IF changed <> '[]' THEN
        IF a IS NOT NULL THEN
            a := a || jsonb_build_object('private_changed', changed);
        ELSE
            b := b || jsonb_build_object('private_changed', changed);
        END IF;
    END IF;
    INSERT INTO activity_log (landlord_id, user_id, action, entity, entity_id, before, after)
    VALUES ((r->>'landlord_id')::uuid, nullif(current_setting('app.user_id', true), '')::uuid, lower(TG_OP), TG_TABLE_NAME,
            (r->>'id')::uuid, b, a);
    RETURN NULL;
END $$;
-- +goose StatementEnd

ALTER TABLE bill_links ENABLE ROW LEVEL SECURITY;
ALTER TABLE bill_links FORCE ROW LEVEL SECURITY;
CREATE POLICY bill_links_own ON bill_links
    USING (landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid)
    WITH CHECK (landlord_id = nullif(current_setting('app.landlord_id', true), '')::uuid);
-- database.md §1 exception 3 (PLAN-09 §0, approved): the lookup below runs as owner and needs every landlord's links. owner can
-- therefore read any token directly; it already runs the migrations, and a token opens only the public page.
CREATE POLICY bill_links_lookup ON bill_links FOR SELECT TO owner USING (true);

-- The one way for app to read across landlords: a live token → its landlord and bill, nothing else (DEC-1). The caller then
-- reads the bill as that landlord under the normal policies, and checks it is live.
-- +goose StatementBegin
CREATE FUNCTION bill_link_target(p_token text) RETURNS TABLE (landlord_id uuid, bill_id uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
    SELECT l.landlord_id, l.bill_id FROM bill_links l WHERE l.token = p_token AND l.revoked_at IS NULL;
$$;
-- +goose StatementEnd

-- Grants: exactly SPEC-09 §3. Nothing for PUBLIC.
REVOKE ALL ON banks, bill_links FROM PUBLIC;
REVOKE EXECUTE ON FUNCTION bill_links_rules(), bill_link_target(text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION bill_link_target(text) TO app;
GRANT SELECT ON banks TO app;
GRANT SELECT, INSERT ON bill_links TO app;
GRANT UPDATE (revoked_at) ON bill_links TO app;
GRANT UPDATE (bank_code, bank_account, bank_holder) ON buildings TO app;

-- +goose Down
-- Refused while any link or bank details exist: migration 11 can't hold them. FORCE is lifted to see every landlord's rows
-- and put back on buildings; an exception rolls the whole Down back, FORCE included.
-- +goose StatementBegin
DO $$
BEGIN
    ALTER TABLE bill_links NO FORCE ROW LEVEL SECURITY;
    ALTER TABLE buildings NO FORCE ROW LEVEL SECURITY;
    IF EXISTS (SELECT 1 FROM bill_links) OR EXISTS (SELECT 1 FROM buildings WHERE bank_code IS NOT NULL) THEN
        RAISE EXCEPTION 'migration 11 can''t hold bill links or bank details';
    END IF;
    ALTER TABLE buildings FORCE ROW LEVEL SECURITY;
END $$;
-- +goose StatementEnd

-- Migration 4's log_change(), unchanged.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION log_change() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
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

DROP FUNCTION bill_link_target(text);
DROP TABLE bill_links;
DROP FUNCTION bill_links_rules();
ALTER TABLE buildings DROP CONSTRAINT buildings_bank_all_or_none, DROP COLUMN bank_code, DROP COLUMN bank_account, DROP COLUMN bank_holder;
DROP TABLE banks;
