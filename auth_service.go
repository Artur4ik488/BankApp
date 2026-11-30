package main

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	MinUsernameLength  = 3
	MaxUsernameLength  = 32
	MinPasswordLength  = 12
	MaxPasswordLength  = 128
	passwordIterations = 600_000
	sessionDuration    = 7 * 24 * time.Hour
)

type AuthService struct {
	repository IdentityRepository
	now        func() time.Time
}

func NewAuthService(repository IdentityRepository) *AuthService {
	return &AuthService{repository: repository, now: time.Now}
}

func (service *AuthService) Register(
	ctx context.Context,
	username, password string,
) (User, string, error) {
	username, usernameKey, err := validateCredentials(username, password)
	if err != nil {
		return User{}, "", err
	}
	passwordHash, err := hashPassword(password)
	if err != nil {
		return User{}, "", fmt.Errorf("hash password: %w", err)
	}
	user, err := service.repository.CreateUser(ctx, username, usernameKey, passwordHash, RoleUser)
	if err != nil {
		return User{}, "", err
	}
	token, err := service.newSession(ctx, user.ID)
	if err != nil {
		return User{}, "", err
	}
	return user, token, nil
}

func (service *AuthService) Login(
	ctx context.Context,
	username, password string,
) (User, string, error) {
	usernameKey := strings.ToLower(strings.TrimSpace(username))
	user, passwordHash, err := service.repository.GetUserByUsernameKey(ctx, usernameKey)
	if err != nil {
		if errors.Is(err, ErrUserNotFound) {
			_ = verifyPassword(dummyPasswordHash, password)
			return User{}, "", ErrInvalidCredentials
		}
		return User{}, "", err
	}
	if !verifyPassword(passwordHash, password) {
		return User{}, "", ErrInvalidCredentials
	}
	token, err := service.newSession(ctx, user.ID)
	if err != nil {
		return User{}, "", err
	}
	return user, token, nil
}

func (service *AuthService) Authenticate(ctx context.Context, token string) (User, error) {
	if token == "" {
		return User{}, ErrUnauthenticated
	}
	return service.repository.GetUserBySession(ctx, tokenDigest(token), service.now().UTC())
}

func (service *AuthService) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return service.repository.DeleteSession(ctx, tokenDigest(token))
}

func (service *AuthService) BootstrapAdmin(
	ctx context.Context,
	username, password string,
) (User, error) {
	username, usernameKey, err := validateCredentials(username, password)
	if err != nil {
		return User{}, err
	}
	passwordHash, err := hashPassword(password)
	if err != nil {
		return User{}, fmt.Errorf("hash admin password: %w", err)
	}
	return service.repository.UpsertAdmin(ctx, username, usernameKey, passwordHash)
}

func (service *AuthService) ListUsers(ctx context.Context, actor User) ([]User, error) {
	if !actor.IsAdmin() {
		return nil, ErrForbidden
	}
	return service.repository.ListUsers(ctx)
}

func (service *AuthService) newSession(ctx context.Context, userID int64) (string, error) {
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return "", fmt.Errorf("generate session token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(tokenBytes)
	expiresAt := service.now().UTC().Add(sessionDuration)
	if err := service.repository.CreateSession(ctx, tokenDigest(token), userID, expiresAt); err != nil {
		return "", err
	}
	return token, nil
}

func validateCredentials(username, password string) (string, string, error) {
	username = strings.TrimSpace(username)
	usernameLength := utf8.RuneCountInString(username)
	if usernameLength < MinUsernameLength || usernameLength > MaxUsernameLength {
		return "", "", ErrInvalidUsername
	}
	for _, character := range username {
		if !unicode.IsLetter(character) && !unicode.IsDigit(character) && character != '_' && character != '-' {
			return "", "", ErrInvalidUsername
		}
	}
	passwordLength := utf8.RuneCountInString(password)
	if passwordLength < MinPasswordLength || passwordLength > MaxPasswordLength {
		return "", "", ErrInvalidPassword
	}
	return username, strings.ToLower(username), nil
}

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	derivedKey, err := pbkdf2.Key(sha256.New, password, salt, passwordIterations, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(
		"$pbkdf2-sha256$%d$%s$%s",
		passwordIterations,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(derivedKey),
	), nil
}

func verifyPassword(encodedHash, password string) bool {
	parts := strings.Split(encodedHash, "$")
	if len(parts) != 5 || parts[1] != "pbkdf2-sha256" {
		return false
	}
	iterations, err := strconv.Atoi(parts[2])
	if err != nil || iterations < 1 || iterations > 2_000_000 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(want) != 32 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iterations, len(want))
	return err == nil && hmac.Equal(got, want)
}

func tokenDigest(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

// A fixed, valid hash keeps failed logins for unknown users close in cost to
// failed logins for existing users without storing a real account password.
const dummyPasswordHash = "$pbkdf2-sha256$600000$MDEyMzQ1Njc4OWFiY2RlZg$l3Qx0vWpl8d3Q4oWnKFOiAbY1YqR4duQ2p4nYd6JwS8"
