-- SPEC-01 §3 Data and grants. Roles owner, app and accounts come from db/init/roles.sh.

-- +goose Up

-- Landlord-owned: forced RLS, so even the table owner sees only the landlord set for the transaction.
CREATE TABLE landlords (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    name       text NOT NULL CHECK (btrim(name) <> ''),
    created_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE landlords ENABLE ROW LEVEL SECURITY;
ALTER TABLE landlords FORCE ROW LEVEL SECURITY;
CREATE POLICY landlords_own ON landlords
    USING (id = nullif(current_setting('app.landlord_id', true), '')::uuid)
    WITH CHECK (id = nullif(current_setting('app.landlord_id', true), '')::uuid);
-- The account functions run as accounts and list or create any landlord (DEC-9). No other role gets this policy.
CREATE POLICY landlords_accounts ON landlords TO accounts USING (true) WITH CHECK (true);

-- Login exception: RLS enabled, not forced; the owner command (table owner) bypasses it.
CREATE TABLE users (
    id            uuid PRIMARY KEY DEFAULT uuidv7(),
    phone         text NOT NULL UNIQUE CHECK (phone ~ '^0[35789][0-9]{8}$'),
    password_hash text NOT NULL CHECK (password_hash LIKE '$argon2id$%'),
    language      text NOT NULL DEFAULT 'vi' CHECK (language IN ('vi', 'en')),
    is_admin      boolean NOT NULL DEFAULT false,
    disabled_at   timestamptz,
    auth_epoch    bigint NOT NULL DEFAULT 0,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX users_one_admin ON users (is_admin) WHERE is_admin; -- DEC-10: one Admin
ALTER TABLE users ENABLE ROW LEVEL SECURITY;
CREATE POLICY users_read ON users FOR SELECT TO app USING (true); -- sign-in looks up by phone before any user is known
CREATE POLICY users_own_language ON users FOR UPDATE TO app
    USING (id = nullif(current_setting('app.user_id', true), '')::uuid)
    WITH CHECK (id = nullif(current_setting('app.user_id', true), '')::uuid);
CREATE POLICY users_accounts ON users TO accounts USING (true) WITH CHECK (true);

-- Login exception. v1: exactly one membership per user.
CREATE TABLE memberships (
    user_id     uuid NOT NULL UNIQUE REFERENCES users,
    landlord_id uuid NOT NULL REFERENCES landlords,
    role        text NOT NULL DEFAULT 'owner' CHECK (role = 'owner'),
    PRIMARY KEY (user_id, landlord_id)
);

-- An Admin has no landlord (DEC-10).
-- +goose StatementBegin
CREATE FUNCTION memberships_not_admin() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    IF EXISTS (SELECT FROM users WHERE id = NEW.user_id AND is_admin) THEN
        RAISE EXCEPTION 'an Admin user has no landlord membership';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER memberships_not_admin BEFORE INSERT OR UPDATE ON memberships FOR EACH ROW EXECUTE FUNCTION memberships_not_admin();

-- Login exception. Only the SHA-256 of the token is stored.
CREATE TABLE sessions (
    token_hash  bytea PRIMARY KEY CHECK (length(token_hash) = 32),
    user_id     uuid NOT NULL,
    landlord_id uuid NOT NULL,
    created_at  timestamptz NOT NULL,
    expires_at  timestamptz NOT NULL,
    FOREIGN KEY (user_id, landlord_id) REFERENCES memberships ON DELETE CASCADE
);
CREATE INDEX sessions_user ON sessions (user_id);

-- Login exceptions: keyed HMAC digests, never a raw number or address (DEC-4).
CREATE TABLE login_attempts (
    address_key bytea NOT NULL,
    at          timestamptz NOT NULL
);
CREATE INDEX login_attempts_address ON login_attempts (address_key, at);

CREATE TABLE login_waits (
    phone_key    bytea PRIMARY KEY,
    failures     integer NOT NULL DEFAULT 0 CHECK (failures >= 0),
    locked_until timestamptz
);

-- Login exception. Admin users only; no landlord. Times come from the database's clock (PLAN-01 §1).
CREATE TABLE admin_sessions (
    token_hash   bytea PRIMARY KEY CHECK (length(token_hash) = 32),
    user_id      uuid NOT NULL REFERENCES users ON DELETE CASCADE,
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL DEFAULT now() + interval '12 hours'
);
CREATE INDEX admin_sessions_user ON admin_sessions (user_id);

-- +goose StatementBegin
CREATE FUNCTION admin_sessions_admin_only() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    IF NOT EXISTS (SELECT FROM users WHERE id = NEW.user_id AND is_admin) THEN
        RAISE EXCEPTION 'admin_sessions are for the Admin user only';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER admin_sessions_admin_only BEFORE INSERT OR UPDATE OF user_id ON admin_sessions FOR EACH ROW EXECUTE FUNCTION admin_sessions_admin_only();

-- Not landlord-owned. Insert only: ids and fixed codes, never a name, phone, address, password, hash or token (FR-12).
-- No foreign keys: an entry outlives what it names.
CREATE TABLE account_audit (
    id                 uuid PRIMARY KEY DEFAULT uuidv7(),
    at                 timestamptz NOT NULL DEFAULT now(),
    actor_user_id      uuid,
    channel            text NOT NULL CHECK (channel IN ('web', 'cli')),
    action             text NOT NULL CHECK (action IN ('list', 'create_landlord', 'reset_password', 'disable', 'enable', 'create_admin')),
    target_landlord_id uuid,
    outcome            text NOT NULL CHECK (outcome IN ('ok', 'refused', 'failed')),
    reason             text NOT NULL CHECK (reason ~ '^[a-z_]{1,40}$'),
    request_id         uuid,
    CHECK (outcome <> 'ok' OR action = 'list' OR request_id IS NOT NULL) -- DEC-13: every successful change has a request_id
);
CREATE UNIQUE INDEX account_audit_one_ok_per_request ON account_audit (request_id) WHERE outcome = 'ok'; -- DEC-13
CREATE INDEX account_audit_target ON account_audit (target_landlord_id, at);

-- +goose StatementBegin
CREATE FUNCTION account_audit_insert_only() RETURNS trigger LANGUAGE plpgsql SET search_path = public, pg_temp AS $$
BEGIN
    RAISE EXCEPTION 'account_audit is insert-only';
END $$;
-- +goose StatementEnd
CREATE TRIGGER account_audit_no_change BEFORE UPDATE OR DELETE ON account_audit FOR EACH ROW EXECUTE FUNCTION account_audit_insert_only();
CREATE TRIGGER account_audit_no_truncate BEFORE TRUNCATE ON account_audit FOR EACH STATEMENT EXECUTE FUNCTION account_audit_insert_only();

-- Grants: exactly SPEC-01 §3. Nothing for PUBLIC.
REVOKE ALL ON landlords, users, memberships, sessions, login_attempts, login_waits, admin_sessions, account_audit FROM PUBLIC;
REVOKE EXECUTE ON FUNCTION memberships_not_admin(), admin_sessions_admin_only(), account_audit_insert_only() FROM PUBLIC;

GRANT SELECT ON landlords TO app;
GRANT SELECT, UPDATE (language) ON users TO app;
GRANT SELECT ON memberships TO app;
GRANT SELECT, INSERT, DELETE ON sessions TO app;
GRANT SELECT, INSERT, DELETE ON login_attempts TO app;
GRANT SELECT, INSERT, UPDATE, DELETE ON login_waits TO app;
GRANT SELECT, INSERT, DELETE, UPDATE (last_seen_at) ON admin_sessions TO app;

GRANT SELECT, INSERT ON landlords, users, memberships TO accounts;
GRANT UPDATE (password_hash, disabled_at, auth_epoch) ON users TO accounts;
GRANT SELECT, DELETE ON sessions TO accounts;
GRANT SELECT, DELETE, UPDATE (last_seen_at) ON admin_sessions TO accounts;
GRANT DELETE, SELECT (phone_key) ON login_waits TO accounts; -- the DELETE's condition needs SELECT on phone_key
GRANT INSERT ON account_audit TO accounts;

-- +goose Down
DROP TABLE account_audit, admin_sessions, login_waits, login_attempts, sessions, memberships, users, landlords;
DROP FUNCTION account_audit_insert_only(), admin_sessions_admin_only(), memberships_not_admin();
