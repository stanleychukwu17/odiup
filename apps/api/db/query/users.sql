-- name: GetUserByID :one
SELECT * FROM users
WHERE id = $1 LIMIT 1;

-- name: GetUserByFakeID :one
SELECT * FROM users
WHERE fake_id = $1 LIMIT 1;

-- name: GetUserByEmail :one
SELECT * FROM users
WHERE email = $1 LIMIT 1;

-- name: GetUserByUsername :one
SELECT * FROM users
WHERE username = $1 LIMIT 1;

-- name: GetUserByPhone :one
SELECT * FROM users
WHERE phone = $1 LIMIT 1;

-- name: CreateUser :one
INSERT INTO users (
  fake_id,
  email,
  phone,
  username,
  password_hash,
  first_name,
  last_name,
  middle_name,
  gender,
  date_of_birth,
  avatar,
  avatar_file_id,
  current_country,
  current_state,
  current_city,
  account_status
) VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16
)
RETURNING *;

-- name: UpdateUserAvatar :exec
UPDATE users
SET avatar = $2,
    avatar_file_id = $3,
    updated_at = NOW()
WHERE id = $1;

-- name: UpdateUserProfile :one
UPDATE users
SET first_name = $2,
    last_name = $3,
    middle_name = $4,
    gender = $5,
    avatar = $6,
    avatar_file_id = $7,
    current_country = $8,
    current_state = $9,
    current_city = $10,
    updated_at = NOW()
WHERE id = $1
RETURNING *;

-- name: UpdateUserLastLogin :exec
UPDATE users
SET last_login_at = NOW(),
    updated_at = NOW()
WHERE id = $1;

-- name: UpdateUserAccountStatus :exec
UPDATE users
SET account_status = $2,
    updated_at = NOW()
WHERE id = $1;

-- name: UpdateOnboardingProfile :one
UPDATE users
SET username = $2,
    first_name = $3,
    last_name = $4,
    middle_name = $5,
    gender = $6,
    date_of_birth = $7,
    current_country = $8,
    current_state = $9,
    current_city = $10,
    account_status = 'active',
    updated_at = NOW()
WHERE id = $1
RETURNING *;

-- name: ListUsers :many
-- ListUsers fetches a paginated list of users with optional filtering.
-- We use sqlc.narg() (nullable argument) to make filters optional:
-- If a parameter like 'cursor' is not provided (null), the 'sqlc.narg('cursor')::bigint IS NULL' 
-- condition becomes true, effectively skipping that filter.
-- This allows us to use a single dynamic query instead of writing multiple separate queries.
SELECT u.id, u.fake_id FROM users u
WHERE 
  (sqlc.narg('cursor')::bigint IS NULL OR u.id < sqlc.narg('cursor')::bigint)
  AND (sqlc.narg('role_codes')::text[] IS NULL OR EXISTS (
      -- Use EXISTS instead of LEFT JOIN to avoid returning duplicate user rows 
      -- if a user somehow has multiple roles (or just to keep the base query simple).
      SELECT 1 FROM user_roles ur WHERE ur.user_id = u.id AND ur.role_code = ANY(sqlc.narg('role_codes')::text[])
  ))
  AND (sqlc.narg('search')::text IS NULL OR (
      u.first_name ILIKE '%' || sqlc.narg('search')::text || '%' OR
      u.last_name ILIKE '%' || sqlc.narg('search')::text || '%' OR
      u.username ILIKE '%' || sqlc.narg('search')::text || '%'
  ))
  AND (sqlc.narg('account_status')::text[] IS NULL OR u.account_status = ANY(sqlc.narg('account_status')::text[]))
  AND (sqlc.narg('country_ids')::smallint[] IS NULL OR u.current_country = ANY(sqlc.narg('country_ids')::smallint[]))
  AND (sqlc.narg('state_ids')::smallint[] IS NULL OR u.current_state = ANY(sqlc.narg('state_ids')::smallint[]))
ORDER BY u.id DESC
LIMIT sqlc.arg('limit_num')::int;

-- name: DeleteUser :exec
UPDATE users
SET account_status = 'deleted'
WHERE id = $1;

-- name: UpdateUserHasRole :exec
UPDATE users
SET has_role = $2,
    updated_at = NOW()
WHERE id = $1;

-- name: GetFakeIDByUsername :one
SELECT fake_id FROM users
WHERE username = $1 LIMIT 1;

-- name: GetFakeIDByEmail :one
SELECT fake_id FROM users
WHERE email = $1 LIMIT 1;

-- name: GetFakeIDByPhone :one
SELECT fake_id FROM users
WHERE phone = $1 LIMIT 1;

-- name: GetUserPhoneNumbersByUserID :many
SELECT * FROM users_phone_numbers
WHERE user_id = $1 AND is_active = true
ORDER BY is_default DESC, id ASC;

-- name: CountAllUserPhoneNumbers :one
SELECT COUNT(*) FROM users_phone_numbers
WHERE user_id = $1;

-- name: CreatePhoneNumber :one
INSERT INTO users_phone_numbers (
  user_id,
  phone,
  phonecode,
  raw_input,
  on_whatsapp,
  is_default
) VALUES (
  $1, $2, $3, $4, $5, $6
)
RETURNING *;

-- name: UpdatePhoneNumber :exec
UPDATE users_phone_numbers
SET on_whatsapp = $3,
    is_default = $4
WHERE id = $1 AND user_id = $2;

-- name: DeleteUserPhoneNumber :exec
DELETE FROM users_phone_numbers
WHERE id = $1 AND user_id = $2;

-- name: GetFakeIDByAdditionalPhone :one
SELECT u.fake_id
FROM users u
JOIN users_phone_numbers upn ON upn.user_id = u.id
WHERE upn.phone = $1
LIMIT 1;

-- name: UpdateUserFakeID :exec
UPDATE users
SET fake_id = $2,
    updated_at = NOW()
WHERE id = $1;

