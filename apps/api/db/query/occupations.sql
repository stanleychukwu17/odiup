-- name: GetOccupations :many
SELECT * FROM occupations
ORDER BY category ASC, name ASC;

-- name: ListOccupationsByCategory :many
SELECT * FROM occupations
WHERE category = $1
ORDER BY name ASC;

-- name: GetOccupationByID :one
SELECT * FROM occupations
WHERE id = $1 LIMIT 1;

-- name: GetOccupationByName :one
SELECT * FROM occupations
WHERE name = $1 LIMIT 1;
