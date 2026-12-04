package main

import "time"

type Money int64

// MaxMoney stays below JavaScript's largest exactly representable integer so
// balances can travel through the JSON API without losing cents.
const MaxMoney Money = 9_000_000_000_000_000

type Account struct {
	ID      int    `json:"id"`
	UserID  int64  `json:"user_id"`
	Owner   string `json:"owner"`
	Balance Money  `json:"balance"`
}

type ActivityKind string

const (
	ActivityCredit     ActivityKind = "credit"
	ActivityWithdrawal ActivityKind = "withdrawal"
	ActivitySent       ActivityKind = "sent"
	ActivityReceived   ActivityKind = "received"
)

type AccountActivity struct {
	AccountID   int          `json:"account_id"`
	AccountName string       `json:"account_name"`
	Kind        ActivityKind `json:"kind"`
	Amount      Money        `json:"amount"`
	CreatedAt   time.Time    `json:"created_at"`
	Reference   string       `json:"reference,omitempty"`
}

const activityLimit = 50

func (account *Account) Deposit(amount Money) error {
	if amount <= 0 {
		return ErrInvalidAmount
	}
	if account.Balance < 0 || amount > MaxMoney || account.Balance > MaxMoney-amount {
		return ErrBalanceLimit
	}
	account.Balance += amount
	return nil
}

func (account *Account) Withdraw(amount Money) error {
	if amount <= 0 {
		return ErrInvalidAmount
	}
	if amount > account.Balance {
		return ErrInsufficientFunds
	}
	account.Balance -= amount
	return nil
}
