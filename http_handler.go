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
}

const sessionCookieName = "bankapp_session"

type authenticatedUserContextKey struct{}

func NewHTTPHandler(accounts *AccountService, auth *AuthService) http.Handler {
	api := &API{accounts: accounts, auth: auth}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", api.health)
	mux.HandleFunc("POST /api/auth/register", api.register)
	mux.HandleFunc("POST /api/auth/login", api.login)
	mux.Handle("POST /api/auth/logout", api.requireAuth(http.HandlerFunc(api.logout)))
	mux.Handle("GET /api/auth/me", api.requireAuth(http.HandlerFunc(api.me)))
	mux.Handle("GET /api/accounts", api.requireAuth(http.HandlerFunc(api.listAccounts)))
	mux.Handle("POST /api/accounts", api.requireAuth(http.HandlerFunc(api.createAccount)))
	mux.Handle("GET /api/accounts/{id}", api.requireAuth(http.HandlerFunc(api.getAccount)))
	mux.Handle("DELETE /api/accounts/{id}", api.requireAuth(http.HandlerFunc(api.deleteAccount)))
	mux.Handle("POST /api/accounts/{id}/deposit", api.requireAuth(http.HandlerFunc(api.deposit)))
	mux.Handle("POST /api/accounts/{id}/withdraw", api.requireAuth(http.HandlerFunc(api.withdraw)))
	mux.Handle("POST /api/transfers", api.requireAuth(http.HandlerFunc(api.transfer)))
	mux.Handle("GET /api/admin/users", api.requireAuth(http.HandlerFunc(api.listUsers)))

	staticFiles, err := fs.Sub(webFiles, "web")
	if err != nil {
		panic(fmt.Sprintf("prepare frontend files: %v", err))
	}
	mux.Handle("/", http.FileServerFS(staticFiles))

	return securityHeaders(rejectCrossSiteRequests(mux))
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

func (api *API) listAccounts(w http.ResponseWriter, r *http.Request) {
	accounts, err := api.accounts.ListAccountsFor(r.Context(), authenticatedUser(r))
	if err != nil {
		api.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, accounts)
}

func (api *API) createAccount(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Owner string `json:"owner"`
	}
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSONDecodeError(w, err)
		return
	}

	account, err := api.accounts.CreateAccountForUser(r.Context(), authenticatedUser(r).ID, request.Owner)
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

func (api *API) deposit(w http.ResponseWriter, r *http.Request) {
	api.changeBalance(w, r, api.accounts.DepositFor)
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

	fromAccount, toAccount, err := api.accounts.TransferFor(
		r.Context(),
		authenticatedUser(r),
		request.FromAccountID,
		request.ToAccountID,
		request.Amount,
	)
	if err != nil {
		api.writeError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]Account{
		"from_account": fromAccount,
		"to_account":   toAccount,
	})
}

func (api *API) deleteAccount(w http.ResponseWriter, r *http.Request) {
	accountID, err := accountIDFromRequest(r)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_account_id", err.Error())
		return
	}
	if err := api.accounts.DeleteAccount(r.Context(), authenticatedUser(r), accountID); err != nil {
		api.writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (api *API) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := api.auth.ListUsers(r.Context(), authenticatedUser(r))
	if err != nil {
		api.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, users)
}

func (api *API) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookieName)
		if err != nil {
			api.writeError(w, ErrUnauthenticated)
			return
		}
		user, err := api.auth.Authenticate(r.Context(), cookie.Value)
		if err != nil {
			clearSessionCookie(w, r)
			api.writeError(w, err)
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
		Secure:   r.TLS != nil,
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
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteStrictMode,
	})
}

func (api *API) writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrUnauthenticated), errors.Is(err, ErrInvalidCredentials):
		writeAPIError(w, http.StatusUnauthorized, "authentication_required", err.Error())
	case errors.Is(err, ErrForbidden):
		writeAPIError(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, ErrInvalidUsername), errors.Is(err, ErrInvalidPassword):
		writeAPIError(w, http.StatusBadRequest, "invalid_credentials", err.Error())
	case errors.Is(err, ErrUsernameTaken):
		writeAPIError(w, http.StatusConflict, "username_taken", err.Error())
	case errors.Is(err, ErrInvalidOwner), errors.Is(err, ErrInvalidAmount), errors.Is(err, ErrSameAccount):
		writeAPIError(w, http.StatusBadRequest, "validation_error", err.Error())
	case errors.Is(err, ErrAccountNotFound):
		writeAPIError(w, http.StatusNotFound, "account_not_found", err.Error())
	case errors.Is(err, ErrInsufficientFunds), errors.Is(err, ErrAccountExists), errors.Is(err, ErrBalanceLimit):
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
		writeAPIError(w, http.StatusRequestEntityTooLarge, "request_too_large", "request body must not exceed 1 MB")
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
		}
		next.ServeHTTP(w, r)
	})
}
