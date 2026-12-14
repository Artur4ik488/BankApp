package main

import (
	"context"
	"sort"
	"sync"
	"time"
)

type storedIdentity struct {
	user         User
	usernameKey  string
	passwordHash string
}

type storedSession struct {
	userID    int64
	expiresAt time.Time
}

type IdentityStore struct {
	mu          sync.RWMutex
	users       map[int64]storedIdentity
	userIDByKey map[string]int64
	sessions    map[string]storedSession
	nextID      int64
}

var _ IdentityRepository = (*IdentityStore)(nil)

func NewIdentityStore() *IdentityStore {
	return &IdentityStore{
		users:       make(map[int64]storedIdentity),
		userIDByKey: make(map[string]int64),
		sessions:    make(map[string]storedSession),
		nextID:      1,
	}
}

func (store *IdentityStore) CreateUser(
	ctx context.Context,
	username, usernameKey, passwordHash string,
	role Role,
) (User, error) {
	if err := ctx.Err(); err != nil {
		return User{}, err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.createUser(username, usernameKey, passwordHash, role)
}

func (store *IdentityStore) RegisterUser(
	ctx context.Context,
	username, usernameKey, passwordHash, tokenHash string,
	expiresAt time.Time,
) (User, error) {
	if err := ctx.Err(); err != nil {
		return User{}, err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if _, exists := store.sessions[tokenHash]; exists {
		return User{}, errSessionTokenConflict
	}
	user, err := store.createUser(username, usernameKey, passwordHash, RoleUser)
	if err != nil {
		return User{}, err
	}
	store.sessions[tokenHash] = storedSession{userID: user.ID, expiresAt: expiresAt}
	return user, nil
}

// createUser expects the store lock to be held.
func (store *IdentityStore) createUser(username, usernameKey, passwordHash string, role Role) (User, error) {
	if _, exists := store.userIDByKey[usernameKey]; exists {
		return User{}, ErrUsernameTaken
	}

	user := User{ID: store.nextID, Username: username, Role: role, CreatedAt: time.Now().UTC()}
	store.nextID++
	store.users[user.ID] = storedIdentity{user: user, usernameKey: usernameKey, passwordHash: passwordHash}
	store.userIDByKey[usernameKey] = user.ID
	return user, nil
}

func (store *IdentityStore) GetUserByUsernameKey(
	ctx context.Context,
	usernameKey string,
) (User, string, error) {
	if err := ctx.Err(); err != nil {
		return User{}, "", err
	}
	store.mu.RLock()
	defer store.mu.RUnlock()
	userID, exists := store.userIDByKey[usernameKey]
	if !exists {
		return User{}, "", ErrUserNotFound
	}
	identity := store.users[userID]
	return identity.user, identity.passwordHash, nil
}

func (store *IdentityStore) UpsertAdmin(
	ctx context.Context,
	username, usernameKey, passwordHash string,
) (User, error) {
	if err := ctx.Err(); err != nil {
		return User{}, err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if userID, exists := store.userIDByKey[usernameKey]; exists {
		identity := store.users[userID]
		if !identity.user.IsAdmin() {
			return User{}, ErrUsernameTaken
		}
		identity.user.Username = username
		identity.passwordHash = passwordHash
		store.users[userID] = identity
		for token, session := range store.sessions {
			if session.userID == userID {
				delete(store.sessions, token)
			}
		}
		return identity.user, nil
	}

	user := User{ID: store.nextID, Username: username, Role: RoleAdmin, CreatedAt: time.Now().UTC()}
	store.nextID++
	store.users[user.ID] = storedIdentity{user: user, usernameKey: usernameKey, passwordHash: passwordHash}
	store.userIDByKey[usernameKey] = user.ID
	return user, nil
}

func (store *IdentityStore) CreateSession(
	ctx context.Context,
	tokenHash string,
	userID int64,
	expiresAt time.Time,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if _, exists := store.users[userID]; !exists {
		return ErrUserNotFound
	}
	if _, exists := store.sessions[tokenHash]; exists {
		return errSessionTokenConflict
	}
	store.sessions[tokenHash] = storedSession{userID: userID, expiresAt: expiresAt}
	return nil
}

func (store *IdentityStore) GetUserBySession(
	ctx context.Context,
	tokenHash string,
	now time.Time,
) (User, error) {
	if err := ctx.Err(); err != nil {
		return User{}, err
	}
	store.mu.RLock()
	defer store.mu.RUnlock()
	session, exists := store.sessions[tokenHash]
	if !exists || !session.expiresAt.After(now) {
		return User{}, ErrUnauthenticated
	}
	identity, exists := store.users[session.userID]
	if !exists {
		return User{}, ErrUnauthenticated
	}
	return identity.user, nil
}

func (store *IdentityStore) DeleteSession(ctx context.Context, tokenHash string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	delete(store.sessions, tokenHash)
	return nil
}

func (store *IdentityStore) ListUsers(ctx context.Context) ([]User, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	store.mu.RLock()
	defer store.mu.RUnlock()
	users := make([]User, 0, len(store.users))
	for _, identity := range store.users {
		users = append(users, identity.user)
	}
	sort.Slice(users, func(i, j int) bool { return users[i].ID < users[j].ID })
	return users, nil
}

func (store *IdentityStore) UpdateProfile(ctx context.Context, userID int64, profile Profile) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	identity, found := store.users[userID]
	if !found {
		return ErrUserNotFound
	}
	identity.user.Profile = profile
	store.users[userID] = identity
	return nil
}
