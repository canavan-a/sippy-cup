-- +goose Up

-- The VoIP.ms message ID of a text that came by webhook (MMS, or any text
-- when the webhook is on): VoIP.ms retries until it hears 202, so this
-- dedupes.
ALTER TABLE messages ADD COLUMN voipms_id TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX messages_voipms_id ON messages (voipms_id) WHERE voipms_id != '';

-- A picture (or audio/video clip) in an MMS, stored under the data dir's
-- media/ folder by id.
CREATE TABLE media (
    id           TEXT PRIMARY KEY,
    message_id   TEXT NOT NULL REFERENCES messages (id) ON DELETE CASCADE,
    content_type TEXT NOT NULL,
    size         INTEGER NOT NULL,
    position     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX media_message ON media (message_id, position);

-- Calls now get answered: how long, and why one ended.
ALTER TABLE calls ADD COLUMN answered_at DATETIME;
ALTER TABLE calls ADD COLUMN reason TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE calls DROP COLUMN reason;
ALTER TABLE calls DROP COLUMN answered_at;
DROP TABLE media;
DROP INDEX messages_voipms_id;
ALTER TABLE messages DROP COLUMN voipms_id;
