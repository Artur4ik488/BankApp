package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresAccountRepository struct {
	pool *pgxpool.Pool
}

var _ AccountRepository = (*PostgresAccountRepository)(nil)

func NewPostgresAccountRepository(
	pool *pgxpool.Pool,
) *PostgresAccountRepository {
	return &PostgresAccountRepository{
		pool: pool,
	}
}

func (repo *PostgresAccountRepository) Health(ctx context.Context) error {
	return repo.pool.Ping(ctx)
}

func (repo *PostgresAccountRepository) CreateAccount(
	ctx context.Context,
	account Account,
) (Account, error) {

	const query = `
		INSERT INTO accounts (owner, balance, user_id)
		VALUES ($1, $2, NULLIF($3, 0))
		RETURNING id, COALESCE(user_id, 0), owner, balance
	`

	row := repo.pool.QueryRow(
		ctx,
		query,
		account.Owner,
		account.Balance,
		account.UserID,
	)

	if err := row.Scan(
		&account.ID,
		&account.UserID,
		&account.Owner,
		&account.Balance,
	); err != nil {
		return Account{}, err
	}

	return account, nil

}

func (repo *PostgresAccountRepository) GetAccount(
	ctx context.Context,
	id int,
) (Account, error) {
	var account Account

	const query = `
		SELECT id, COALESCE(user_id, 0), owner, balance
		FROM accounts
		WHERE id = $1
	`

	err := repo.pool.QueryRow(
		ctx,
		query,
		id,
	).Scan(
		&account.ID,
		&account.UserID,
		&account.Owner,
		&account.Balance,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrAccountNotFound
	}

	if err != nil {
		return Account{}, err
	}

	return account, nil

}

func (repo *PostgresAccountRepository) ListAccounts(
	ctx context.Context,
) ([]Account, error) {
	const query = `
		SELECT id, COALESCE(user_id, 0), owner, balance
		FROM accounts
		ORDER BY id
	`

	rows, err := repo.pool.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	accounts := make([]Account, 0)
	for rows.Next() {
		var account Account
		if err := rows.Scan(&account.ID, &account.UserID, &account.Owner, &account.Balance); err != nil {
			return nil, err
		}
		accounts = append(accounts, account)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}
	return accounts, nil
}

func (repo *PostgresAccountRepository) ListAccountsByUser(
	ctx context.Context,
	userID int64,
) ([]Account, error) {
	const query = `
		SELECT id, user_id, owner, balance
		FROM accounts
		WHERE user_id = $1
		ORDER BY id
	`
	rows, err := repo.pool.Query(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	accounts := make([]Account, 0)
	for rows.Next() {
		var account Account
		if err := rows.Scan(&account.ID, &account.UserID, &account.Owner, &account.Balance); err != nil {
			return nil, err
		}
		accounts = append(accounts, account)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return accounts, nil
}

func (repo *PostgresAccountRepository) FirstAccountIDByUser(ctx context.Context, userID int64) (int, error) {
	return receivingAccountID(ctx, repo.pool, userID)
}

func receivingAccountID(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, userID int64) (int, error) {
	var id int
	err := db.QueryRow(ctx, `
		SELECT id FROM accounts WHERE user_id = $1
		ORDER BY (id = COALESCE((SELECT account_id FROM receiving_accounts WHERE user_id = $1), 0)) DESC, id
		LIMIT 1
	`, userID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrAccountNotFound
	}
	return id, err
}

func (repo *PostgresAccountRepository) SetReceivingAccount(ctx context.Context, userID int64, accountID int) error {
	tx, err := repo.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockReceivingAccount(ctx, tx, userID); err != nil {
		return err
	}
	var ownedID int
	err = tx.QueryRow(ctx, `SELECT id FROM accounts WHERE user_id = $1 AND id = $2 FOR KEY SHARE`, userID, accountID).Scan(&ownedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAccountNotFound
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO receiving_accounts (user_id, account_id) VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET account_id = EXCLUDED.account_id
	`, userID, ownedID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Use the same lock when changing a preference and when confirming a transfer.
func lockReceivingAccount(ctx context.Context, tx pgx.Tx, userID int64) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, userID)
	return err
}

func (repo *PostgresAccountRepository) DeleteAccount(ctx context.Context, accountID int) error {
	tx, err := repo.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	account, err := getAccountForUpdate(ctx, tx, accountID)
	if err != nil {
		return err
	}
	if account.Balance != 0 {
		return ErrAccountHasBalance
	}
	if _, err := tx.Exec(ctx, `DELETE FROM accounts WHERE id = $1`, accountID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (repo *PostgresAccountRepository) Deposit(
	ctx context.Context,
	accountID int,
	amount Money,
) (Account, error) {
	return repo.changeBalance(ctx, accountID, ActivityCredit, amount, func(account *Account) error {
		return account.Deposit(amount)
	})
}

func (repo *PostgresAccountRepository) Withdraw(
	ctx context.Context,
	accountID int,
	amount Money,
) (Account, error) {
	return repo.changeBalance(ctx, accountID, ActivityWithdrawal, amount, func(account *Account) error {
		return account.Withdraw(amount)
	})
}

func (repo *PostgresAccountRepository) changeBalance(
	ctx context.Context,
	accountID int,
	kind ActivityKind,
	amount Money,
	change func(*Account) error,
) (Account, error) {
	tx, err := repo.pool.Begin(ctx)
	if err != nil {
		return Account{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	account, err := getAccountForUpdate(ctx, tx, accountID)
	if err != nil {
		return Account{}, err
	}
	if err := change(&account); err != nil {
		return Account{}, err
	}
	if err := saveAccountBalance(ctx, tx, account); err != nil {
		return Account{}, err
	}
	if err := insertAccountActivity(ctx, tx, account, kind, amount, ""); err != nil {
		return Account{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Account{}, err
	}
	return account, nil
}

func (repo *PostgresAccountRepository) Transfer(
	ctx context.Context,
	fromAccountID, toAccountID int,
	amount Money,
) (Account, Account, error) {
	if fromAccountID == toAccountID {
		return Account{}, Account{}, ErrSameAccount
	}

	tx, err := repo.pool.Begin(ctx)
	if err != nil {
		return Account{}, Account{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	from, to, err := applyPostgresTransfer(ctx, tx, fromAccountID, toAccountID, amount, nil, "")
	if err != nil {
		return Account{}, Account{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Account{}, Account{}, err
	}
	return from, to, nil
}

func applyPostgresTransfer(ctx context.Context, tx pgx.Tx, fromAccountID, toAccountID int, amount Money, command *TransferCommand, reference string) (Account, Account, error) {
	firstID, secondID := fromAccountID, toAccountID
	if firstID > secondID {
		firstID, secondID = secondID, firstID
	}

	firstAccount, err := getAccountForUpdate(ctx, tx, firstID)
	if err != nil {
		return Account{}, Account{}, err
	}
	secondAccount, err := getAccountForUpdate(ctx, tx, secondID)
	if err != nil {
		return Account{}, Account{}, err
	}

	accountFrom, accountTo := firstAccount, secondAccount
	if accountFrom.ID != fromAccountID {
		accountFrom, accountTo = secondAccount, firstAccount
	}
	if command != nil {
		if err := command.validateAccounts(accountFrom, accountTo); err != nil {
			return Account{}, Account{}, err
		}
	}

	if err := accountFrom.Withdraw(amount); err != nil {
		return Account{}, Account{}, err
	}
	if err := accountTo.Deposit(amount); err != nil {
		return Account{}, Account{}, err
	}
	if err := saveAccountBalance(ctx, tx, accountFrom); err != nil {
		return Account{}, Account{}, err
	}
	if err := saveAccountBalance(ctx, tx, accountTo); err != nil {
		return Account{}, Account{}, err
	}
	if err := insertAccountActivity(ctx, tx, accountFrom, ActivitySent, amount, reference); err != nil {
		return Account{}, Account{}, err
	}
	if err := insertAccountActivity(ctx, tx, accountTo, ActivityReceived, amount, ""); err != nil {
		return Account{}, Account{}, err
	}
	return accountFrom, accountTo, nil
}

func (repo *PostgresAccountRepository) SubmitTransfer(ctx context.Context, command TransferCommand) (TransferResult, error) {
	tx, err := repo.pool.Begin(ctx)
	if err != nil {
		return TransferResult{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	reference, signature := newTransferReference(), command.signature()
	reservation, err := tx.Exec(ctx, `
		INSERT INTO transfer_requests (user_id, request_key, signature, reference)
		VALUES ($1, $2, $3, $4) ON CONFLICT (user_id, request_key) DO NOTHING
	`, command.UserID, command.Key, signature, reference)
	if err != nil {
		return TransferResult{}, err
	}
	if reservation.RowsAffected() == 0 {
		var savedSignature string
		var savedResult TransferResult
		err := tx.QueryRow(ctx, `
			SELECT signature, result FROM transfer_requests WHERE user_id = $1 AND request_key = $2
		`, command.UserID, command.Key).Scan(&savedSignature, &savedResult)
		if err != nil {
			return TransferResult{}, err
		}
		if savedSignature != signature {
			return TransferResult{}, ErrTransferKeyUsed
		}
		return savedResult, nil
	}
	if recipient := command.Recipient; recipient != nil {
		if err := lockReceivingAccount(ctx, tx, recipient.ID); err != nil {
			return TransferResult{}, err
		}
		accountID, err := receivingAccountID(ctx, tx, recipient.ID)
		if errors.Is(err, ErrAccountNotFound) || (err == nil && (accountID != command.ToID || recipient.fullName() != command.ReviewedName)) {
			return TransferResult{}, ErrRecipientChanged
		}
		if err != nil {
			return TransferResult{}, err
		}
	}
	from, to, err := applyPostgresTransfer(ctx, tx, command.FromID, command.ToID, command.Amount, &command, reference)
	if err != nil {
		return TransferResult{}, err
	}
	result := command.result(from, to, reference)
	encoded, err := json.Marshal(result)
	if err != nil {
		return TransferResult{}, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE transfer_requests SET result = $1 WHERE user_id = $2 AND request_key = $3
	`, encoded, command.UserID, command.Key); err != nil {
		return TransferResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return TransferResult{}, err
	}
	return result, nil
}

func (repo *PostgresAccountRepository) Receipt(ctx context.Context, userID int64, reference string) (TransferReceipt, error) {
	var receipt TransferReceipt
	err := repo.pool.QueryRow(ctx, `
		SELECT result->'receipt' FROM transfer_requests WHERE user_id = $1 AND reference = $2
	`, userID, reference).Scan(&receipt)
	if errors.Is(err, pgx.ErrNoRows) {
		return TransferReceipt{}, ErrReceiptNotFound
	}
	return receipt, err
}

func (repo *PostgresAccountRepository) ManageAccount(ctx context.Context, action AdminAction) (Account, error) {
	account, err := repo.applyAdminAction(ctx, action)
	if errors.Is(err, ErrAccountNotFound) || errors.Is(err, ErrAccountHasBalance) || errors.Is(err, ErrBalanceLimit) {
		if auditErr := insertAdminAudit(ctx, repo.pool, action.event(account, err)); auditErr != nil {
			slog.Error("failed to record rejected admin action", "account_id", action.AccountID, "action", action.Kind)
		}
	}
	return account, err
}

func (repo *PostgresAccountRepository) applyAdminAction(ctx context.Context, action AdminAction) (Account, error) {
	tx, err := repo.pool.Begin(ctx)
	if err != nil {
		return Account{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	account, err := getAccountForUpdate(ctx, tx, action.AccountID)
	if err != nil {
		return Account{}, err
	}
	if err := action.apply(&account); err != nil {
		return account, err
	}
	switch action.Kind {
	case "credit":
		if err := saveAccountBalance(ctx, tx, account); err != nil {
			return account, err
		}
		if err := insertAccountActivity(ctx, tx, account, ActivityCredit, action.Amount, ""); err != nil {
			return account, err
		}
	case "rename":
		if _, err := tx.Exec(ctx, `UPDATE accounts SET owner = $1 WHERE id = $2`, account.Owner, account.ID); err != nil {
			return account, err
		}
	case "close":
		if _, err := tx.Exec(ctx, `DELETE FROM accounts WHERE id = $1`, account.ID); err != nil {
			return account, err
		}
	}
	if err := insertAdminAudit(ctx, tx, action.event(account, nil)); err != nil {
		return account, err
	}
	return account, tx.Commit(ctx)
}

func insertAdminAudit(ctx context.Context, db interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, event AdminAuditEvent) error {
	_, err := db.Exec(ctx, `
		INSERT INTO admin_audit (actor_id, username, account_id, action, reason, outcome, amount, account_name)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, event.ActorID, event.Username, event.AccountID, event.Action, event.Reason, event.Outcome, event.Amount, event.AccountName)
	return err
}

func (repo *PostgresAccountRepository) ListAdminAudit(ctx context.Context) ([]AdminAuditEvent, error) {
	rows, err := repo.pool.Query(ctx, `
		SELECT actor_id, username, account_id, action, reason, outcome, amount, account_name, created_at
		FROM admin_audit ORDER BY id DESC LIMIT $1
	`, adminAuditLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := make([]AdminAuditEvent, 0)
	for rows.Next() {
		var event AdminAuditEvent
		if err := rows.Scan(&event.ActorID, &event.Username, &event.AccountID, &event.Action, &event.Reason,
			&event.Outcome, &event.Amount, &event.AccountName, &event.CreatedAt); err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

func (repo *PostgresAccountRepository) ListActivity(ctx context.Context, userID int64) ([]AccountActivity, error) {
	rows, err := repo.pool.Query(ctx, `
		SELECT account_id, account_name, kind, amount, created_at, receipt_reference
		FROM account_activity WHERE user_id = $1 ORDER BY id DESC LIMIT $2
	`, userID, activityLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	activity := make([]AccountActivity, 0)
	for rows.Next() {
		var entry AccountActivity
		if err := rows.Scan(&entry.AccountID, &entry.AccountName, &entry.Kind, &entry.Amount, &entry.CreatedAt, &entry.Reference); err != nil {
			return nil, err
		}
		activity = append(activity, entry)
	}
	return activity, rows.Err()
}

func insertAccountActivity(ctx context.Context, tx pgx.Tx, account Account, kind ActivityKind, amount Money, reference string) error {
	if account.UserID == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO account_activity (user_id, account_id, account_name, kind, amount, receipt_reference)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, account.UserID, account.ID, account.Owner, kind, amount, reference)
	return err
}

func getAccountForUpdate(ctx context.Context, tx pgx.Tx, accountID int) (Account, error) {
	var account Account
	const query = `
		SELECT id, COALESCE(user_id, 0), owner, balance
		FROM accounts
		WHERE id = $1
		FOR UPDATE
	`
	err := tx.QueryRow(ctx, query, accountID).Scan(
		&account.ID,
		&account.UserID,
		&account.Owner,
		&account.Balance,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrAccountNotFound
	}
	if err != nil {
		return Account{}, err
	}
	return account, nil
}

func saveAccountBalance(ctx context.Context, tx pgx.Tx, account Account) error {
	const query = `
		UPDATE accounts
		SET balance = $1
		WHERE id = $2
	`
	result, err := tx.Exec(
		ctx,
		query,
		account.Balance,
		account.ID,
	)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrAccountNotFound
	}
	return nil
}
