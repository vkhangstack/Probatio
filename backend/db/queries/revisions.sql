-- name: CreateRevision :one
INSERT INTO revisions (project_id, label, notes, source_format, import_messages) VALUES (?, ?, ?, ?, ?)
RETURNING *;

-- name: GetRevision :one
SELECT * FROM revisions WHERE id = ?;

-- name: ListRevisions :many
SELECT r.id, r.project_id, r.label, r.notes, r.created_at, r.source_format,
       lr.id             AS last_run_id,
       lr.status         AS last_status,
       lr.verdict        AS last_verdict,
       lr.score          AS last_score,
       lr.errors         AS last_errors,
       lr.warnings       AS last_warnings,
       lr.max_temp_c     AS last_max_temp_c,
       lr.worst_drop_pct AS last_worst_drop_pct
FROM revisions r
LEFT JOIN runs lr ON lr.id = (SELECT max(ru.id) FROM runs ru WHERE ru.revision_id = r.id)
WHERE r.project_id = ?
ORDER BY r.id DESC;

-- name: DeleteRevision :execrows
DELETE FROM revisions WHERE id = ?;

-- name: AddRevisionFile :one
INSERT INTO revision_files (revision_id, kind, name, size_bytes, sha256, data)
VALUES (?, ?, ?, ?, ?, ?)
RETURNING id, revision_id, kind, name, size_bytes, sha256, created_at;

-- name: ListRevisionFiles :many
SELECT id, revision_id, kind, name, size_bytes, sha256, created_at
FROM revision_files WHERE revision_id = ? ORDER BY kind, name;

-- name: GetRevisionFileData :many
SELECT kind, name, data FROM revision_files WHERE revision_id = ? ORDER BY kind, name;

-- name: GetRevisionFile :one
SELECT * FROM revision_files WHERE id = ? AND revision_id = ?;

-- name: GetRevisionPCB :one
SELECT data FROM revision_files WHERE revision_id = ? AND kind = 'pcb' LIMIT 1;
