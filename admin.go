package main

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type AdminAction struct {
	Actor     User
	AccountID int
	Kind      string
	Reason    string
	Amount    Money
	Name      string
	ConfirmID int
}

type AdminAuditEvent struct {
	ActorID     int64     `json:"actor_id"`
	Username    string    `json:"username"`
	AccountID   int       `json:"account_id"`
	Action      string    `json:"action"`
	Reason      string    `json:"reason"`
	Outcome     string    `json:"outcome"`
	Amount      Money     `json:"amount"`
	AccountName string    `json:"account_name"`
	CreatedAt   time.Time `json:"created_at"`
}

const adminAuditLimit = 100

func (service *AccountService) ManageAccount(ctx context.Context, actor User, action AdminAction) (Account, error) {
	if !actor.IsAdmin() {
		return Account{}, ErrForbidden
	}
	action.Actor = actor
	action.Reason = strings.TrimSpace(action.Reason)
	if length := utf8.RuneCountInString(action.Reason); length < 5 || length > 240 ||
		strings.IndexFunc(action.Reason, unicode.IsControl) >= 0 {
		return Account{}, ErrInvalidReason
	}
	switch action.Kind {
	case "credit":
		if action.Amount <= 0 || action.Amount > MaxMoney {
			return Account{}, ErrInvalidAmount
		}
	case "rename":
		action.Amount = 0
		var err error
		action.Name, err = validateAccountName(action.Name)
		if err != nil {
			return Account{}, err
		}
	case "close":
		action.Amount = 0
		if action.ConfirmID != action.AccountID {
			return Account{}, ErrConfirmAccountID
		}
	default:
		return Account{}, ErrForbidden
	}
	return service.store.ManageAccount(ctx, action)
}

func (service *AccountService) ListAdminAudit(ctx context.Context, actor User) ([]AdminAuditEvent, error) {
	if !actor.IsAdmin() {
		return nil, ErrForbidden
	}
	return service.store.ListAdminAudit(ctx)
}

func (action AdminAction) apply(account *Account) error {
	switch action.Kind {
	case "credit":
		return account.Deposit(action.Amount)
	case "rename":
		account.Owner = action.Name
	case "close":
		if account.Balance != 0 {
			return ErrAccountHasBalance
		}
	}
	return nil
}

func (action AdminAction) event(account Account, err error) AdminAuditEvent {
	outcome := "applied"
	switch {
	case errors.Is(err, ErrAccountNotFound):
		outcome = "account_not_found"
	case errors.Is(err, ErrAccountHasBalance):
		outcome = "account_has_balance"
	case errors.Is(err, ErrBalanceLimit):
		outcome = "balance_limit"
	case err != nil:
		outcome = "storage_error"
	}
	return AdminAuditEvent{
		ActorID: action.Actor.ID, Username: action.Actor.Username, AccountID: action.AccountID,
		Action: action.Kind, Reason: action.Reason, Outcome: outcome, Amount: action.Amount,
		AccountName: account.Owner, CreatedAt: time.Now().UTC(),
	}
}
