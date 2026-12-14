package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

//go:embed web/*
var webFiles embed.FS

type API struct {
	accounts *AccountService
	auth     *AuthService
	logs     operationalLog
}

const sessionCookieName = "bankapp_session"

type authenticatedUserContextKey struct{}

func NewHTTPHandler(accounts *AccountService, auth *AuthService) http.Handler {
	api := &API{accounts: accounts, auth: auth}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", api.health)
	authLimit := newAuthRateLimit()
	mux.Handle("POST /api/auth/register", authLimit.wrap(api.register))
	mux.Handle("POST /api/auth/login", authLimit.wrap(api.login))
	mux.Handle("POST /api/auth/logout", api.requireAuth(api.logout, ""))
	mux.Handle("GET /api/auth/me", api.requireAuth(api.me, ""))
	mux.Handle("PUT /api/profile", api.requireAuth(api.updateProfile, RoleUser))
	mux.Handle("GET /api/receiving-account", api.requireAuth(api.getReceivingAccount, RoleUser))
	mux.Handle("PUT /api/receiving-account", api.requireAuth(api.setReceivingAccount, RoleUser))
	mux.Handle("GET /api/accounts", api.requireAuth(api.listAccounts, RoleUser))
	mux.Handle("POST /api/accounts", api.requireAuth(api.createAccount, RoleUser))
	mux.Handle("GET /api/accounts/{id}", api.requireAuth(api.getAccount, RoleUser))
	mux.Handle("POST /api/accounts/{id}/withdraw", api.requireAuth(api.withdraw, RoleUser))
	mux.Handle("GET /api/activity", api.requireAuth(api.listActivity, RoleUser))
	mux.Handle("POST /api/transfers", api.requireAuth(api.transfer, RoleUser))
	mux.Handle("GET /api/recipients/{username}", api.requireAuth(api.findRecipient, RoleUser))
	mux.Handle("POST /api/transfers/recipient", api.requireAuth(api.sendToRecipient, RoleUser))
	mux.Handle("GET /api/transfers/receipts/{reference}", api.requireAuth(api.getReceipt, RoleUser))
	mux.Handle("GET /api/admin/users", api.requireAuth(api.listUsers, RoleAdmin))
	mux.Handle("GET /api/admin/accounts", api.requireAuth(api.listManagedAccounts, RoleAdmin))
	mux.Handle("DELETE /api/admin/accounts/{id}", api.requireAuth(api.deleteAccount, RoleAdmin))
	mux.Handle("POST /api/admin/accounts/{id}/credit", api.requireAuth(api.credit, RoleAdmin))
	mux.Handle("PATCH /api/admin/accounts/{id}", api.requireAuth(api.renameAccount, RoleAdmin))
	mux.Handle("GET /api/admin/audit", api.requireAuth(api.listAudit, RoleAdmin))
	mux.Handle("GET /api/admin/errors", api.requireAuth(api.listOperationalErrors, RoleAdmin))

	staticFiles, err := fs.Sub(webFiles, "web")
	if err != nil {
		panic(fmt.Sprintf("prepare frontend files: %v", err))
	}
	mux.Handle("/", http.FileServerFS(staticFiles))

	return securityHeaders(rejectCrossSiteRequests(api.logs.wrap(mux)))
}

func (api *API) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := api.accounts.Health(ctx); err != nil {
		slog.Error("health check failed", "error", err)
		writeAPIError(w, http.StatusServiceUnavailable, "service_unavailable", "account storage is unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (api *API) register(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	user, token, err := api.auth.Register(r.Context(), request.Username, request.Password)
	if err != nil {
		api.writeError(w, err)
		return
	}
	setSessionCookie(w, r, token)
	writeJSON(w, http.StatusCreated, map[string]User{"user": user})
}

func (api *API) login(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	user, token, err := api.auth.Login(r.Context(), request.Username, request.Password)
	if err != nil {
		api.writeError(w, err)
		return
	}
	setSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, map[string]User{"user": user})
}

func (api *API) logout(w http.ResponseWriter, r *http.Request) {
	cookie, _ := r.Cookie(sessionCookieName)
	if cookie != nil {
		if err := api.auth.Logout(r.Context(), cookie.Value); err != nil {
			api.writeError(w, err)
			return
		}
	}
	clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (api *API) me(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]User{"user": authenticatedUser(r)})
}

func (api *API) updateProfile(w http.ResponseWriter, r *http.Request) {
	var profile Profile
	if err := decodeJSON(w, r, &profile); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	user, err := api.auth.UpdateProfile(r.Context(), authenticatedUser(r), profile)
	if err != nil {
		api.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]User{"user": user})
}

func (api *API) getReceivingAccount(w http.ResponseWriter, r *http.Request) {
	id, err := api.accounts.ReceivingAccount(r.Context(), authenticatedUser(r))
	if err != nil && !errors.Is(err, ErrAccountNotFound) {
		api.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"account_id": id})
}

func (api *API) setReceivingAccount(w http.ResponseWriter, r *http.Request) {
	var request struct {
		AccountID int `json:"account_id"`
	}
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if err := api.accounts.SetReceivingAccount(r.Context(), authenticatedUser(r), request.AccountID); err != nil {
		api.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"account_id": request.AccountID})
}

func (api *API) listAccounts(w http.ResponseWriter, r *http.Request) {
	accounts, err := api.accounts.ListAccountsFor(r.Context(), authenticatedUser(r))
	if err != nil {
		api.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, accounts)
}

func (api *API) listManagedAccounts(w http.ResponseWriter, r *http.Request) {
	accounts, err := api.accounts.ListManagedAccounts(r.Context(), authenticatedUser(r))
	if err != nil {
		api.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, accounts)
}

func (api *API) listActivity(w http.ResponseWriter, r *http.Request) {
	activity, err := api.accounts.ListActivity(r.Context(), authenticatedUser(r))
	if err != nil {
		api.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, activity)
}

func (api *API) createAccount(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Owner string `json:"owner"`
	}
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSONDecodeError(w, err)
		return
	}

	account, err := api.accounts.CreateCustomerAccount(r.Context(), authenticatedUser(r), request.Owner)
	if err != nil {
		api.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, account)
}

func (api *API) getAccount(w http.ResponseWriter, r *http.Request) {
	accountID, err := accountIDFromRequest(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_account_id", err.Error())
		return
	}

	account, err := api.accounts.GetAccountFor(r.Context(), authenticatedUser(r), accountID)
	if err != nil {
		api.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, account)
}

func (api *API) credit(w http.ResponseWriter, r *http.Request) {
	api.manageAccount(w, r, "credit")
}

func (api *API) withdraw(w http.ResponseWriter, r *http.Request) {
	api.changeBalance(w, r, api.accounts.WithdrawFor)
}

func (api *API) changeBalance(
	w http.ResponseWriter,
	r *http.Request,
	change func(context.Context, User, int, Money) (Account, error),
) {
	accountID, err := accountIDFromRequest(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_account_id", err.Error())
		return
	}

	var request struct {
		Amount Money `json:"amount"`
	}
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSONDecodeError(w, err)
		return
	}

	account, err := change(r.Context(), authenticatedUser(r), accountID, request.Amount)
	if err != nil {
		api.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, account)
}

func (api *API) transfer(w http.ResponseWriter, r *http.Request) {
	var request struct {
		FromAccountID int   `json:"from_account_id"`
		ToAccountID   int   `json:"to_account_id"`
		Amount        Money `json:"amount"`
	}
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if request.FromAccountID <= 0 || request.ToAccountID <= 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid_account_id", "account IDs must be positive")
		return
	}

	result, err := api.accounts.SubmitTransfer(r.Context(), authenticatedUser(r), TransferCommand{
		Key: r.Header.Get("Idempotency-Key"), FromID: request.FromAccountID, ToID: request.ToAccountID, Amount: request.Amount,
	})
	if err != nil {
		api.writeError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, result)
}

func (api *API) findRecipient(w http.ResponseWriter, r *http.Request) {
	recipient, err := api.auth.FindRecipient(r.Context(), r.PathValue("username"))
	if err != nil {
		api.writeError(w, err)
		return
	}
	accountID, err := api.accounts.RecipientAccountID(r.Context(), authenticatedUser(r), recipient)
	if err != nil {
		api.writeError(w, err)
		return
	}
	if !recipient.Profile.complete() {
		api.writeError(w, ErrRecipientProfile)
		return
	}
	writeJSON(w, http.StatusOK, TransferRecipient{ID: recipient.ID, Username: recipient.Username, Profile: recipient.Profile, AccountID: accountID})
}

func (api *API) sendToRecipient(w http.ResponseWriter, r *http.Request) {
	var request struct {
		FromAccountID int    `json:"from_account_id"`
		Username      string `json:"username"`
		RecipientID   int64  `json:"recipient_id"`
		ToAccountID   int    `json:"to_account_id"`
		ReviewedName  string `json:"reviewed_name"`
		Amount        Money  `json:"amount"`
	}
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	if request.FromAccountID <= 0 {
		writeAPIError(w, http.StatusBadRequest, "invalid_account_id", "account ID must be positive")
		return
	}
	ctx := r.Context()
	recipient, err := api.auth.FindRecipient(ctx, request.Username)
	if err != nil {
		api.writeError(w, err)
		return
	}
	actor := authenticatedUser(r)
	if recipient.Role != RoleUser || recipient.ID != request.RecipientID {
		api.writeError(w, ErrRecipientChanged)
		return
	}
	if !recipient.Profile.complete() {
		api.writeError(w, ErrRecipientProfile)
		return
	}
	if recipient.ID == actor.ID {
		api.writeError(w, ErrSelfRecipient)
		return
	}
	result, err := api.accounts.SubmitTransfer(ctx, actor, TransferCommand{
		Key: r.Header.Get("Idempotency-Key"), FromID: request.FromAccountID, ToID: request.ToAccountID, Amount: request.Amount,
		Recipient:    &TransferRecipient{ID: recipient.ID, Username: recipient.Username, Profile: recipient.Profile, AccountID: request.ToAccountID},
		ReviewedName: request.ReviewedName,
	})
	if err != nil {
		api.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (api *API) getReceipt(w http.ResponseWriter, r *http.Request) {
	receipt, err := api.accounts.Receipt(r.Context(), authenticatedUser(r), r.PathValue("reference"))
	if err != nil {
		api.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, receipt)
}

func (api *API) deleteAccount(w http.ResponseWriter, r *http.Request) {
	api.manageAccount(w, r, "close")
}

func (api *API) renameAccount(w http.ResponseWriter, r *http.Request) {
	api.manageAccount(w, r, "rename")
}

func (api *API) manageAccount(w http.ResponseWriter, r *http.Request, kind string) {
	accountID, err := accountIDFromRequest(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_account_id", err.Error())
		return
	}
	var request struct {
		Reason    string `json:"reason"`
		Amount    Money  `json:"amount"`
		Name      string `json:"name"`
		ConfirmID int    `json:"confirm_account_id"`
	}
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSONDecodeError(w, err)
		return
	}
	account, err := api.accounts.ManageAccount(r.Context(), authenticatedUser(r), AdminAction{
		AccountID: accountID, Kind: kind, Reason: request.Reason, Amount: request.Amount, Name: request.Name, ConfirmID: request.ConfirmID,
	})
	if err != nil {
		api.writeError(w, err)
		return
	}
	if kind == "close" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, account)
}

func (api *API) listAudit(w http.ResponseWriter, r *http.Request) {
	events, err := api.accounts.ListAdminAudit(r.Context(), authenticatedUser(r))
	if err != nil {
		api.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, events)
}

func (api *API) listOperationalErrors(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, api.logs.recent())
}

func (api *API) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := api.auth.ListUsers(r.Context(), authenticatedUser(r))
	if err != nil {
		api.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, users)
}

func (api *API) requireAuth(next http.HandlerFunc, role Role) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookieName)
		if err != nil {
			api.writeError(w, ErrUnauthenticated)
			return
		}
		user, err := api.auth.Authenticate(r.Context(), cookie.Value)
		if err != nil {
			if errors.Is(err, ErrUnauthenticated) {
				clearSessionCookie(w, r)
			}
			api.writeError(w, err)
			return
		}
		if role != "" && user.Role != role {
			api.writeError(w, ErrForbidden)
			return
		}
		ctx := context.WithValue(r.Context(), authenticatedUserContextKey{}, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func authenticatedUser(r *http.Request) User {
	user, _ := r.Context().Value(authenticatedUserContextKey{}).(User)
	return user
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(sessionDuration.Seconds()),
		HttpOnly: true,
		Secure:   secureSessionCookie(r),
		SameSite: http.SameSiteStrictMode,
	})
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secureSessionCookie(r),
		SameSite: http.SameSiteStrictMode,
	})
}

func (api *API) writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrUnauthenticated), errors.Is(err, ErrInvalidCredentials):
		writeAPIError(w, http.StatusUnauthorized, "authentication_required", err.Error())
	case errors.Is(err, ErrForbidden):
		writeAPIError(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, ErrInvalidUsername):
		writeAPIError(w, http.StatusBadRequest, "invalid_username", err.Error())
	case errors.Is(err, ErrInvalidPassword), errors.Is(err, ErrPasswordWhitespace), errors.Is(err, ErrWeakPassword):
		writeAPIError(w, http.StatusBadRequest, "invalid_password", err.Error())
	case errors.Is(err, ErrUsernameTaken):
		writeAPIError(w, http.StatusConflict, "username_taken", err.Error())
	case errors.Is(err, ErrInvalidOwner), errors.Is(err, ErrInvalidAmount), errors.Is(err, ErrSameAccount), errors.Is(err, ErrSelfRecipient):
		writeAPIError(w, http.StatusBadRequest, "validation_error", err.Error())
	case errors.Is(err, ErrAccountNotFound):
		writeAPIError(w, http.StatusNotFound, "account_not_found", err.Error())
	case errors.Is(err, ErrRecipientNotFound):
		writeAPIError(w, http.StatusNotFound, "recipient_not_found", err.Error())
	case errors.Is(err, ErrReceiptNotFound):
		writeAPIError(w, http.StatusNotFound, "receipt_not_found", err.Error())
	case errors.Is(err, ErrInvalidProfile), errors.Is(err, ErrInvalidReason), errors.Is(err, ErrConfirmAccountID), errors.Is(err, ErrInvalidTransferKey):
		writeAPIError(w, http.StatusBadRequest, "validation_error", err.Error())
	case errors.Is(err, ErrRecipientProfile), errors.Is(err, ErrRecipientChanged):
		writeAPIError(w, http.StatusConflict, "recipient_changed", err.Error())
	case errors.Is(err, ErrTransferKeyUsed):
		writeAPIError(w, http.StatusConflict, "transfer_key_used", err.Error())
	case errors.Is(err, ErrInsufficientFunds), errors.Is(err, ErrAccountExists), errors.Is(err, ErrBalanceLimit), errors.Is(err, ErrAccountHasBalance):
		writeAPIError(w, http.StatusConflict, "operation_rejected", err.Error())
	default:
		slog.Error("API request failed", "error", err)
		writeAPIError(w, http.StatusInternalServerError, "internal_error", "an unexpected error occurred")
	}
}

func rejectCrossSiteRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") {
				writeAPIError(w, http.StatusForbidden, "cross_site_request", "cross-site requests are not allowed")
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" {
				parsedOrigin, err := url.Parse(origin)
				if err != nil || !strings.EqualFold(parsedOrigin.Host, r.Host) {
					writeAPIError(w, http.StatusForbidden, "cross_site_request", "request origin does not match BankApp")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func accountIDFromRequest(r *http.Request) (int, error) {
	accountID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || accountID <= 0 {
		return 0, fmt.Errorf("account ID must be a positive number")
	}
	return accountID, nil
}

var errUnsupportedMediaType = errors.New("content type must be application/json")

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) error {
	contentType := strings.TrimSpace(r.Header.Get("Content-Type"))
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != "application/json" {
		return errUnsupportedMediaType
	}

	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("decode JSON: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fmt.Errorf("request body must contain one JSON object")
	}
	return nil
}

func writeJSONDecodeError(w http.ResponseWriter, err error) {
	if errors.Is(err, errUnsupportedMediaType) {
		writeAPIError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", err.Error())
		return
	}
	var maxBytesError *http.MaxBytesError
	if errors.As(err, &maxBytesError) {
		writeAPIError(w, http.StatusRequestEntityTooLarge, "request_too_large", "Request body is too large.")
		return
	}
	writeAPIError(w, http.StatusBadRequest, "invalid_request", err.Error())
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		slog.Error("write JSON response", "error", err)
	}
}

func writeAPIError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{
			"code":    code,
			"message": message,
		},
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		next.ServeHTTP(w, r)
	})
}
