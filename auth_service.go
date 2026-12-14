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
	MinPasswordLength  = 15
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
	username, err := validateUsername(username)
	if err != nil {
		return User{}, "", err
	}
	for _, character := range username {
		if character > unicode.MaxASCII {
			return User{}, "", ErrInvalidUsername
		}
	}
	if err := validateNewPassword(password); err != nil {
		return User{}, "", err
	}
	passwordHash, err := hashPassword(password)
	if err != nil {
		return User{}, "", fmt.Errorf("hash password: %w", err)
	}
	token, err := newSessionToken()
	if err != nil {
		return User{}, "", err
	}
	user, err := service.repository.RegisterUser(ctx, username, strings.ToLower(username), passwordHash, tokenDigest(token), service.now().UTC().Add(sessionDuration))
	if err != nil {
		return User{}, "", err
	}
	return user, token, nil
}

func (service *AuthService) Login(
	ctx context.Context,
	username, password string,
) (User, string, error) {
	if len(password) > MaxPasswordLength*utf8.UTFMax || len(username) > MaxUsernameLength*utf8.UTFMax {
		return User{}, "", ErrInvalidCredentials
	}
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
	username, err := validateUsername(username)
	if err != nil {
		return User{}, err
	}
	if len(password) > MaxPasswordLength*utf8.UTFMax {
		return User{}, ErrInvalidPassword
	}
	usernameKey := strings.ToLower(username)
	existing, existingHash, err := service.repository.GetUserByUsernameKey(ctx, usernameKey)
	if err == nil {
		if !existing.IsAdmin() {
			return User{}, ErrUsernameTaken
		}
		if existing.Username == username && password != "change-this-admin-password" && verifyPassword(existingHash, password) {
			return existing, nil
		}
	} else if !errors.Is(err, ErrUserNotFound) {
		return User{}, err
	}
	if err := validateNewPassword(password); err != nil {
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
	token, err := newSessionToken()
	if err != nil {
		return "", err
	}
	expiresAt := service.now().UTC().Add(sessionDuration)
	if err := service.repository.CreateSession(ctx, tokenDigest(token), userID, expiresAt); err != nil {
		return "", err
	}
	return token, nil
}

func newSessionToken() (string, error) {
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return "", fmt.Errorf("generate session token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(tokenBytes), nil
}

func (service *AuthService) FindRecipient(ctx context.Context, username string) (User, error) {
	username, err := validateUsername(strings.TrimPrefix(strings.TrimSpace(username), "@"))
	if err != nil {
		return User{}, err
	}
	user, _, err := service.repository.GetUserByUsernameKey(ctx, strings.ToLower(username))
	if errors.Is(err, ErrUserNotFound) {
		return User{}, ErrRecipientNotFound
	}
	return user, err
}

func (service *AuthService) UpdateProfile(ctx context.Context, actor User, profile Profile) (User, error) {
	if actor.Role != RoleUser {
		return User{}, ErrForbidden
	}
	for _, name := range []*string{&profile.FirstName, &profile.MiddleName, &profile.LastName} {
		*name = strings.Join(strings.Fields(*name), " ")
		if utf8.RuneCountInString(*name) > 60 {
			return User{}, ErrInvalidProfile
		}
		for _, character := range *name {
			if !unicode.IsLetter(character) && !unicode.IsMark(character) && !strings.ContainsRune(" -'’‐.", character) {
				return User{}, ErrInvalidProfile
			}
		}
		if *name != "" && strings.IndexFunc(*name, unicode.IsLetter) < 0 {
			return User{}, ErrInvalidProfile
		}
	}
	if !profile.complete() {
		return User{}, ErrInvalidProfile
	}
	if err := service.repository.UpdateProfile(ctx, actor.ID, profile); err != nil {
		return User{}, err
	}
	actor.Profile = profile
	return actor, nil
}

func validateUsername(username string) (string, error) {
	username = strings.TrimSpace(username)
	usernameLength := utf8.RuneCountInString(username)
	if usernameLength < MinUsernameLength || usernameLength > MaxUsernameLength {
		return "", ErrInvalidUsername
	}
	for _, character := range username {
		if !unicode.IsLetter(character) && !unicode.IsDigit(character) && character != '_' && character != '-' {
			return "", ErrInvalidUsername
		}
	}
	return username, nil
}

func validateNewPassword(password string) error {
	passwordLength := utf8.RuneCountInString(password)
	if passwordLength < MinPasswordLength || passwordLength > MaxPasswordLength {
		return ErrInvalidPassword
	}
	if strings.TrimSpace(password) != password || strings.IndexFunc(password, unicode.IsControl) >= 0 {
		return ErrPasswordWhitespace
	}
	normalized := strings.ToLower(password)
	first, _ := utf8.DecodeRuneInString(normalized)
	if strings.Contains(normalized, "password123") || strings.Contains(normalized, "change-this") ||
		strings.Trim(normalized, string(first)) == "" {
		return ErrWeakPassword
	}
	return nil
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
