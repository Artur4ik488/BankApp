package main

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

type AccountService struct {
	store AccountRepository
}

const MaxOwnerLength = 80

func NewAccountService(store AccountRepository) *AccountService {
	return &AccountService{
		store: store,
	}
}

func (service *AccountService) CreateAccount(
	ctx context.Context,
	owner string,
) (Account, error) {
	return service.CreateAccountForUser(ctx, 0, owner)
}

func (service *AccountService) CreateAccountForUser(
	ctx context.Context,
	userID int64,
	owner string,
) (Account, error) {
	owner, err := validateAccountName(owner)
	if err != nil {
		return Account{}, err
	}

	account := Account{
		UserID:  userID,
		Owner:   owner,
		Balance: 0,
	}

	return service.store.CreateAccount(ctx, account)
}

func validateAccountName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > MaxOwnerLength || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", ErrInvalidOwner
	}
	return name, nil
}
func (service *AccountService) CreateCustomerAccount(ctx context.Context, actor User, name string) (Account, error) {
	if actor.Role != RoleUser {
		return Account{}, ErrForbidden
	}
	return service.CreateAccountForUser(ctx, actor.ID, name)
}

func (service *AccountService) Health(ctx context.Context) error {
	return service.store.Health(ctx)
}

func (service *AccountService) ListAccounts(ctx context.Context) ([]Account, error) {
	return service.store.ListAccounts(ctx)
}

func (service *AccountService) ListAccountsFor(ctx context.Context, actor User) ([]Account, error) {
	if actor.Role != RoleUser {
		return nil, ErrForbidden
	}
	return service.store.ListAccountsByUser(ctx, actor.ID)
}

func (service *AccountService) ListManagedAccounts(ctx context.Context, actor User) ([]Account, error) {
	if !actor.IsAdmin() {
		return nil, ErrForbidden
	}
	return service.store.ListAccounts(ctx)
}

func (service *AccountService) ListActivity(ctx context.Context, actor User) ([]AccountActivity, error) {
	if actor.Role != RoleUser {
		return nil, ErrForbidden
	}
	return service.store.ListActivity(ctx, actor.ID)
}

func (service *AccountService) GetAccount(
	ctx context.Context,
	accountID int,
) (Account, error) {
	return service.store.GetAccount(ctx, accountID)
}

func (service *AccountService) GetAccountFor(
	ctx context.Context,
	actor User,
	accountID int,
) (Account, error) {
	if actor.Role != RoleUser {
		return Account{}, ErrForbidden
	}
	account, err := service.store.GetAccount(ctx, accountID)
	if err != nil {
		return Account{}, err
	}
	if account.UserID != actor.ID {
		return Account{}, ErrAccountNotFound
	}
	return account, nil
}

func (service *AccountService) Deposit(
	ctx context.Context,
	accountID int,
	amount Money,
) (Account, error) {
	if amount <= 0 {
		return Account{}, ErrInvalidAmount
	}
	return service.store.Deposit(ctx, accountID, amount)
}

func (service *AccountService) CreditFor(
	ctx context.Context,
	actor User,
	accountID int,
	amount Money,
) (Account, error) {
	if !actor.IsAdmin() {
		return Account{}, ErrForbidden
	}
	return service.Deposit(ctx, accountID, amount)
}

func (service *AccountService) Withdraw(
	ctx context.Context,
	accountID int,
	amount Money,
) (Account, error) {
	if amount <= 0 {
		return Account{}, ErrInvalidAmount
	}
	return service.store.Withdraw(ctx, accountID, amount)
}

func (service *AccountService) WithdrawFor(
	ctx context.Context,
	actor User,
	accountID int,
	amount Money,
) (Account, error) {
	if _, err := service.GetAccountFor(ctx, actor, accountID); err != nil {
		return Account{}, err
	}
	return service.Withdraw(ctx, accountID, amount)
}

func (service *AccountService) Transfer(
	ctx context.Context,
	fromAccountID, toAccountID int,
	amount Money,
) (Account, Account, error) {
	if fromAccountID == toAccountID {
		return Account{}, Account{}, ErrSameAccount
	}
	if amount <= 0 {
		return Account{}, Account{}, ErrInvalidAmount
	}
	return service.store.Transfer(ctx, fromAccountID, toAccountID, amount)
}

func (service *AccountService) TransferFor(
	ctx context.Context,
	actor User,
	fromAccountID, toAccountID int,
	amount Money,
) (Account, Account, error) {
	if _, err := service.GetAccountFor(ctx, actor, fromAccountID); err != nil {
		return Account{}, Account{}, err
	}
	if _, err := service.GetAccountFor(ctx, actor, toAccountID); err != nil {
		return Account{}, Account{}, err
	}
	return service.Transfer(ctx, fromAccountID, toAccountID, amount)
}

func (service *AccountService) DeleteAccount(
	ctx context.Context,
	actor User,
	accountID int,
) error {
	if !actor.IsAdmin() {
		return ErrForbidden
	}
	return service.store.DeleteAccount(ctx, accountID)
}

func (service *AccountService) RecipientAccountID(ctx context.Context, actor, recipient User) (int, error) {
	if actor.Role != RoleUser {
		return 0, ErrForbidden
	}
	if recipient.Role != RoleUser {
		return 0, ErrRecipientNotFound
	}
	if actor.ID == recipient.ID {
		return 0, ErrSelfRecipient
	}
	id, err := service.store.FirstAccountIDByUser(ctx, recipient.ID)
	if errors.Is(err, ErrAccountNotFound) {
		return 0, ErrRecipientNotFound
	}
	return id, err
}

func (service *AccountService) SendToRecipient(
	ctx context.Context,
	actor, recipient User,
	fromAccountID int,
	amount Money,
) (Account, error) {
	if amount <= 0 {
		return Account{}, ErrInvalidAmount
	}
	if _, err := service.GetAccountFor(ctx, actor, fromAccountID); err != nil {
		return Account{}, err
	}
	toAccountID, err := service.RecipientAccountID(ctx, actor, recipient)
	if err != nil {
		return Account{}, err
	}
	updated, _, err := service.Transfer(ctx, fromAccountID, toAccountID, amount)
	return updated, err
}
