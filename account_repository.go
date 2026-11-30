package main

import "context"

type AccountRepository interface {
	Health(ctx context.Context) error
	ListAccounts(ctx context.Context) ([]Account, error)
	ListAccountsByUser(ctx context.Context, userID int64) ([]Account, error)
	GetAccount(ctx context.Context, id int) (Account, error)
	CreateAccount(ctx context.Context, account Account) (Account, error)
	DeleteAccount(ctx context.Context, accountID int) error
	ClaimUnownedAccounts(ctx context.Context, userID int64) error
	Deposit(ctx context.Context, accountID int, amount Money) (Account, error)
	Withdraw(ctx context.Context, accountID int, amount Money) (Account, error)
	Transfer(ctx context.Context, fromAccountID, toAccountID int, amount Money) (Account, Account, error)
}
