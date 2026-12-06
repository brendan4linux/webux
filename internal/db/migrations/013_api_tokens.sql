-- Scoped service tokens for machine clients (e.g. Webux Vanguard).
-- Only a SHA-256 hash of each token is stored; the plaintext is shown once at creation.
CREATE TABLE IF NOT EXISTS webux_api_tokens (
    id           TEXT PRIMARY KEY,           -- public identifier, embedded in the token
    name         TEXT NOT NULL,              -- client name shown in audit logs
    scope        TEXT NOT NULL,              -- 'read' or 'action'
    token_hash   TEXT NOT NULL,              -- hex SHA-256 of the full token string
    created_by   TEXT NOT NULL DEFAULT '',
    created_at   DATETIME NOT NULL DEFAULT (datetime('now')),
    expires_at   DATETIME,                   -- NULL = never expires
    last_used_at DATETIME,
    last_used_ip TEXT NOT NULL DEFAULT '',
    revoked_at   DATETIME
);
