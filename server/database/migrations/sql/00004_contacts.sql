-- +goose Up

-- Names for numbers: the people we text and call (we only ever learn their
-- number). One name per number, shared by all our lines.
CREATE TABLE contacts (
    number     TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    updated_at DATETIME NOT NULL
);

-- +goose Down
DROP TABLE contacts;
