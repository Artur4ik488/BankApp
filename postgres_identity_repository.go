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

func (repo *PostgresIdentityRepository) CreateUser(
	ctx context.Context,
	username, usernameKey, passwordHash string,
	role Role,
) (User, error) {
	var user User
	const query = `
		INSERT INTO users (username, username_key, password_hash, role)
		VALUES ($1, $2, $3, $4)
		RETURNING id, username, role, created_at
	`
	err := repo.pool.QueryRow(ctx, query, username, usernameKey, passwordHash, role).Scan(
		&user.ID,
		&user.Username,
		&user.Role,
		&user.CreatedAt,
	)
	var postgresError *pgconn.PgError
	if errors.As(err, &postgresError) && postgresError.Code == "23505" {
		return User{}, ErrUsernameTaken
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
		SELECT id, username, password_hash, role, created_at
		FROM users
		WHERE username_key = $1
	`
	err := repo.pool.QueryRow(ctx, query, usernameKey).Scan(
		&user.ID,
		&user.Username,
		&passwordHash,
		&user.Role,
		&user.CreatedAt,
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
		INSERT INTO users (username, username_key, password_hash, role)
		VALUES ($1, $2, $3, 'admin')
		ON CONFLICT (username_key) DO UPDATE
		SET username = EXCLUDED.username,
			password_hash = EXCLUDED.password_hash,
			role = 'admin'
		RETURNING id, username, role, created_at
	`
	err := repo.pool.QueryRow(ctx, query, username, usernameKey, passwordHash).Scan(
		&user.ID,
		&user.Username,
		&user.Role,
		&user.CreatedAt,
	)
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
		SELECT users.id, users.username, users.role, users.created_at
		FROM sessions
		JOIN users ON users.id = sessions.user_id
		WHERE sessions.token_hash = $1 AND sessions.expires_at > $2
	`
	err := repo.pool.QueryRow(ctx, query, tokenHash, now).Scan(
		&user.ID,
		&user.Username,
		&user.Role,
		&user.CreatedAt,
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
		SELECT id, username, role, created_at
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
		if err := rows.Scan(&user.ID, &user.Username, &user.Role, &user.CreatedAt); err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return users, nil
}
