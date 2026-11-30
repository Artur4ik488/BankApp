package main

import (
	"context"
	"errors"
	"testing"
)

func TestAccountServiceEnforcesOwnershipAndAdminDeletion(t *testing.T) {
	ctx := context.Background()
	store := NewAccountStore()
	service := NewAccountService(store)
	owner := User{ID: 1, Username: "arthur", Role: RoleUser}
	otherUser := User{ID: 2, Username: "daniel", Role: RoleUser}
	admin := User{ID: 3, Username: "admin", Role: RoleAdmin}

	account, err := service.CreateAccountForUser(ctx, owner.ID, "Private")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.DepositFor(ctx, otherUser, account.ID, 100); !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("other user deposit: expected ErrAccountNotFound, got %v", err)
	}
	stored, err := store.GetAccount(ctx, account.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Balance != 0 {
		t.Fatalf("unauthorized deposit changed balance to %d", stored.Balance)
	}
	if err := service.DeleteAccount(ctx, owner, account.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("user delete: expected ErrForbidden, got %v", err)
	}
	if _, err := service.DepositFor(ctx, admin, account.ID, 100); err != nil {
		t.Fatalf("admin deposit failed: %v", err)
	}
	if err := service.DeleteAccount(ctx, admin, account.ID); err != nil {
		t.Fatalf("admin delete failed: %v", err)
	}
	if _, err := store.GetAccount(ctx, account.ID); !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("deleted account: expected ErrAccountNotFound, got %v", err)
	}
}
