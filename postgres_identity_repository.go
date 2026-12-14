package main

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresIdentityRepository struct {
	pool *pgxpool.Pool
}

var _ IdentityRepository = (*PostgresIdentityRepository)(nil)

func NewPostgresIdentityRepository(pool *pgxpool.Pool) *PostgresIdentityRepository {
	return &PostgresIdentityRepository{pool: pool}
}

func (repo *PostgresIdentityRepository) RegisterUser(
	ctx context.Context,
	username, usernameKey, passwordHash, tokenHash string,
	expiresAt time.Time,
) (User, error) {
	var user User
	const query = `
		WITH deleted AS (
			DELETE FROM sessions WHERE expires_at <= NOW()
		), registered AS (
			INSERT INTO users (username, username_key, password_hash, role)
			VALUES ($1, $2, $3, 'user')
			RETURNING id, username, role, created_at
		), signed_in AS (
			INSERT INTO sessions (token_hash, user_id, expires_at)
			SELECT $4, id, $5 FROM registered
		)
		SELECT id, username, role, created_at FROM registered
	`
	err := repo.pool.QueryRow(ctx, query, username, usernameKey, passwordHash, tokenHash, expiresAt).Scan(
		&user.ID,
		&user.Username,
		&user.Role,
		&user.CreatedAt,
	)
	var postgresError *pgconn.PgError
	if errors.As(err, &postgresError) && postgresError.Code == "23505" {
		switch postgresError.ConstraintName {
		case "users_username_key_key":
			return User{}, ErrUsernameTaken
		case "sessions_pkey":
			return User{}, errSessionTokenConflict
		}
	}
	if err != nil {
		return User{}, err
	}
	return user, nil
}

func (repo *PostgresIdentityRepository) GetUserByUsernameKey(
	ctx context.Context,
	usernameKey string,
) (User, string, error) {
	var user User
	var passwordHash string
	const query = `
		SELECT id, username, password_hash, role, created_at, first_name, middle_name, last_name
		FROM users
		WHERE username_key = $1
	`
	err := repo.pool.QueryRow(ctx, query, usernameKey).Scan(
		&user.ID,
		&user.Username,
		&passwordHash,
		&user.Role,
		&user.CreatedAt,
		&user.FirstName, &user.MiddleName, &user.LastName,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, "", ErrUserNotFound
	}
	if err != nil {
		return User{}, "", err
	}
	return user, passwordHash, nil
}

func (repo *PostgresIdentityRepository) UpsertAdmin(
	ctx context.Context,
	username, usernameKey, passwordHash string,
) (User, error) {
	var user User
	const query = `
		WITH admin AS (
			INSERT INTO users (username, username_key, password_hash, role)
			VALUES ($1, $2, $3, 'admin')
			ON CONFLICT (username_key) DO UPDATE
			SET username = EXCLUDED.username, password_hash = EXCLUDED.password_hash
			WHERE users.role = 'admin'
			RETURNING id, username, role, created_at
		), revoked AS (
			DELETE FROM sessions WHERE user_id IN (SELECT id FROM admin)
		)
		SELECT id, username, role, created_at FROM admin
	`
	err := repo.pool.QueryRow(ctx, query, username, usernameKey, passwordHash).Scan(
		&user.ID,
		&user.Username,
		&user.Role,
		&user.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrUsernameTaken
	}
	if err != nil {
		return User{}, err
	}
	return user, nil
}

func (repo *PostgresIdentityRepository) CreateSession(
	ctx context.Context,
	tokenHash string,
	userID int64,
	expiresAt time.Time,
) error {
	const query = `
		WITH deleted AS (
			DELETE FROM sessions WHERE expires_at <= NOW()
		)
		INSERT INTO sessions (token_hash, user_id, expires_at)
		VALUES ($1, $2, $3)
	`
	_, err := repo.pool.Exec(ctx, query, tokenHash, userID, expiresAt)
	return err
}

func (repo *PostgresIdentityRepository) GetUserBySession(
	ctx context.Context,
	tokenHash string,
	now time.Time,
) (User, error) {
	var user User
	const query = `
		SELECT users.id, users.username, users.role, users.created_at, users.first_name, users.middle_name, users.last_name
		FROM sessions
		JOIN users ON users.id = sessions.user_id
		WHERE sessions.token_hash = $1 AND sessions.expires_at > $2
	`
	err := repo.pool.QueryRow(ctx, query, tokenHash, now).Scan(
		&user.ID,
		&user.Username,
		&user.Role,
		&user.CreatedAt,
		&user.FirstName, &user.MiddleName, &user.LastName,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrUnauthenticated
	}
	if err != nil {
		return User{}, err
	}
	return user, nil
}

func (repo *PostgresIdentityRepository) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := repo.pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, tokenHash)
	return err
}

func (repo *PostgresIdentityRepository) ListUsers(ctx context.Context) ([]User, error) {
	const query = `
		SELECT id, username, role, created_at, first_name, middle_name, last_name
		FROM users
		ORDER BY id
	`
	rows, err := repo.pool.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	users := make([]User, 0)
	for rows.Next() {
		var user User
		if err := rows.Scan(&user.ID, &user.Username, &user.Role, &user.CreatedAt, &user.FirstName, &user.MiddleName, &user.LastName); err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return users, nil
}

func (repo *PostgresIdentityRepository) UpdateProfile(ctx context.Context, userID int64, profile Profile) error {
	result, err := repo.pool.Exec(ctx, `
		UPDATE users SET first_name = $2, middle_name = $3, last_name = $4 WHERE id = $1
	`, userID, profile.FirstName, profile.MiddleName, profile.LastName)
	if err == nil && result.RowsAffected() == 0 {
		return ErrUserNotFound
	}
	return err
}
