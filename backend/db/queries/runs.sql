-- name: CreateRun :one
INSERT INTO runs (revision_id, scenario) VALUES (?, ?)
RETURNING *;

-- name: GetRun :one
SELECT * FROM runs WHERE id = ?;

-- name: ListRunsByRevision :many
SELECT id, revision_id, status, scenario, verdict, score, errors, warnings, max_temp_c, worst_drop_pct,
       error_message, created_at, started_at, finished_at
FROM runs WHERE revision_id = ? ORDER BY id DESC;

-- name: ClaimRun :one
UPDATE runs SET status = 'running', started_at = CURRENT_TIMESTAMP, attempts = attempts + 1
WHERE id = (SELECT id FROM runs WHERE status = 'queued' ORDER BY id LIMIT 1)
  AND status = 'queued'
RETURNING *;

-- name: CompleteRun :exec
UPDATE runs SET status = 'done', report = ?, verdict = ?, score = ?, errors = ?, warnings = ?,
                max_temp_c = ?, worst_drop_pct = ?, finished_at = CURRENT_TIMESTAMP, error_message = NULL
WHERE id = ?;

-- name: FailRun :exec
UPDATE runs SET status = 'failed', error_message = ?, finished_at = CURRENT_TIMESTAMP WHERE id = ?;

-- name: RequeueStaleRuns :execrows
UPDATE runs SET status = CASE WHEN attempts >= 3 THEN 'failed' ELSE 'queued' END,
                error_message = CASE WHEN attempts >= 3 THEN 'worker crashed 3 times on this run' ELSE error_message END
WHERE status = 'running' AND started_at < datetime('now', '-' || CAST(@stale_seconds AS INTEGER) || ' seconds');

-- name: InsertFinding :exec
INSERT INTO findings (run_id, key, code, args, category, severity, title, detail, fix, refs, x, y, layer, value, limit_value)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: DeleteFindings :exec
DELETE FROM findings WHERE run_id = ?;

-- name: ListFindings :many
SELECT * FROM findings WHERE run_id = ?
ORDER BY CASE severity WHEN 'error' THEN 0 WHEN 'warning' THEN 1 ELSE 2 END, category, id;
