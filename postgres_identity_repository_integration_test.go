package main

import (
	"context"
	"errors"
	"testing"
)

func TestPostgresIdentityOwnershipAndAdminDeletion(t *testing.T) {
	accountRepository := newPostgresIntegrationRepository(t)
	identityRepository := NewPostgresIdentityRepository(accountRepository.pool)
	auth := NewAuthService(identityRepository)
	accounts := NewAccountService(accountRepository)
	ctx := context.Background()

	owner, token, err := auth.Register(ctx, "Arthur", "correct-horse-battery")
	if err != nil {
		t.Fatal(err)
	}
	otherUser, _, err := auth.Register(ctx, "Daniel", "another-correct-password")
	if err != nil {
		t.Fatal(err)
	}
	if authenticated, err := auth.Authenticate(ctx, token); err != nil || authenticated.ID != owner.ID {
		t.Fatalf("authenticate: user=%+v error=%v", authenticated, err)
	}

	account, err := accounts.CreateAccountForUser(ctx, owner.ID, "Owned account")
	if err != nil {
		t.Fatal(err)
	}
	visible, err := accounts.ListAccountsFor(ctx, otherUser)
	if err != nil {
		t.Fatal(err)
	}
	if len(visible) != 0 {
		t.Fatalf("other user can see accounts: %+v", visible)
	}
	if _, err := accounts.DepositFor(ctx, otherUser, account.ID, 100); !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("other user deposit: expected ErrAccountNotFound, got %v", err)
	}

	admin, err := auth.BootstrapAdmin(ctx, "admin", "preview-admin-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := accounts.DeleteAccount(ctx, admin, account.ID); err != nil {
		t.Fatalf("admin delete: %v", err)
	}
	if _, err := accountRepository.GetAccount(ctx, account.ID); !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("deleted account: expected ErrAccountNotFound, got %v", err)
	}
}
