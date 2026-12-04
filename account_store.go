package main

import (
	"context"
	"sort"
	"sync"
	"time"
)

type AccountStore struct {
	mu        sync.RWMutex
	accounts  map[int]Account
	activity  map[int64][]AccountActivity
	receiving map[int64]int
	transfers map[transferStoreKey]storedTransfer
	receipts  map[transferStoreKey]TransferReceipt
	audit     []AdminAuditEvent
	nextID    int
}

type transferStoreKey struct {
	userID int64
	value  string
}

type storedTransfer struct {
	signature string
	result    TransferResult
}

var _ AccountRepository = (*AccountStore)(nil)

func NewAccountStore() *AccountStore {
	accountStore := make(map[int]Account)
	return &AccountStore{
		accounts:  accountStore,
		activity:  make(map[int64][]AccountActivity),
		receiving: make(map[int64]int),
		transfers: make(map[transferStoreKey]storedTransfer),
		receipts:  make(map[transferStoreKey]TransferReceipt),
		nextID:    1,
	}
}

func (store *AccountStore) Health(ctx context.Context) error {
	return ctx.Err()
}

func (store *AccountStore) CreateAccount(
	ctx context.Context,
	account Account,
) (Account, error) {
	if err := ctx.Err(); err != nil {
		return Account{}, err
	}
	store.mu.Lock()
	defer store.mu.Unlock()

	account.ID = store.nextID
	if err := store.addAccount(account); err != nil {
		return Account{}, err
	}
	return account, nil
}

func (store *AccountStore) AddAccount(
	ctx context.Context,
	account Account,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.addAccount(account)
}

func (store *AccountStore) addAccount(account Account) error {
	_, ok := store.accounts[account.ID]
	if ok {
		return ErrAccountExists
	}
	store.accounts[account.ID] = account

	if account.ID >= store.nextID {
		store.nextID = account.ID + 1
	}
	return nil
}
func (store *AccountStore) GetAccount(
	ctx context.Context,
	id int,
) (Account, error) {
	if err := ctx.Err(); err != nil {
		return Account{}, err
	}
	store.mu.RLock()
	defer store.mu.RUnlock()

	value, ok := store.accounts[id]

	if !ok {
		return Account{}, ErrAccountNotFound
	}
	return value, nil
}

func (store *AccountStore) ListAccounts(ctx context.Context) ([]Account, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	store.mu.RLock()
	defer store.mu.RUnlock()

	accounts := make([]Account, 0, len(store.accounts))
	for _, account := range store.accounts {
		accounts = append(accounts, account)
	}
	sort.Slice(accounts, func(i, j int) bool {
		return accounts[i].ID < accounts[j].ID
	})
	return accounts, nil
}

func (store *AccountStore) ListAccountsByUser(ctx context.Context, userID int64) ([]Account, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	store.mu.RLock()
	defer store.mu.RUnlock()

	accounts := make([]Account, 0)
	for _, account := range store.accounts {
		if account.UserID == userID {
			accounts = append(accounts, account)
		}
	}
	sort.Slice(accounts, func(i, j int) bool {
		return accounts[i].ID < accounts[j].ID
	})
	return accounts, nil
}

func (store *AccountStore) FirstAccountIDByUser(ctx context.Context, userID int64) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	store.mu.RLock()
	defer store.mu.RUnlock()
	return store.receivingAccountID(userID)
}

func (store *AccountStore) receivingAccountID(userID int64) (int, error) {
	if accountID := store.receiving[userID]; accountID != 0 {
		return accountID, nil
	}
	var firstID int
	for _, account := range store.accounts {
		if account.UserID == userID && (firstID == 0 || account.ID < firstID) {
			firstID = account.ID
		}
	}
	if firstID == 0 {
		return 0, ErrAccountNotFound
	}
	return firstID, nil
}

func (store *AccountStore) SetReceivingAccount(ctx context.Context, userID int64, accountID int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	account, ok := store.accounts[accountID]
	if !ok || account.UserID != userID {
		return ErrAccountNotFound
	}
	store.receiving[userID] = accountID
	return nil
}

func (store *AccountStore) DeleteAccount(ctx context.Context, accountID int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	account, ok := store.accounts[accountID]
	if !ok {
		return ErrAccountNotFound
	}
	if account.Balance != 0 {
		return ErrAccountHasBalance
	}
	store.closeAccount(account)
	return nil
}

func (store *AccountStore) closeAccount(account Account) {
	delete(store.accounts, account.ID)
	if store.receiving[account.UserID] == account.ID {
		delete(store.receiving, account.UserID)
	}
}

func (store *AccountStore) ListActivity(ctx context.Context, userID int64) ([]AccountActivity, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	store.mu.RLock()
	defer store.mu.RUnlock()
	entries := store.activity[userID]
	recent := make([]AccountActivity, len(entries))
	for i, entry := range entries {
		recent[len(recent)-1-i] = entry
	}
	return recent, nil
}

// recordActivity runs under the same lock as the balance change.
func (store *AccountStore) recordActivity(account Account, kind ActivityKind, amount Money, reference string) {
	if account.UserID == 0 {
		return
	}
	entries := store.activity[account.UserID]
	if len(entries) == activityLimit {
		copy(entries, entries[1:])
		entries = entries[:activityLimit-1]
	}
	store.activity[account.UserID] = append(entries, AccountActivity{
		AccountID: account.ID, AccountName: account.Owner, Kind: kind, Amount: amount, CreatedAt: time.Now().UTC(), Reference: reference,
	})
}

func (store *AccountStore) Deposit(
	ctx context.Context,
	accountID int,
	amount Money,
) (Account, error) {
	if err := ctx.Err(); err != nil {
		return Account{}, err
	}
	store.mu.Lock()
	defer store.mu.Unlock()

	account, ok := store.accounts[accountID]
	if !ok {
		return Account{}, ErrAccountNotFound
	}
	if err := account.Deposit(amount); err != nil {
		return Account{}, err
	}
	store.accounts[accountID] = account
	store.recordActivity(account, ActivityCredit, amount, "")
	return account, nil
}

func (store *AccountStore) Withdraw(
	ctx context.Context,
	accountID int,
	amount Money,
) (Account, error) {
	if err := ctx.Err(); err != nil {
		return Account{}, err
	}
	store.mu.Lock()
	defer store.mu.Unlock()

	account, ok := store.accounts[accountID]
	if !ok {
		return Account{}, ErrAccountNotFound
	}
	if err := account.Withdraw(amount); err != nil {
		return Account{}, err
	}
	store.accounts[accountID] = account
	store.recordActivity(account, ActivityWithdrawal, amount, "")
	return account, nil
}

func (store *AccountStore) Transfer(
	ctx context.Context,
	fromAccountID, toAccountID int,
	amount Money,
) (Account, Account, error) {
	if err := ctx.Err(); err != nil {
		return Account{}, Account{}, err
	}
	if fromAccountID == toAccountID {
		return Account{}, Account{}, ErrSameAccount
	}

	store.mu.Lock()
	defer store.mu.Unlock()
	return store.applyTransfer(fromAccountID, toAccountID, amount, nil, "")
}

func (store *AccountStore) applyTransfer(fromAccountID, toAccountID int, amount Money, command *TransferCommand, reference string) (Account, Account, error) {
	accountFrom, ok := store.accounts[fromAccountID]
	if !ok {
		return Account{}, Account{}, ErrAccountNotFound
	}
	accountTo, ok := store.accounts[toAccountID]
	if !ok {
		return Account{}, Account{}, ErrAccountNotFound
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

	store.accounts[fromAccountID] = accountFrom
	store.accounts[toAccountID] = accountTo
	store.recordActivity(accountFrom, ActivitySent, amount, reference)
	store.recordActivity(accountTo, ActivityReceived, amount, "")
	return accountFrom, accountTo, nil
}

func (store *AccountStore) SubmitTransfer(ctx context.Context, command TransferCommand) (TransferResult, error) {
	if err := ctx.Err(); err != nil {
		return TransferResult{}, err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	key := transferStoreKey{userID: command.UserID, value: command.Key}
	signature := command.signature()
	if previous, found := store.transfers[key]; found {
		if previous.signature != signature {
			return TransferResult{}, ErrTransferKeyUsed
		}
		return previous.result, nil
	}
	if recipient := command.Recipient; recipient != nil {
		accountID, err := store.receivingAccountID(recipient.ID)
		if err != nil || accountID != command.ToID || recipient.fullName() != command.ReviewedName {
			return TransferResult{}, ErrRecipientChanged
		}
	}
	reference := newTransferReference()
	from, to, err := store.applyTransfer(command.FromID, command.ToID, command.Amount, &command, reference)
	if err != nil {
		return TransferResult{}, err
	}
	result := command.result(from, to, reference)
	store.transfers[key] = storedTransfer{signature, result}
	store.receipts[transferStoreKey{userID: command.UserID, value: reference}] = result.Receipt
	return result, nil
}

func (store *AccountStore) Receipt(ctx context.Context, userID int64, reference string) (TransferReceipt, error) {
	if err := ctx.Err(); err != nil {
		return TransferReceipt{}, err
	}
	store.mu.RLock()
	defer store.mu.RUnlock()
	receipt, ok := store.receipts[transferStoreKey{userID: userID, value: reference}]
	if !ok {
		return TransferReceipt{}, ErrReceiptNotFound
	}
	return receipt, nil
}

func (store *AccountStore) ManageAccount(ctx context.Context, action AdminAction) (Account, error) {
	if err := ctx.Err(); err != nil {
		return Account{}, err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	account, found := store.accounts[action.AccountID]
	var err error
	if !found {
		err = ErrAccountNotFound
	} else {
		err = action.apply(&account)
	}
	if err == nil {
		if action.Kind == "close" {
			store.closeAccount(account)
		} else {
			store.accounts[account.ID] = account
		}
		if action.Kind == "credit" {
			store.recordActivity(account, ActivityCredit, action.Amount, "")
		}
	}
	store.audit = append(store.audit, action.event(account, err))
	return account, err
}

func (store *AccountStore) ListAdminAudit(ctx context.Context) ([]AdminAuditEvent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	store.mu.RLock()
	defer store.mu.RUnlock()
	result := make([]AdminAuditEvent, min(len(store.audit), adminAuditLimit))
	for i := range result {
		result[i] = store.audit[len(store.audit)-1-i]
	}
	return result, nil
}
