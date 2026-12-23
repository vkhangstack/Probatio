-- name: CreateProject :one
INSERT INTO projects (name, description) VALUES (?, ?)
RETURNING *;

-- name: GetProject :one
SELECT * FROM projects WHERE id = ?;

-- name: ListProjects :many
SELECT p.id, p.name, p.description, p.created_at, p.updated_at,
       (SELECT count(*) FROM revisions r WHERE r.project_id = p.id) AS revision_count,
       lr.verdict    AS last_verdict,
       lr.score      AS last_score,
       lr.created_at AS last_run_at
FROM projects p
LEFT JOIN runs lr ON lr.id = (
    SELECT max(ru.id) FROM runs ru JOIN revisions rv ON rv.id = ru.revision_id WHERE rv.project_id = p.id
)
ORDER BY p.updated_at DESC, p.id DESC;

-- name: TouchProject :exec
UPDATE projects SET updated_at = CURRENT_TIMESTAMP WHERE id = ?;

-- name: UpdateProject :one
UPDATE projects SET name = ?, description = ?, updated_at = CURRENT_TIMESTAMP
WHERE id = ?
RETURNING *;

-- name: DeleteProject :execrows
DELETE FROM projects WHERE id = ?;
