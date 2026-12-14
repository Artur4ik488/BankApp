package main

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestPostgresRegistrationRollsBackWhenSessionInsertFails(t *testing.T) {
	repo := NewPostgresIdentityRepository(newPostgresIntegrationRepository(t).pool)
	ctx := context.Background()
	token := tokenDigest("registration-fixture-token")
	now := time.Now()
	expiresAt := now.Add(time.Hour)
	created, err := repo.RegisterUser(ctx, "One", "one", dummyPasswordHash, token, expiresAt)
	if err != nil {
		t.Fatal(err)
	}
	_, err = repo.RegisterUser(ctx, "Two", "two", dummyPasswordHash, token, expiresAt)
	if !errors.Is(err, errSessionTokenConflict) {
		t.Fatalf("expected session conflict, got %v", err)
	}
	if _, _, err := repo.GetUserByUsernameKey(ctx, "two"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("expected user creation to roll back, got %v", err)
	}
	if user, err := repo.GetUserBySession(ctx, token, now); err != nil || user.ID != created.ID {
		t.Fatalf("original session was affected: user=%+v error=%v", user, err)
	}
}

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
	if _, _, err := auth.Register(ctx, "ARTHUR", "another-correct-password"); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("case-insensitive duplicate: %v", err)
	}
	otherUser, err = auth.UpdateProfile(ctx, otherUser, Profile{FirstName: "Daniel", LastName: "Example"})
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
	if _, err := accounts.WithdrawFor(ctx, otherUser, account.ID, 100); !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("other user withdrawal: expected ErrAccountNotFound, got %v", err)
	}

	admin, err := auth.BootstrapAdmin(ctx, "admin", "preview-admin-password")
	if err != nil {
		t.Fatal(err)
	}
	defaultDestination, err := accounts.CreateAccountForUser(ctx, otherUser.ID, "Original account")
	if err != nil {
		t.Fatal(err)
	}
	destination, err := accounts.CreateAccountForUser(ctx, otherUser.ID, "Receiving account")
	if err != nil {
		t.Fatal(err)
	}
	if err := accounts.SetReceivingAccount(ctx, otherUser, destination.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.ManageAccount(ctx, admin, AdminAction{Kind: "credit", AccountID: account.ID, Amount: 300, Reason: "Fund test account"}); err != nil {
		t.Fatal(err)
	}
	command := TransferCommand{Key: "transfer-race-test", FromID: account.ID, ToID: destination.ID, Amount: 125,
		Recipient:    &TransferRecipient{ID: otherUser.ID, Username: otherUser.Username, Profile: otherUser.Profile, AccountID: destination.ID},
		ReviewedName: "Daniel Example",
	}
	const workers = 12
	results := make(chan TransferResult, workers)
	failures := make(chan error, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := accounts.SubmitTransfer(ctx, owner, command)
			results <- result
			failures <- err
		}()
	}
	wg.Wait()
	close(results)
	close(failures)
	assertNoOperationErrors(t, failures)
	var receipt TransferReceipt
	for result := range results {
		if receipt.Reference == "" {
			receipt = result.Receipt
		}
		if result.Receipt.Reference != receipt.Reference || result.FromAccount.Balance != 175 || result.ToAccount != nil {
			t.Fatalf("unexpected receipt/replay result: %+v", result)
		}
	}
	assertIntegrationBalances(t, accountRepository, map[int]Money{account.ID: 175, destination.ID: 125, defaultDestination.ID: 0})

	overdrawn := command
	overdrawn.Amount, overdrawn.Key = 176, "overdrawn-transfer-key"
	if _, err := accounts.SubmitTransfer(ctx, owner, overdrawn); !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("overdrawn transfer: %v", err)
	}
	if err := accounts.SetReceivingAccount(ctx, otherUser, defaultDestination.ID); err != nil {
		t.Fatal(err)
	}
	if result, err := accounts.SubmitTransfer(ctx, owner, command); err != nil || result.Receipt.Reference != receipt.Reference {
		t.Fatalf("replay after receiving preference changed: %+v, %v", result, err)
	}
	stale := command
	stale.Key = "stale-recipient-test"
	if _, err := accounts.SubmitTransfer(ctx, owner, stale); !errors.Is(err, ErrRecipientChanged) {
		t.Fatalf("transfer after receiving destination changed: %v", err)
	}
	received, err := accounts.ListActivity(ctx, otherUser)
	if err != nil || len(received) != 1 || received[0].Kind != ActivityReceived || received[0].Amount != 125 {
		t.Fatalf("recipient activity: %+v, error: %v", received, err)
	}
	closeAccount := AdminAction{Kind: "close", AccountID: account.ID, ConfirmID: account.ID, Reason: "Customer requested closure"}
	if _, err := accounts.ManageAccount(ctx, admin, closeAccount); !errors.Is(err, ErrAccountHasBalance) {
		t.Fatalf("closing funded account: %v", err)
	}
	if _, err := accounts.WithdrawFor(ctx, owner, account.ID, 175); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.BootstrapAdmin(ctx, "Arthur", "another-admin-password"); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("bootstrap over standard user: %v", err)
	}
	_, adminToken, err := auth.Login(ctx, "admin", "preview-admin-password")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := auth.BootstrapAdmin(ctx, "admin", "changed-admin-password"); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.Authenticate(ctx, adminToken); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("old admin session after password change: %v", err)
	}
	if _, err := accounts.ManageAccount(ctx, admin, closeAccount); err != nil {
		t.Fatalf("admin delete: %v", err)
	}
	if _, err := accountRepository.GetAccount(ctx, account.ID); !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("deleted account: expected ErrAccountNotFound, got %v", err)
	}
	history, err := NewAccountService(NewPostgresAccountRepository(accountRepository.pool)).ListActivity(ctx, owner)
	if err != nil || len(history) != 3 || history[1].Kind != ActivitySent || history[1].Reference != receipt.Reference {
		t.Fatalf("history after account closure: %+v, error: %v", history, err)
	}
	if saved, err := accounts.Receipt(ctx, owner, receipt.Reference); err != nil || saved.Reference != receipt.Reference {
		t.Fatalf("stored receipt: %+v, %v", saved, err)
	}
	audit, err := accounts.ListAdminAudit(ctx, admin)
	if err != nil || len(audit) != 3 || audit[0].Outcome != "applied" ||
		audit[1].Outcome != "account_has_balance" || audit[2].Action != "credit" {
		t.Fatalf("unexpected admin audit: %+v, error: %v", audit, err)
	}
}
