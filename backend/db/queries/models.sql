-- name: GetBoardModelMeta :one
SELECT revision_id, status, sha256, missing, log, tool, created_at, CAST(coalesce(length(glb), 0) AS INTEGER) AS size_bytes
FROM board_models WHERE revision_id = ?;

-- name: GetBoardModelGLB :one
SELECT glb, sha256 FROM board_models WHERE revision_id = ? AND status = 'ready';

-- name: UpsertBoardModel :exec
INSERT INTO board_models (revision_id, status, glb, sha256, missing, log, tool)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (revision_id) DO UPDATE
SET status = excluded.status, glb = excluded.glb, sha256 = excluded.sha256, missing = excluded.missing,
    log = excluded.log, tool = excluded.tool, created_at = CURRENT_TIMESTAMP;
