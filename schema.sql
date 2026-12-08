CREATE TABLE IF NOT EXISTS users (
 username text PRIMARY KEY, password bytea NOT NULL, workspace text NOT NULL,
 role text NOT NULL CHECK (role IN ('coordinator','technician','reviewer'))
);
CREATE TABLE IF NOT EXISTS sessions (
 id text PRIMARY KEY, username text NOT NULL REFERENCES users(username) ON DELETE CASCADE,
 expires timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS cases (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, workspace text NOT NULL, data jsonb NOT NULL
);
CREATE INDEX IF NOT EXISTS cases_workspace ON cases(workspace,id);
CREATE TABLE IF NOT EXISTS evidence (
 id text PRIMARY KEY, case_id bigint NOT NULL REFERENCES cases(id) ON DELETE CASCADE,
 content bytea NOT NULL CHECK (octet_length(content) <= 5242880)
);
CREATE TABLE IF NOT EXISTS exports (
 case_id bigint NOT NULL REFERENCES cases(id) ON DELETE CASCADE,
 revision bigint NOT NULL, snapshot jsonb NOT NULL, content bytea,
 done boolean NOT NULL DEFAULT false, failed boolean NOT NULL DEFAULT false,
 attempts integer NOT NULL DEFAULT 0, receipt text NOT NULL DEFAULT '',
 PRIMARY KEY (case_id, revision)
);
CREATE INDEX IF NOT EXISTS exports_pending ON exports(case_id,revision) WHERE NOT done AND NOT failed;

ALTER TABLE users ADD COLUMN IF NOT EXISTS workspace_name text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS workspace_invites (
 id text PRIMARY KEY,
 workspace text NOT NULL,
 workspace_name text NOT NULL,
 role text NOT NULL CHECK (role IN ('technician','reviewer')),
 expires timestamptz NOT NULL
);
