-- Firmware (.bin) uploaded with a revision is stored as another file kind.

CREATE TABLE revision_files_new (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    revision_id INTEGER  NOT NULL REFERENCES revisions(id) ON DELETE CASCADE,
    kind        TEXT     NOT NULL CHECK (kind IN ('pcb', 'source', 'bom', 'gerber', 'firmware')),
    name        TEXT     NOT NULL,
    size_bytes  INTEGER  NOT NULL,
    sha256      TEXT     NOT NULL,
    data        BLOB     NOT NULL,
    created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
INSERT INTO revision_files_new (id, revision_id, kind, name, size_bytes, sha256, data, created_at)
    SELECT id, revision_id, kind, name, size_bytes, sha256, data, created_at FROM revision_files;
DROP TABLE revision_files;
ALTER TABLE revision_files_new RENAME TO revision_files;
CREATE INDEX revision_files_rev_idx ON revision_files(revision_id);
