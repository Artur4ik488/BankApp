package main

import (
	"context"
	"time"
)

type Role string

const (
	RoleUser  Role = "user"
	RoleAdmin Role = "admin"
)

type User struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Profile
	Role      Role      `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

type Profile struct {
	FirstName  string `json:"first_name"`
	MiddleName string `json:"middle_name"`
	LastName   string `json:"last_name"`
}

func (profile Profile) complete() bool {
	return profile.FirstName != "" && profile.LastName != ""
}

func (user User) IsAdmin() bool {
	return user.Role == RoleAdmin
}

type IdentityRepository interface {
	RegisterUser(ctx context.Context, username, usernameKey, passwordHash, tokenHash string, expiresAt time.Time) (User, error)
	GetUserByUsernameKey(ctx context.Context, usernameKey string) (User, string, error)
	UpsertAdmin(ctx context.Context, username, usernameKey, passwordHash string) (User, error)
	CreateSession(ctx context.Context, tokenHash string, userID int64, expiresAt time.Time) error
	GetUserBySession(ctx context.Context, tokenHash string, now time.Time) (User, error)
	DeleteSession(ctx context.Context, tokenHash string) error
	ListUsers(ctx context.Context) ([]User, error)
	UpdateProfile(ctx context.Context, userID int64, profile Profile) error
}
