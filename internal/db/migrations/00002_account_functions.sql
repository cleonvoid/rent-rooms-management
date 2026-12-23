-- Account functions (SPEC-01 DEC-9, FR-4, FR-10, FR-12, FR-13; names and results in docs/plan/cards/C-01-010.md).
-- They are created as accounts, so accounts owns them and they run with its grants only. owner may SET ROLE accounts (roles.sh)
-- but does not inherit its rights. accounts gets CREATE on public just for this and loses it at the end.
-- Results: a change returns 'ok', 'already_done' or a refusal reason and never raises for a refusal; a refused read returns no
-- rows. Reasons: no_session, not_found, wrong_status, repeat (returned as 'already_done'), phone_exists, admin_exists,
-- bad_phone, bad_name, bad_hash. The web adds failed/bad_password through admin_record_refusal.

-- +goose Up
GRANT CREATE ON SCHEMA public TO accounts;
SET LOCAL ROLE accounts;

-- Helpers. Owned by accounts with EXECUTE for nobody else; they run as accounts when the functions below call them.

-- account_log writes one entry. Only ids and fixed codes reach it (FR-12).
-- +goose StatementBegin
CREATE FUNCTION account_log(p_channel text, p_actor uuid, p_action text, p_target uuid, p_outcome text, p_reason text, p_request uuid)
RETURNS void LANGUAGE sql SET search_path = public, pg_temp AS $$
    INSERT INTO account_audit (channel, actor_user_id, action, target_landlord_id, outcome, reason, request_id)
    VALUES (p_channel, p_actor, p_action, p_target, p_outcome, p_reason, p_request);
$$;
-- +goose StatementEnd

-- account_session returns the Admin user of a live, not idle-expired session of an enabled Admin, judged by the database's
-- clock, or NULL. With p_touch it records the activity (FR-11, DEC-11).
-- +goose StatementBegin
CREATE FUNCTION account_session(p_token bytea, p_touch boolean) RETURNS uuid LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
    v_user uuid;
BEGIN
    SELECT s.user_id INTO v_user FROM admin_sessions s JOIN users u ON u.id = s.user_id
    WHERE s.token_hash = p_token AND u.is_admin AND u.disabled_at IS NULL
      AND s.expires_at > now() AND s.last_seen_at > now() - interval '30 minutes';
    IF v_user IS NOT NULL AND p_touch THEN
        UPDATE admin_sessions SET last_seen_at = now() WHERE token_hash = p_token;
    END IF;
    RETURN v_user;
END $$;
-- +goose StatementEnd

-- account_refusal turns a constraint the change hit into a reason, or NULL for anything else (which is then raised).
-- +goose StatementBegin
CREATE FUNCTION account_refusal(p_constraint text) RETURNS text LANGUAGE sql IMMUTABLE SET search_path = public, pg_temp AS $$
    SELECT CASE p_constraint
        WHEN 'account_audit_one_ok_per_request' THEN 'repeat'
        WHEN 'users_phone_key' THEN 'phone_exists'
        WHEN 'users_one_admin' THEN 'admin_exists'
        WHEN 'users_phone_check' THEN 'bad_phone'
        WHEN 'users_password_hash_check' THEN 'bad_hash'
        WHEN 'landlords_name_check' THEN 'bad_name'
    END;
$$;
-- +goose StatementEnd

-- account_create makes a landlord with its user and membership, or the Admin user when p_name is NULL (users have no name).
-- The success entry is written first, so a repeated request_id waits for the first one and then changes nothing (DEC-13).
-- +goose StatementBegin
CREATE FUNCTION account_create(p_channel text, p_actor uuid, p_request uuid, p_name text, p_phone text, p_hash text)
RETURNS text LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
    v_action   text := CASE WHEN p_name IS NULL THEN 'create_admin' ELSE 'create_landlord' END;
    v_landlord uuid := CASE WHEN p_name IS NOT NULL THEN uuidv7() END;
    v_user     uuid;
    v_reason   text;
    v_c        text;
BEGIN
    BEGIN
        PERFORM account_log(p_channel, p_actor, v_action, v_landlord, 'ok', 'ok', p_request);
        INSERT INTO users (phone, password_hash, is_admin) VALUES (p_phone, p_hash, p_name IS NULL) RETURNING id INTO v_user;
        IF p_name IS NOT NULL THEN
            INSERT INTO landlords (id, name) VALUES (v_landlord, p_name);
            INSERT INTO memberships (user_id, landlord_id) VALUES (v_user, v_landlord);
        END IF;
        RETURN 'ok';
    EXCEPTION WHEN unique_violation OR check_violation THEN
        GET STACKED DIAGNOSTICS v_c = CONSTRAINT_NAME;
        v_reason := account_refusal(v_c);
        IF v_reason IS NULL THEN RAISE; END IF;
    END;
    PERFORM account_log(p_channel, p_actor, v_action, NULL, 'refused', v_reason, p_request);
    RETURN CASE v_reason WHEN 'repeat' THEN 'already_done' ELSE v_reason END;
END $$;
-- +goose StatementEnd

-- account_change resets a password, disables or enables. The target is a landlord's user (p_landlord, never the Admin) or, for
-- the command, any user by phone. Each adds 1 to auth_epoch and ends the user's sessions in the same transaction (FR-4).
-- The user row is locked first, so a racing change or sign-in waits; then the success entry catches a repeated request_id.
-- +goose StatementBegin
CREATE FUNCTION account_change(p_channel text, p_actor uuid, p_request uuid, p_action text, p_landlord uuid, p_phone text,
    p_hash text, p_key bytea)
RETURNS text LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
    v_user     uuid;
    v_landlord uuid;
    v_disabled boolean;
    v_reason   text;
    v_c        text;
BEGIN
    -- shortcut: takes the landlord's first user; v1 makes exactly one per landlord. Revisit when a landlord can have several.
    SELECT u.id, m.landlord_id, u.disabled_at IS NOT NULL INTO v_user, v_landlord, v_disabled
    FROM users u LEFT JOIN memberships m ON m.user_id = u.id
    WHERE CASE WHEN p_landlord IS NOT NULL THEN m.landlord_id = p_landlord AND NOT u.is_admin ELSE u.phone = p_phone END
    LIMIT 1 FOR UPDATE OF u;
    BEGIN
        IF v_user IS NULL THEN
            RAISE SQLSTATE 'RR001' USING MESSAGE = 'not_found';
        END IF;
        PERFORM account_log(p_channel, p_actor, p_action, v_landlord, 'ok', 'ok', p_request);
        IF p_action = 'reset_password' THEN
            UPDATE users SET password_hash = p_hash, auth_epoch = auth_epoch + 1 WHERE id = v_user; -- disabled_at stays (FR-4)
            DELETE FROM admin_sessions WHERE user_id = v_user; -- only the command's reset can reach the Admin (FR-13)
            DELETE FROM login_waits WHERE phone_key = p_key; -- DEC-4
        ELSIF v_disabled = (p_action = 'disable') THEN
            RAISE SQLSTATE 'RR001' USING MESSAGE = 'wrong_status';
        ELSE
            UPDATE users SET disabled_at = CASE WHEN p_action = 'disable' THEN now() END, auth_epoch = auth_epoch + 1
            WHERE id = v_user;
        END IF;
        DELETE FROM sessions WHERE user_id = v_user;
        RETURN 'ok';
    EXCEPTION
        WHEN SQLSTATE 'RR001' THEN
            v_reason := SQLERRM;
        WHEN unique_violation OR check_violation THEN
            GET STACKED DIAGNOSTICS v_c = CONSTRAINT_NAME;
            v_reason := account_refusal(v_c);
            IF v_reason IS NULL THEN RAISE; END IF;
    END;
    PERFORM account_log(p_channel, p_actor, p_action, v_landlord, 'refused', v_reason, p_request);
    RETURN CASE v_reason WHEN 'repeat' THEN 'already_done' ELSE v_reason END;
END $$;
-- +goose StatementEnd

-- Web functions, for app. The first argument is the SHA-256 of the Admin session token.

-- +goose StatementBegin
CREATE FUNCTION admin_list_landlords(p_token bytea)
RETURNS TABLE (id uuid, name text, masked_phone text, code text, disabled boolean)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
    v_actor uuid := account_session(p_token, true);
BEGIN
    IF v_actor IS NULL THEN
        PERFORM account_log('web', NULL, 'list', NULL, 'refused', 'no_session', NULL);
        RETURN;
    END IF;
    PERFORM account_log('web', v_actor, 'list', NULL, 'ok', 'ok', NULL);
    RETURN QUERY
        SELECT l.id, l.name, '•••• ••• ' || right(u.phone, 3), upper(right(l.id::text, 6)), u.disabled_at IS NOT NULL
        FROM landlords l JOIN memberships m ON m.landlord_id = l.id JOIN users u ON u.id = m.user_id
        ORDER BY l.name, l.id;
END $$;
-- +goose StatementEnd

-- One landlord for a confirmation page and its re-render: no entry on success. It knows no action code, so the web records a
-- refusal itself through admin_record_refusal.
-- +goose StatementBegin
CREATE FUNCTION admin_get_landlord(p_token bytea, p_landlord uuid)
RETURNS TABLE (id uuid, name text, masked_phone text, code text, disabled boolean)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
    IF account_session(p_token, true) IS NULL THEN
        RETURN;
    END IF;
    RETURN QUERY
        SELECT l.id, l.name, '•••• ••• ' || right(u.phone, 3), upper(right(l.id::text, 6)), u.disabled_at IS NOT NULL
        FROM landlords l JOIN memberships m ON m.landlord_id = l.id JOIN users u ON u.id = m.user_id
        WHERE l.id = p_landlord AND NOT u.is_admin
        LIMIT 1;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION admin_create_landlord(p_token bytea, p_request uuid, p_name text, p_phone text, p_hash text)
RETURNS text LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
DECLARE
    v_actor uuid := account_session(p_token, true);
BEGIN
    IF v_actor IS NULL THEN
        PERFORM account_log('web', NULL, 'create_landlord', NULL, 'refused', 'no_session', p_request);
        RETURN 'no_session';
    END IF;
    RETURN account_create('web', v_actor, p_request, coalesce(p_name, ''), p_phone, p_hash); -- NULL would mean the Admin
END $$;
-- +goose StatementEnd

-- account_web_change is the session check shared by the three web changes below.
-- +goose StatementBegin
CREATE FUNCTION account_web_change(p_token bytea, p_request uuid, p_action text, p_landlord uuid, p_hash text, p_key bytea)
RETURNS text LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
DECLARE
    v_actor uuid := account_session(p_token, true);
BEGIN
    IF v_actor IS NULL THEN
        PERFORM account_log('web', NULL, p_action, (SELECT l.id FROM landlords l WHERE l.id = p_landlord), 'refused', 'no_session', p_request);
        RETURN 'no_session';
    END IF;
    IF p_landlord IS NULL THEN -- NULL would select by phone, which only the command may do
        PERFORM account_log('web', v_actor, p_action, NULL, 'refused', 'not_found', p_request);
        RETURN 'not_found';
    END IF;
    RETURN account_change('web', v_actor, p_request, p_action, p_landlord, NULL, p_hash, p_key);
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION admin_reset_password(p_token bytea, p_request uuid, p_landlord uuid, p_hash text, p_key bytea)
RETURNS text LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
    SELECT account_web_change(p_token, p_request, 'reset_password', p_landlord, p_hash, p_key);
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION admin_disable(p_token bytea, p_request uuid, p_landlord uuid)
RETURNS text LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
    SELECT account_web_change(p_token, p_request, 'disable', p_landlord, NULL, NULL);
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION admin_enable(p_token bytea, p_request uuid, p_landlord uuid)
RETURNS text LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
    SELECT account_web_change(p_token, p_request, 'enable', p_landlord, NULL, NULL);
$$;
-- +goose StatementEnd

-- Refused and failed web attempts, called in their own transaction so a rollback can't erase them (FR-12). Names the Admin only
-- for a live Admin session; doesn't count as activity.
-- +goose StatementBegin
CREATE FUNCTION admin_record_refusal(p_token bytea, p_action text, p_landlord uuid, p_outcome text, p_reason text)
RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
    IF p_outcome IS DISTINCT FROM 'refused' AND p_outcome IS DISTINCT FROM 'failed' THEN
        RAISE EXCEPTION 'admin_record_refusal writes only refused or failed entries';
    END IF;
    PERFORM account_log('web', account_session(p_token, false), p_action, (SELECT l.id FROM landlords l WHERE l.id = p_landlord),
        p_outcome, p_reason, NULL);
END $$;
-- +goose StatementEnd

-- Inner functions, for owner (the command). Channel cli, no actor, no session check. The command makes each request_id.

-- +goose StatementBegin
CREATE FUNCTION account_create_admin(p_request uuid, p_phone text, p_hash text)
RETURNS text LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
    SELECT account_create('cli', NULL, p_request, NULL, p_phone, p_hash);
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION account_create_landlord(p_request uuid, p_name text, p_phone text, p_hash text)
RETURNS text LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
    SELECT account_create('cli', NULL, p_request, coalesce(p_name, ''), p_phone, p_hash);
$$;
-- +goose StatementEnd

-- Any user by phone, the Admin included (FR-13).
-- +goose StatementBegin
CREATE FUNCTION account_reset_password(p_request uuid, p_phone text, p_hash text, p_key bytea)
RETURNS text LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
    SELECT account_change('cli', NULL, p_request, 'reset_password', NULL, coalesce(p_phone, ''), p_hash, p_key);
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION account_record_cli_refusal(p_action text, p_landlord uuid, p_outcome text, p_reason text)
RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path = public, pg_temp AS $$
BEGIN
    IF p_outcome IS DISTINCT FROM 'refused' AND p_outcome IS DISTINCT FROM 'failed' THEN
        RAISE EXCEPTION 'account_record_cli_refusal writes only refused or failed entries';
    END IF;
    PERFORM account_log('cli', NULL, p_action, (SELECT l.id FROM landlords l WHERE l.id = p_landlord), p_outcome, p_reason, NULL);
END $$;
-- +goose StatementEnd

REVOKE EXECUTE ON FUNCTION
    account_log(text, uuid, text, uuid, text, text, uuid), account_session(bytea, boolean), account_refusal(text),
    account_create(text, uuid, uuid, text, text, text), account_change(text, uuid, uuid, text, uuid, text, text, bytea),
    account_web_change(bytea, uuid, text, uuid, text, bytea),
    admin_list_landlords(bytea), admin_get_landlord(bytea, uuid), admin_create_landlord(bytea, uuid, text, text, text),
    admin_reset_password(bytea, uuid, uuid, text, bytea), admin_disable(bytea, uuid, uuid), admin_enable(bytea, uuid, uuid),
    admin_record_refusal(bytea, text, uuid, text, text),
    account_create_admin(uuid, text, text), account_create_landlord(uuid, text, text, text),
    account_reset_password(uuid, text, text, bytea), account_record_cli_refusal(text, uuid, text, text)
FROM PUBLIC;
GRANT EXECUTE ON FUNCTION
    admin_list_landlords(bytea), admin_get_landlord(bytea, uuid), admin_create_landlord(bytea, uuid, text, text, text),
    admin_reset_password(bytea, uuid, uuid, text, bytea), admin_disable(bytea, uuid, uuid), admin_enable(bytea, uuid, uuid),
    admin_record_refusal(bytea, text, uuid, text, text)
TO app;
GRANT EXECUTE ON FUNCTION
    account_create_admin(uuid, text, text), account_create_landlord(uuid, text, text, text),
    account_reset_password(uuid, text, text, bytea), account_record_cli_refusal(text, uuid, text, text)
TO owner;

RESET ROLE;
REVOKE CREATE ON SCHEMA public FROM accounts;

-- +goose Down
SET LOCAL ROLE accounts; -- owner can't drop what accounts owns without becoming it
DROP FUNCTION
    account_create_admin(uuid, text, text), account_create_landlord(uuid, text, text, text),
    account_reset_password(uuid, text, text, bytea), account_record_cli_refusal(text, uuid, text, text),
    admin_list_landlords(bytea), admin_get_landlord(bytea, uuid), admin_create_landlord(bytea, uuid, text, text, text),
    admin_reset_password(bytea, uuid, uuid, text, bytea), admin_disable(bytea, uuid, uuid), admin_enable(bytea, uuid, uuid),
    admin_record_refusal(bytea, text, uuid, text, text),
    account_web_change(bytea, uuid, text, uuid, text, bytea), account_change(text, uuid, uuid, text, uuid, text, text, bytea),
    account_create(text, uuid, uuid, text, text, text), account_refusal(text), account_session(bytea, boolean),
    account_log(text, uuid, text, uuid, text, text, uuid);
RESET ROLE;
