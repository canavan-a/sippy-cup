-- +goose Up

-- A signed-in app (web tab or phone). The token itself is never stored.
CREATE TABLE sessions (
    token_hash  TEXT PRIMARY KEY,
    password_fp TEXT NOT NULL,
    user_agent  TEXT NOT NULL DEFAULT '',
    created_at  DATETIME NOT NULL,
    expires_at  DATETIME NOT NULL
);

-- One SMS, either way. peer is the other party in E.164. A long outgoing
-- text is one row even though it goes out as several SIP MESSAGEs.
CREATE TABLE messages (
    id          TEXT PRIMARY KEY,
    direction   TEXT NOT NULL,              -- in | out
    peer        TEXT NOT NULL,
    body        TEXT NOT NULL,
    status      TEXT NOT NULL,              -- received | sending | sent | failed
    error       TEXT NOT NULL DEFAULT '',
    sip_call_id TEXT NOT NULL DEFAULT '',   -- inbound: dedupes retransmits
    created_at  DATETIME NOT NULL,
    read_at     DATETIME
);
CREATE INDEX messages_peer_created ON messages (peer, created_at);
CREATE UNIQUE INDEX messages_sip_call_id ON messages (sip_call_id) WHERE sip_call_id != '';

-- The call log. Until calls are bridged to the app, every inbound call is
-- turned away and logged as missed.
CREATE TABLE calls (
    id         TEXT PRIMARY KEY,
    direction  TEXT NOT NULL,               -- in | out
    peer       TEXT NOT NULL,               -- E.164, or 'anonymous'
    status     TEXT NOT NULL,               -- missed | answered | failed | …
    started_at DATETIME NOT NULL,
    ended_at   DATETIME
);
CREATE INDEX calls_started ON calls (started_at);

-- +goose Down
DROP TABLE calls;
DROP TABLE messages;
DROP TABLE sessions;
