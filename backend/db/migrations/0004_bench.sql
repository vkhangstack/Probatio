-- Results of firmware/bringup on a real board, uploaded by `probatio bench`.

CREATE TABLE bench_runs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    revision_id INTEGER  NOT NULL REFERENCES revisions(id) ON DELETE CASCADE,
    verdict     TEXT     NOT NULL CHECK (verdict IN ('PASS', 'FAIL', 'INCOMPLETE', 'ABORTED')),
    port        TEXT     NOT NULL,
    firmware    TEXT     NOT NULL DEFAULT '',
    steps       TEXT     NOT NULL, -- JSON array of {name, result, code, detail}
    log         TEXT     NOT NULL,
    started_at  DATETIME NOT NULL,
    finished_at DATETIME NOT NULL,
    created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX bench_runs_rev_idx ON bench_runs(revision_id);
