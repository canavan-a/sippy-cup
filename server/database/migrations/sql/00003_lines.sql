-- +goose Up

-- Several numbers ("lines"): each text and call belongs to the one it came
-- in on or went out from, by that line's DID in E.164. Rows from before are
-- '' until the server starts and gives them to its first line.
ALTER TABLE messages ADD COLUMN line TEXT NOT NULL DEFAULT '';
ALTER TABLE calls ADD COLUMN line TEXT NOT NULL DEFAULT '';
CREATE INDEX messages_line_peer_created ON messages (line, peer, created_at);
CREATE INDEX calls_line_started ON calls (line, started_at);

-- +goose Down
DROP INDEX calls_line_started;
DROP INDEX messages_line_peer_created;
ALTER TABLE calls DROP COLUMN line;
ALTER TABLE messages DROP COLUMN line;
