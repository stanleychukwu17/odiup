-- name: GetRoleByID :one
SELECT id, code, name, description
FROM roles
WHERE id = $1 LIMIT 1;

-- name: GetRoleByCode :one
SELECT id, code, name, description
FROM roles
WHERE code = $1 LIMIT 1;

-- name: ListRoles :many
SELECT id, code, name, description
FROM roles
ORDER BY id ASC;

-- name: GetUserRoles :many
SELECT r.id, r.code, r.name
FROM user_roles ur
JOIN roles r ON ur.role_id = r.id
WHERE ur.user_id = $1
ORDER BY r.id ASC;

-- name: AssignUserRole :exec
INSERT INTO user_roles (
  user_id,
  role_id,
  role_code,
  who_assigned_user_id
) VALUES (
  $1, $2, $3, $4
)
ON CONFLICT (user_id, role_id) DO NOTHING;

-- name: RemoveUserRole :exec
DELETE FROM user_roles
WHERE user_id = $1 AND role_code = $2;

-- name: CheckUserHasAnyRole :one
SELECT EXISTS (
  SELECT 1 FROM user_roles
  WHERE user_id = $1
);

-- name: GetRolePermissions :many
SELECT p.id, p.code, p.description
FROM role_assigned_permissions rap
JOIN role_permissions p ON rap.permission_id = p.id
WHERE rap.role_id = $1
ORDER BY p.id ASC;
