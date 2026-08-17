-- +goose Up
CREATE TABLE IF NOT EXISTS users (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  fake_id BIGINT UNIQUE,
  email VARCHAR(255) UNIQUE NOT NULL,
  phone VARCHAR(32) UNIQUE,
  username VARCHAR(100) UNIQUE,
  password_hash VARCHAR(255) NOT NULL,

  first_name VARCHAR(100) NOT NULL,
  last_name VARCHAR(100) NOT NULL,
  middle_name VARCHAR(30),

  gender VARCHAR(10) CHECK (gender IN ('male', 'female')),
  date_of_birth DATE,

  avatar VARCHAR(1000),
  avatar_file_id BIGINT,

  current_country SMALLINT REFERENCES c_countries(id) NOT NULL,
  current_state SMALLINT REFERENCES c_states(id) NOT NULL,
  current_city INT REFERENCES c_cities(id),

  has_role BOOLEAN DEFAULT false,
  account_status VARCHAR(30)
    CHECK (account_status IN (
      'just_registered',
      'placeholder',
      'active',
      'inactive',
      'suspended',
      'banned',
      'deleted'
    ))
    DEFAULT 'just_registered',

  last_login_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_users_account_status ON users(account_status);

-- pg_trgm extension and indexes for fast ILIKE searches
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE INDEX idx_users_first_name_trgm ON users USING gin (first_name gin_trgm_ops);
CREATE INDEX idx_users_last_name_trgm ON users USING gin (last_name gin_trgm_ops);
CREATE INDEX idx_users_username_trgm ON users USING gin (username gin_trgm_ops);


-- USERS Phone number table
CREATE TABLE users_phone_numbers (
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  owner_is_verified BOOLEAN DEFAULT false,
  phone VARCHAR(25) UNIQUE NOT NULL,
  raw_input VARCHAR(25) NOT NULL,
  phonecode VARCHAR(10) NOT NULL,
  on_whatsapp BOOLEAN DEFAULT false,
  is_default BOOLEAN DEFAULT false,
  is_active BOOLEAN DEFAULT true
);
CREATE INDEX idx_users_phone_numbers_user_id ON users_phone_numbers(user_id);
CREATE INDEX idx_users_phone_numbers_phone ON users_phone_numbers(phone);

-- +goose Down
DROP TABLE IF EXISTS users_phone_numbers;
DROP TABLE IF EXISTS users CASCADE;
