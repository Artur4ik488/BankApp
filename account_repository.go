package main

import "context"

type AccountRepository interface {
	Health(ctx context.Context) error
	ListAccounts(ctx context.Context) ([]Account, error)
	ListAccountsByUser(ctx context.Context, userID int64) ([]Account, error)
	FirstAccountIDByUser(ctx context.Context, userID int64) (int, error)
	SetReceivingAccount(ctx context.Context, userID int64, accountID int) error
	SubmitTransfer(ctx context.Context, command TransferCommand) (TransferResult, error)
	Receipt(ctx context.Context, userID int64, reference string) (TransferReceipt, error)
	ManageAccount(ctx context.Context, action AdminAction) (Account, error)
	ListAdminAudit(ctx context.Context) ([]AdminAuditEvent, error)
	GetAccount(ctx context.Context, id int) (Account, error)
	CreateAccount(ctx context.Context, account Account) (Account, error)
	DeleteAccount(ctx context.Context, accountID int) error
	ListActivity(ctx context.Context, userID int64) ([]AccountActivity, error)
	Deposit(ctx context.Context, accountID int, amount Money) (Account, error)
	Withdraw(ctx context.Context, accountID int, amount Money) (Account, error)
	Transfer(ctx context.Context, fromAccountID, toAccountID int, amount Money) (Account, Account, error)
}
