-- SPDX-License-Identifier: Apache-2.0

-- Each person's reading position in a PDF, and the index of the PDFs Parts
-- holds. A time is an RFC 3339 text in UTC. No PDF bytes are ever stored.

CREATE TABLE positions (
    principal  TEXT    NOT NULL,
    part_id    BIGINT NOT NULL,
    file_name  TEXT    NOT NULL,
    page       INTEGER NOT NULL,
    page_count INTEGER NOT NULL,
    zoom       DOUBLE PRECISION NULL,
    updated_at TEXT    NOT NULL,
    PRIMARY KEY (principal, part_id, file_name)
);

CREATE INDEX positions_recent ON positions (principal, updated_at DESC);

CREATE TABLE docs (
    part_id         BIGINT NOT NULL,
    file_name       TEXT    NOT NULL,
    part_name       TEXT    NOT NULL,
    folder_path     TEXT    NOT NULL,
    version         INTEGER NOT NULL,
    storage         TEXT    NOT NULL,
    path            TEXT    NOT NULL,
    size            BIGINT NOT NULL,
    sha256          TEXT    NOT NULL,
    part_changed_at TEXT    NOT NULL,
    PRIMARY KEY (part_id, file_name)
);

-- One row per part the index has read, with or without a PDF, so a part with
-- none is not read again until it changes.
CREATE TABLE indexed_parts (
    part_id         BIGINT NOT NULL PRIMARY KEY,
    version         INTEGER NOT NULL,
    part_changed_at TEXT    NOT NULL
);
