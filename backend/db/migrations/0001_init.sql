-- Probatio schema (SQLite). Timestamps are UTC, stored as DATETIME text.

CREATE TABLE projects (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT     NOT NULL,
    description TEXT     NOT NULL DEFAULT '',
    created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- One uploaded design package (PCB + optional BOM + optional Gerbers).
CREATE TABLE revisions (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    project_id  INTEGER  NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    label       TEXT     NOT NULL,
    notes       TEXT     NOT NULL DEFAULT '',
    created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX revisions_project_idx ON revisions(project_id, created_at DESC);

CREATE TABLE revision_files (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    revision_id INTEGER  NOT NULL REFERENCES revisions(id) ON DELETE CASCADE,
    kind        TEXT     NOT NULL CHECK (kind IN ('pcb', 'bom', 'gerber')),
    name        TEXT     NOT NULL,
    size_bytes  INTEGER  NOT NULL,
    sha256      TEXT     NOT NULL,
    data        BLOB     NOT NULL,
    created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX revision_files_rev_idx ON revision_files(revision_id);

-- A simulation/validation run of a revision under one operating scenario.
CREATE TABLE runs (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    revision_id    INTEGER  NOT NULL REFERENCES revisions(id) ON DELETE CASCADE,
    status         TEXT     NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'done', 'failed')),
    scenario       TEXT     NOT NULL DEFAULT '{}',   -- JSON
    report         TEXT,                            -- JSON
    verdict        TEXT,
    score          INTEGER,
    errors         INTEGER  NOT NULL DEFAULT 0,
    warnings       INTEGER  NOT NULL DEFAULT 0,
    max_temp_c     REAL,
    worst_drop_pct REAL,
    error_message  TEXT,
    attempts       INTEGER  NOT NULL DEFAULT 0,
    created_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    started_at     DATETIME,
    finished_at    DATETIME
);
CREATE INDEX runs_revision_idx ON runs(revision_id, created_at DESC);
CREATE INDEX runs_queue_idx ON runs(status, created_at);

-- Findings are stored as rows so revisions can be diffed and queried.
CREATE TABLE findings (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id      INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    key         TEXT    NOT NULL,
    code        TEXT    NOT NULL DEFAULT '',
    args        TEXT    NOT NULL DEFAULT '{}',  -- JSON object of message arguments
    category    TEXT    NOT NULL,
    severity    TEXT    NOT NULL CHECK (severity IN ('error', 'warning', 'info')),
    title       TEXT    NOT NULL,
    detail      TEXT    NOT NULL,
    fix         TEXT    NOT NULL DEFAULT '',
    refs        TEXT    NOT NULL DEFAULT '[]',  -- JSON array of reference designators
    x           REAL,
    y           REAL,
    layer       TEXT    NOT NULL DEFAULT '',
    value       REAL,
    limit_value REAL
);
CREATE INDEX findings_run_idx ON findings(run_id);

-- Realistic 3D board models (GLB) rendered by kicad-cli with the KiCad 3D library.
CREATE TABLE board_models (
    revision_id INTEGER  PRIMARY KEY REFERENCES revisions(id) ON DELETE CASCADE,
    status      TEXT     NOT NULL CHECK (status IN ('ready', 'failed')),
    glb         BLOB,
    sha256      TEXT     NOT NULL DEFAULT '',
    missing     TEXT     NOT NULL DEFAULT '[]',  -- JSON array of refs without a 3D model
    log         TEXT     NOT NULL DEFAULT '',
    tool        TEXT     NOT NULL DEFAULT '',
    created_at  DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
