package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

type unhealthyAccountRepository struct {
	AccountRepository
}

func (unhealthyAccountRepository) Health(context.Context) error {
	return errors.New("storage offline")
}

func TestHTTPAccountWorkflow(t *testing.T) {
	handler := newAuthenticatedHTTPHandler(t, NewAccountService(NewAccountStore()), RoleUser)

	var arthur Account
	doJSONRequest(t, handler, http.MethodPost, "/api/accounts", map[string]any{
		"owner": "  Arthur  ",
	}, http.StatusCreated, &arthur)
	if arthur.ID != 1 || arthur.Owner != "Arthur" || arthur.Balance != 0 {
		t.Fatalf("unexpected account: %+v", arthur)
	}

	var daniel Account
	doJSONRequest(t, handler, http.MethodPost, "/api/accounts", map[string]any{
		"owner": "Daniel",
	}, http.StatusCreated, &daniel)

	var updated Account
	doJSONRequest(t, handler, http.MethodPost, "/api/accounts/1/deposit", map[string]any{
		"amount": 100_00,
	}, http.StatusOK, &updated)
	if updated.Balance != 100_00 {
		t.Fatalf("expected Arthur's balance to be 10000, got %d", updated.Balance)
	}

	doJSONRequest(t, handler, http.MethodPost, "/api/accounts/2/deposit", map[string]any{
		"amount": 50_00,
	}, http.StatusOK, &updated)

	var transferResult map[string]Account
	doJSONRequest(t, handler, http.MethodPost, "/api/transfers", map[string]any{
		"from_account_id": arthur.ID,
		"to_account_id":   daniel.ID,
		"amount":          25_00,
	}, http.StatusOK, &transferResult)
	if transferResult["from_account"].Balance != 75_00 {
		t.Fatalf("expected source balance 7500, got %d", transferResult["from_account"].Balance)
	}
	if transferResult["to_account"].Balance != 75_00 {
		t.Fatalf("expected destination balance 7500, got %d", transferResult["to_account"].Balance)
	}

	doJSONRequest(t, handler, http.MethodPost, "/api/accounts/2/withdraw", map[string]any{
		"amount": 10_00,
	}, http.StatusOK, &updated)
	if updated.Balance != 65_00 {
		t.Fatalf("expected Daniel's balance to be 6500, got %d", updated.Balance)
	}

	var accounts []Account
	doJSONRequest(t, handler, http.MethodGet, "/api/accounts", nil, http.StatusOK, &accounts)
	if len(accounts) != 2 || accounts[0].Balance != 75_00 || accounts[1].Balance != 65_00 {
		t.Fatalf("unexpected account list: %+v", accounts)
	}
}

func TestHTTPAPIValidation(t *testing.T) {
	handler := newAuthenticatedHTTPHandler(t, NewAccountService(NewAccountStore()), RoleUser)

	tests := []struct {
		name       string
		method     string
		path       string
		body       any
		wantStatus int
		wantCode   string
	}{
		{
			name:       "empty owner",
			method:     http.MethodPost,
			path:       "/api/accounts",
			body:       map[string]any{"owner": "   "},
			wantStatus: http.StatusBadRequest,
			wantCode:   "validation_error",
		},
		{
			name:       "account not found",
			method:     http.MethodGet,
			path:       "/api/accounts/999",
			wantStatus: http.StatusNotFound,
			wantCode:   "account_not_found",
		},
		{
			name:       "invalid account ID",
			method:     http.MethodGet,
			path:       "/api/accounts/nope",
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_account_id",
		},
		{
			name:       "unknown JSON field",
			method:     http.MethodPost,
			path:       "/api/accounts",
			body:       map[string]any{"owner": "Arthur", "admin": true},
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var response struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			doJSONRequest(t, handler, test.method, test.path, test.body, test.wantStatus, &response)
			if response.Error.Code != test.wantCode {
				t.Fatalf("expected error code %q, got %q", test.wantCode, response.Error.Code)
			}
		})
	}
}

func TestHTTPServesFrontend(t *testing.T) {
	handler := newAuthenticatedHTTPHandler(t, NewAccountService(NewAccountStore()), RoleUser)
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", response.Code)
	}
	if !strings.Contains(response.Body.String(), "Your money") {
		t.Fatal("frontend response does not contain the dashboard")
	}
	if contentType := response.Header().Get("Content-Type"); !strings.Contains(contentType, "text/html") {
		t.Fatalf("expected HTML content type, got %q", contentType)
	}
}

func TestHTTPHealthChecksStorage(t *testing.T) {
	repository := unhealthyAccountRepository{AccountRepository: NewAccountStore()}
	handler := newAuthenticatedHTTPHandler(t, NewAccountService(repository), RoleUser)

	var response struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	doJSONRequest(t, handler, http.MethodGet, "/api/health", nil, http.StatusServiceUnavailable, &response)
	if response.Error.Code != "service_unavailable" {
		t.Fatalf("expected service_unavailable, got %q", response.Error.Code)
	}
}

func TestHTTPRejectsUnsupportedContentType(t *testing.T) {
	handler := newAuthenticatedHTTPHandler(t, NewAccountService(NewAccountStore()), RoleUser)
	request := httptest.NewRequest(http.MethodPost, "/api/accounts", strings.NewReader(`{"owner":"Arthur"}`))
	request.Header.Set("Content-Type", "text/plain")
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected status 415, got %d: %s", response.Code, response.Body.String())
	}
}

func TestHTTPRejectsOversizedBody(t *testing.T) {
	handler := newAuthenticatedHTTPHandler(t, NewAccountService(NewAccountStore()), RoleUser)
	body := `{"owner":"` + strings.Repeat("a", (1<<20)+1) + `"}`
	request := httptest.NewRequest(http.MethodPost, "/api/accounts", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected status 413, got %d: %s", response.Code, response.Body.String())
	}
}

func TestHTTPRejectsBalanceOverflow(t *testing.T) {
	store := NewAccountStore()
	if err := store.AddAccount(context.Background(), Account{ID: 1, UserID: 1, Owner: "Arthur", Balance: MaxMoney}); err != nil {
		t.Fatal(err)
	}
	handler := newAuthenticatedHTTPHandler(t, NewAccountService(store), RoleUser)

	var response struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	doJSONRequest(t, handler, http.MethodPost, "/api/accounts/1/deposit", map[string]any{
		"amount": 1,
	}, http.StatusConflict, &response)
	if response.Error.Code != "operation_rejected" {
		t.Fatalf("expected operation_rejected, got %q", response.Error.Code)
	}
}

func TestHTTPSecurityAndCacheHeaders(t *testing.T) {
	handler := newAuthenticatedHTTPHandler(t, NewAccountService(NewAccountStore()), RoleUser)
	request := httptest.NewRequest(http.MethodGet, "/api/accounts", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("expected Content-Security-Policy header")
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control no-store, got %q", response.Header().Get("Cache-Control"))
	}
}

func TestHTTPRequiresAuthentication(t *testing.T) {
	handler := NewHTTPHandler(NewAccountService(NewAccountStore()), NewAuthService(NewIdentityStore()))
	var response struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	doJSONRequest(t, handler, http.MethodGet, "/api/accounts", nil, http.StatusUnauthorized, &response)
	if response.Error.Code != "authentication_required" {
		t.Fatalf("expected authentication_required, got %q", response.Error.Code)
	}
}

func TestHTTPRegisterLoginAndLogout(t *testing.T) {
	handler := NewHTTPHandler(NewAccountService(NewAccountStore()), NewAuthService(NewIdentityStore()))
	registerRequest := httptest.NewRequest(http.MethodPost, "/api/auth/register", strings.NewReader(`{"username":"arthur","password":"correct-horse-battery"}`))
	registerRequest.Header.Set("Content-Type", "application/json")
	registerResponse := httptest.NewRecorder()
	handler.ServeHTTP(registerResponse, registerRequest)
	if registerResponse.Code != http.StatusCreated {
		t.Fatalf("register: expected 201, got %d: %s", registerResponse.Code, registerResponse.Body.String())
	}
	cookies := registerResponse.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != sessionCookieName || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("register returned an unsafe session cookie: %+v", cookies)
	}
	if strings.Contains(registerResponse.Body.String(), "correct-horse-battery") {
		t.Fatal("registration response exposed the password")
	}

	logoutRequest := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	logoutRequest.AddCookie(cookies[0])
	logoutResponse := httptest.NewRecorder()
	handler.ServeHTTP(logoutResponse, logoutRequest)
	if logoutResponse.Code != http.StatusNoContent {
		t.Fatalf("logout: expected 204, got %d: %s", logoutResponse.Code, logoutResponse.Body.String())
	}

	loginRequest := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"ARTHUR","password":"correct-horse-battery"}`))
	loginRequest.Header.Set("Content-Type", "application/json")
	loginResponse := httptest.NewRecorder()
	handler.ServeHTTP(loginResponse, loginRequest)
	if loginResponse.Code != http.StatusOK {
		t.Fatalf("login: expected 200, got %d: %s", loginResponse.Code, loginResponse.Body.String())
	}
}

func TestHTTPUsersCannotAccessOrDeleteOtherAccounts(t *testing.T) {
	accounts := NewAccountStore()
	identities := NewIdentityStore()
	auth := NewAuthService(identities)
	handler := NewHTTPHandler(NewAccountService(accounts), auth)
	userOne, cookieOne := addHTTPTestUser(t, identities, "arthur", RoleUser)
	userTwo, cookieTwo := addHTTPTestUser(t, identities, "daniel", RoleUser)
	account, err := accounts.CreateAccount(context.Background(), Account{UserID: userOne.ID, Owner: "Private"})
	if err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodGet, "/api/accounts/"+strconv.Itoa(account.ID), nil)
	request.AddCookie(cookieTwo)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("other user's account: expected 404, got %d: %s", response.Code, response.Body.String())
	}

	deleteRequest := httptest.NewRequest(http.MethodDelete, "/api/accounts/"+strconv.Itoa(account.ID), nil)
	deleteRequest.AddCookie(cookieOne)
	deleteResponse := httptest.NewRecorder()
	handler.ServeHTTP(deleteResponse, deleteRequest)
	if deleteResponse.Code != http.StatusForbidden {
		t.Fatalf("regular user delete: expected 403, got %d: %s", deleteResponse.Code, deleteResponse.Body.String())
	}
	if _, err := accounts.GetAccount(context.Background(), account.ID); err != nil {
		t.Fatalf("regular user deleted account: %v", err)
	}

	_ = userTwo
}

func TestHTTPAdminCanListUsersAndDeleteAccounts(t *testing.T) {
	accounts := NewAccountStore()
	identities := NewIdentityStore()
	handler := NewHTTPHandler(NewAccountService(accounts), NewAuthService(identities))
	admin, adminCookie := addHTTPTestUser(t, identities, "admin", RoleAdmin)
	user, _ := addHTTPTestUser(t, identities, "arthur", RoleUser)
	account, err := accounts.CreateAccount(context.Background(), Account{UserID: user.ID, Owner: "Arthur"})
	if err != nil {
		t.Fatal(err)
	}

	usersRequest := httptest.NewRequest(http.MethodGet, "/api/admin/users", nil)
	usersRequest.AddCookie(adminCookie)
	usersResponse := httptest.NewRecorder()
	handler.ServeHTTP(usersResponse, usersRequest)
	if usersResponse.Code != http.StatusOK || !strings.Contains(usersResponse.Body.String(), "arthur") {
		t.Fatalf("admin user list failed: %d %s", usersResponse.Code, usersResponse.Body.String())
	}

	deleteRequest := httptest.NewRequest(http.MethodDelete, "/api/accounts/"+strconv.Itoa(account.ID), nil)
	deleteRequest.AddCookie(adminCookie)
	deleteResponse := httptest.NewRecorder()
	handler.ServeHTTP(deleteResponse, deleteRequest)
	if deleteResponse.Code != http.StatusNoContent {
		t.Fatalf("admin delete: expected 204, got %d: %s", deleteResponse.Code, deleteResponse.Body.String())
	}
	if _, err := accounts.GetAccount(context.Background(), account.ID); !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("expected deleted account to be gone, got %v", err)
	}
	_ = admin
}

func newAuthenticatedHTTPHandler(t *testing.T, accounts *AccountService, role Role) http.Handler {
	t.Helper()
	identities := NewIdentityStore()
	handler := NewHTTPHandler(accounts, NewAuthService(identities))
	_, cookie := addHTTPTestUser(t, identities, "test-user", role)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.AddCookie(cookie)
		handler.ServeHTTP(w, r)
	})
}

func addHTTPTestUser(t *testing.T, identities *IdentityStore, username string, role Role) (User, *http.Cookie) {
	t.Helper()
	user, err := identities.CreateUser(context.Background(), username, strings.ToLower(username), dummyPasswordHash, role)
	if err != nil {
		t.Fatal(err)
	}
	token := "token-for-" + username
	if err := identities.CreateSession(context.Background(), tokenDigest(token), user.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	return user, &http.Cookie{Name: sessionCookieName, Value: token, Path: "/"}
}

func doJSONRequest(
	t *testing.T,
	handler http.Handler,
	method, path string,
	body any,
	wantStatus int,
	target any,
) {
	t.Helper()

	var requestBody io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("encode request body: %v", err)
		}
		requestBody = bytes.NewReader(encoded)
	}

	request := httptest.NewRequest(method, path, requestBody)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != wantStatus {
		t.Fatalf("expected status %d, got %d: %s", wantStatus, response.Code, response.Body.String())
	}
	if target != nil {
		if err := json.NewDecoder(response.Body).Decode(target); err != nil {
			t.Fatalf("decode response body: %v", err)
		}
	}
}
