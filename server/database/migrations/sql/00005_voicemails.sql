-- +goose Up

-- Our copy of the messages in the VoIP.ms voicemail boxes; the audio is a
-- file named id under the data dir's voicemail/ folder. key is what stays the
-- same about a message there (its number in the box changes). Deleted rows
-- stay, so a message VoIP.ms still lists isn't fetched again.
CREATE TABLE voicemails (
    id          TEXT PRIMARY KEY,
    line        TEXT NOT NULL,
    key         TEXT NOT NULL UNIQUE,
    peer        TEXT NOT NULL,
    name        TEXT NOT NULL DEFAULT '',
    seconds     INTEGER NOT NULL DEFAULT 0,
    has_audio   INTEGER NOT NULL DEFAULT 0,
    received_at DATETIME NOT NULL,
    read_at     DATETIME,
    deleted_at  DATETIME
);
CREATE INDEX voicemails_received ON voicemails (received_at);

-- +goose Down
DROP TABLE voicemails;
