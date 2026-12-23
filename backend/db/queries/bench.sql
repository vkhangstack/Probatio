-- name: CreateBenchRun :one
INSERT INTO bench_runs (revision_id, verdict, port, firmware, steps, log, started_at, finished_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
RETURNING id;

-- name: ListBenchRuns :many
SELECT id, revision_id, verdict, port, firmware, steps, started_at, finished_at, created_at
FROM bench_runs WHERE revision_id = ? ORDER BY id DESC;

-- name: GetBenchRun :one
SELECT * FROM bench_runs WHERE id = ?;
