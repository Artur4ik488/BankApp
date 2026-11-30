package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestPasswordHashRoundTripUsesRandomSalt(t *testing.T) {
	password := "correct-horse-battery"
	first, err := hashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	second, err := hashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("expected the same password to receive different salts")
	}
	if strings.Contains(first, password) {
		t.Fatal("password hash contains the original password")
	}
	if !verifyPassword(first, password) {
		t.Fatal("correct password did not verify")
	}
	if verifyPassword(first, "wrong-password-value") {
		t.Fatal("incorrect password verified")
	}
}

func TestAuthServiceRegistersAndAuthenticatesSession(t *testing.T) {
	service := NewAuthService(NewIdentityStore())
	user, token, err := service.Register(context.Background(), "Arthur", "correct-horse-battery")
	if err != nil {
		t.Fatal(err)
	}
	if user.Role != RoleUser || token == "" {
		t.Fatalf("unexpected registration result: user=%+v token_present=%t", user, token != "")
	}
	authenticated, err := service.Authenticate(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}
	if authenticated.ID != user.ID {
		t.Fatalf("authenticated user %d, want %d", authenticated.ID, user.ID)
	}
	if err := service.Logout(context.Background(), token); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Authenticate(context.Background(), token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("logged-out session: expected ErrUnauthenticated, got %v", err)
	}
}

func TestAuthServiceRejectsExpiredSession(t *testing.T) {
	store := NewIdentityStore()
	user, err := store.CreateUser(context.Background(), "Arthur", "arthur", dummyPasswordHash, RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession(context.Background(), tokenDigest("expired"), user.ID, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	service := NewAuthService(store)
	if _, err := service.Authenticate(context.Background(), "expired"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expected ErrUnauthenticated, got %v", err)
	}
}

func TestAuthServiceValidatesRegistration(t *testing.T) {
	service := NewAuthService(NewIdentityStore())
	tests := []struct {
		username string
		password string
		want     error
	}{
		{username: "a", password: "correct-horse-battery", want: ErrInvalidUsername},
		{username: "not allowed", password: "correct-horse-battery", want: ErrInvalidUsername},
		{username: "arthur", password: "short", want: ErrInvalidPassword},
	}
	for _, test := range tests {
		if _, _, err := service.Register(context.Background(), test.username, test.password); !errors.Is(err, test.want) {
			t.Fatalf("Register(%q): expected %v, got %v", test.username, test.want, err)
		}
	}
}
