package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"time"
)

type TransferRecipient struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Profile
	AccountID int `json:"account_id"`
}

func (recipient TransferRecipient) fullName() string {
	return strings.Join(strings.Fields(recipient.FirstName+" "+recipient.MiddleName+" "+recipient.LastName), " ")
}

type TransferReceipt struct {
	Reference  string             `json:"reference"`
	CreatedAt  time.Time          `json:"created_at"`
	Amount     Money              `json:"amount"`
	SourceID   int                `json:"source_id"`
	SourceName string             `json:"source_name"`
	TargetID   int                `json:"target_id"`
	TargetName string             `json:"target_name,omitempty"`
	Recipient  *TransferRecipient `json:"recipient,omitempty"`
}

type TransferResult struct {
	FromAccount Account         `json:"from_account"`
	ToAccount   *Account        `json:"to_account,omitempty"`
	Receipt     TransferReceipt `json:"receipt"`
}

type TransferCommand struct {
	UserID       int64
	Key          string
	FromID       int
	ToID         int
	Amount       Money
	Recipient    *TransferRecipient
	ReviewedName string
}

func (command TransferCommand) signature() string {
	var recipientID int64
	if command.Recipient != nil {
		recipientID = command.Recipient.ID
	}
	return fmt.Sprintf("%d:%d:%d:%d:%s", command.FromID, command.ToID, command.Amount, recipientID, command.ReviewedName)
}

func (command TransferCommand) result(from, to Account, reference string) TransferResult {
	result := TransferResult{
		FromAccount: from,
		Receipt: TransferReceipt{
			Reference: reference, CreatedAt: time.Now().UTC(), Amount: command.Amount,
			SourceID: from.ID, SourceName: from.Owner, TargetID: to.ID, Recipient: command.Recipient,
		},
	}
	if command.Recipient == nil {
		result.ToAccount = &to
		result.Receipt.TargetName = to.Owner
	}
	return result
}

func (command TransferCommand) validateAccounts(from, to Account) error {
	if from.UserID != command.UserID {
		return ErrAccountNotFound
	}
	if command.Recipient == nil {
		if to.UserID != command.UserID {
			return ErrAccountNotFound
		}
	} else if to.UserID != command.Recipient.ID {
		return ErrRecipientChanged
	}
	return nil
}

func (service *AccountService) SubmitTransfer(ctx context.Context, actor User, command TransferCommand) (TransferResult, error) {
	if actor.Role != RoleUser {
		return TransferResult{}, ErrForbidden
	}
	if !validTransferKey(command.Key) {
		return TransferResult{}, ErrInvalidTransferKey
	}
	if command.Amount <= 0 || command.Amount > MaxMoney {
		return TransferResult{}, ErrInvalidAmount
	}
	if command.FromID <= 0 || command.ToID <= 0 {
		return TransferResult{}, ErrAccountNotFound
	}
	if command.FromID == command.ToID {
		return TransferResult{}, ErrSameAccount
	}
	command.UserID = actor.ID
	return service.store.SubmitTransfer(ctx, command)
}

func (service *AccountService) ReceivingAccount(ctx context.Context, actor User) (int, error) {
	if actor.Role != RoleUser {
		return 0, ErrForbidden
	}
	return service.store.FirstAccountIDByUser(ctx, actor.ID)
}

func (service *AccountService) SetReceivingAccount(ctx context.Context, actor User, id int) error {
	if actor.Role != RoleUser {
		return ErrForbidden
	}
	return service.store.SetReceivingAccount(ctx, actor.ID, id)
}

func (service *AccountService) Receipt(ctx context.Context, actor User, reference string) (TransferReceipt, error) {
	if actor.Role != RoleUser {
		return TransferReceipt{}, ErrForbidden
	}
	return service.store.Receipt(ctx, actor.ID, reference)
}

func validTransferKey(key string) bool {
	if len(key) < 16 || len(key) > 80 {
		return false
	}
	for _, character := range key {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_", character) {
			return false
		}
	}
	return true
}

func newTransferReference() string {
	return "TR-" + rand.Text()
}
