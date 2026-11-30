package main

import "errors"

var (
	ErrAccountNotFound    = errors.New("account not found")
	ErrAccountExists      = errors.New("account already exists")
	ErrInvalidAmount      = errors.New("invalid amount")
	ErrBalanceLimit       = errors.New("balance limit exceeded")
	ErrInsufficientFunds  = errors.New("insufficient funds")
	ErrSameAccount        = errors.New("cannot transfer to the same account")
	ErrInvalidOwner       = errors.New("invalid account owner")
	ErrUnauthenticated    = errors.New("authentication required")
	ErrForbidden          = errors.New("you are not allowed to perform this action")
	ErrInvalidUsername    = errors.New("username must be 3-32 characters and contain only letters, numbers, underscores, or hyphens")
	ErrInvalidPassword    = errors.New("password must be 12-128 characters")
	ErrUsernameTaken      = errors.New("username is already registered")
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrUserNotFound       = errors.New("user not found")
)
