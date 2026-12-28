-- +goose Up

-- Calls (or parts of them) someone chose to record; the audio is a file named
-- id.wav under the data dir's recordings/ folder. done is 0 while recording.
CREATE TABLE recordings (
    id         TEXT PRIMARY KEY,
    call_id    TEXT NOT NULL,
    line       TEXT NOT NULL,
    direction  TEXT NOT NULL,
    peer       TEXT NOT NULL,
    seconds    INTEGER NOT NULL DEFAULT 0,
    started_at DATETIME NOT NULL,
    done       INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX recordings_started ON recordings (started_at);

-- +goose Down
DROP TABLE recordings;
