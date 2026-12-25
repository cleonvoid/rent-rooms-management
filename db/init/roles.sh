#!/bin/sh
# Roles and databases (owner, app, accounts; main, test and solo test databases). The image runs this on an empty volume; safe to run again on an existing one:
#   docker compose exec db sh /docker-entrypoint-initdb.d/roles.sh
# Passwords come from OWNER_PASSWORD and APP_PASSWORD (compose.yaml gives development-only defaults).
# Every run sets them again, so changing the environment and re-running changes the passwords.
set -eu
: "${OWNER_PASSWORD:?}" "${APP_PASSWORD:?}"
export OWNER_PASSWORD APP_PASSWORD
psql -v ON_ERROR_STOP=1 -U "${POSTGRES_USER:-postgres}" -d postgres <<'SQL'
-- From the environment: arguments show in the process list.
\getenv owner_pw OWNER_PASSWORD
\getenv app_pw APP_PASSWORD
-- owner: owns the tables, runs migrations and the owner command.
SELECT 'CREATE ROLE owner LOGIN' WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'owner') \gexec
-- app: runs the web server. Owns nothing, never bypasses row-level security.
SELECT 'CREATE ROLE app LOGIN' WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'app') \gexec
-- accounts: never logs in; owns the account functions (SPEC-01 DEC-9). owner may SET ROLE to it to hand functions over, but
-- does not inherit its rights or its row policies.
SELECT 'CREATE ROLE accounts NOLOGIN' WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'accounts') \gexec

ALTER ROLE owner LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS PASSWORD :'owner_pw';
ALTER ROLE app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS PASSWORD :'app_pw';
ALTER ROLE accounts NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS PASSWORD NULL;
GRANT accounts TO owner WITH INHERIT FALSE, SET TRUE;

SELECT 'CREATE DATABASE rentrooms OWNER owner' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'rentrooms') \gexec
SELECT 'CREATE DATABASE rentrooms_test OWNER owner' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'rentrooms_test') \gexec
-- Tests that need the one Admin to themselves run here, one at a time (PLAN-01 §1).
SELECT 'CREATE DATABASE rentrooms_test_solo OWNER owner' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'rentrooms_test_solo') \gexec

REVOKE ALL ON DATABASE rentrooms, rentrooms_test, rentrooms_test_solo FROM PUBLIC;
GRANT CONNECT ON DATABASE rentrooms, rentrooms_test, rentrooms_test_solo TO owner, app;
SQL
