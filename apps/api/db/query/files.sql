-- name: CreateFile :one
INSERT INTO files (
  original_name,
  mime_type,
  file_size,
  file_key,
  public_url,
  folder,
  is_public,
  uploaded_by,
  owner_id,
  status
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9, 'uploading'
)
RETURNING *;

-- name: ConfirmUpload :one
UPDATE files
SET status = CASE WHEN @success::boolean = true THEN 'uploaded' ELSE 'failed' END,
    uploaded_at = CASE WHEN @success::boolean = true THEN NOW() ELSE uploaded_at END,
    updated_at = NOW()
WHERE id = @id
  AND (uploaded_by = @uploaded_by OR @uploaded_by IS NULL)
RETURNING *;

-- name: GetFileByID :one
SELECT * FROM files
WHERE id = $1 LIMIT 1;

-- name: GetFileByKey :one
SELECT * FROM files
WHERE file_key = $1 LIMIT 1;

-- name: ListFiles :many
SELECT * FROM files
WHERE ($1::bigint = 0 OR id < $1)
  AND (folder = $3 OR $3 = '')
  AND (uploaded_by = $4 OR $4 = 0)
  AND status != 'deleted'
ORDER BY id DESC
LIMIT $2;

-- name: MarkFileDeleted :one
UPDATE files
SET status = 'deleted',
    updated_at = NOW()
WHERE id = $1
RETURNING *;

-- name: HardDeleteFile :exec
DELETE FROM files
WHERE id = $1;

-- name: CheckFileOwner :one
SELECT EXISTS (
  SELECT 1 FROM files
  WHERE id = $1 AND owner_id = $2
);

-- name: UpdateFileOwner :one
UPDATE files
SET owner_id = $2,
    updated_at = NOW()
WHERE id = $1
RETURNING *;
