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
	identities := NewIdentityStore()
	handler := NewHTTPHandler(NewAccountService(NewAccountStore()), NewAuthService(identities))
	_, customerCookie := addHTTPTestUser(t, identities, "customer", RoleUser)
	_, adminCookie := addHTTPTestUser(t, identities, "admin", RoleAdmin)
	customer := withCookie(handler, customerCookie)
	admin := withCookie(handler, adminCookie)

	var arthur Account
	doJSONRequest(t, customer, http.MethodPost, "/api/accounts", map[string]any{
		"owner": "  Arthur  ",
	}, http.StatusCreated, &arthur)
	if arthur.ID != 1 || arthur.Owner != "Arthur" || arthur.Balance != 0 {
		t.Fatalf("unexpected account: %+v", arthur)
	}

	var daniel Account
	doJSONRequest(t, customer, http.MethodPost, "/api/accounts", map[string]any{
		"owner": "Daniel",
	}, http.StatusCreated, &daniel)

	var updated Account
	doJSONRequest(t, admin, http.MethodPost, "/api/admin/accounts/1/credit", map[string]any{
		"amount": 100_00,
		"reason": "Initial demo funding",
	}, http.StatusOK, &updated)
	if updated.Balance != 100_00 {
		t.Fatalf("expected Arthur's balance to be 10000, got %d", updated.Balance)
	}

	doJSONRequest(t, admin, http.MethodPost, "/api/admin/accounts/2/credit", map[string]any{
		"amount": 50_00,
		"reason": "Initial demo funding",
	}, http.StatusOK, &updated)

	var transferResult map[string]Account
	doJSONRequest(t, customer, http.MethodPost, "/api/transfers", map[string]any{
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

	doJSONRequest(t, customer, http.MethodPost, "/api/accounts/2/withdraw", map[string]any{
		"amount": 10_00,
	}, http.StatusOK, &updated)
	if updated.Balance != 65_00 {
		t.Fatalf("expected Daniel's balance to be 6500, got %d", updated.Balance)
	}

	var accounts []Account
	doJSONRequest(t, customer, http.MethodGet, "/api/accounts", nil, http.StatusOK, &accounts)
	if len(accounts) != 2 || accounts[0].Balance != 75_00 || accounts[1].Balance != 65_00 {
		t.Fatalf("unexpected account list: %+v", accounts)
	}
	var activity []AccountActivity
	doJSONRequest(t, customer, http.MethodGet, "/api/activity", nil, http.StatusOK, &activity)
	if len(activity) != 5 || activity[0].Kind != ActivityWithdrawal ||
		activity[1].Kind != ActivityReceived || activity[2].Kind != ActivitySent {
		t.Fatalf("unexpected activity: %+v", activity)
	}

	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/accounts"},
		{http.MethodPost, "/api/accounts"},
		{http.MethodGet, "/api/accounts/1"},
		{http.MethodPost, "/api/accounts/1/withdraw"},
		{http.MethodGet, "/api/activity"},
		{http.MethodGet, "/api/recipients/customer"},
		{http.MethodPost, "/api/transfers"},
		{http.MethodPost, "/api/transfers/recipient"},
	} {
		doJSONRequest(t, admin, route.method, route.path, nil, http.StatusForbidden, nil)
	}
	doJSONRequest(t, customer, http.MethodGet, "/api/admin/accounts", nil, http.StatusForbidden, nil)
	doJSONRequest(t, admin, http.MethodGet, "/api/admin/accounts", nil, http.StatusOK, nil)
	doJSONRequest(t, admin, http.MethodDelete, "/api/admin/accounts/1",
		map[string]any{"confirm_account_id": 1, "reason": "Customer requested closure"}, http.StatusConflict, nil)
	var audit []AdminAuditEvent
	doJSONRequest(t, admin, http.MethodGet, "/api/admin/audit", nil, http.StatusOK, &audit)
	if len(audit) != 3 || audit[0].Outcome != "account_has_balance" || audit[1].Outcome != "applied" {
		t.Fatalf("unexpected audit: %+v", audit)
	}
	doJSONRequest(t, customer, http.MethodGet, "/api/admin/audit", nil, http.StatusForbidden, nil)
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
	if !strings.Contains(response.Body.String(), "Review transfer") {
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

func TestHTTPAdminErrorsAndAuthRateLimit(t *testing.T) {
	identities := NewIdentityStore()
	repository := unhealthyAccountRepository{AccountRepository: NewAccountStore()}
	handler := NewHTTPHandler(NewAccountService(repository), NewAuthService(identities))
	_, adminCookie := addHTTPTestUser(t, identities, "admin", RoleAdmin)
	_, customerCookie := addHTTPTestUser(t, identities, "customer", RoleUser)
	doJSONRequest(t, handler, http.MethodGet, "/api/health?private=value", nil, 503, nil)
	var events []operationalError
	doJSONRequest(t, withCookie(handler, adminCookie), http.MethodGet, "/api/admin/errors", nil, 200, &events)
	if len(events) != 1 || events[0].Route != "GET /api/health" || events[0].Status != 503 {
		t.Fatalf("unexpected operational events: %+v", events)
	}
	doJSONRequest(t, withCookie(handler, customerCookie), http.MethodGet, "/api/admin/errors", nil, 403, nil)
	for range 12 {
		doJSONRequest(t, handler, http.MethodPost, "/api/auth/login", nil, 415, nil)
	}
	doJSONRequest(t, handler, http.MethodPost, "/api/auth/login", nil, 429, nil)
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
	handler := newAuthenticatedHTTPHandler(t, NewAccountService(store), RoleAdmin)

	var response struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	doJSONRequest(t, handler, http.MethodPost, "/api/admin/accounts/1/credit", map[string]any{
		"amount": 1,
		"reason": "Balance limit check",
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
	identities := NewIdentityStore()
	handler := NewHTTPHandler(NewAccountService(NewAccountStore()), NewAuthService(identities))
	admin, adminCookie := addHTTPTestUser(t, identities, "admin", RoleAdmin)
	adminHandler := withCookie(handler, adminCookie)
	var registrationError struct {
		Error struct{ Code string }
	}
	doJSONRequest(t, handler, http.MethodPost, "/api/auth/register",
		map[string]string{"username": "arthur", "password": "short"}, http.StatusBadRequest, &registrationError)
	if registrationError.Error.Code != "invalid_password" {
		t.Fatalf("expected invalid_password, got %q", registrationError.Error.Code)
	}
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
	var directory []User
	doJSONRequest(t, adminHandler, http.MethodGet, "/api/admin/users", nil, http.StatusOK, &directory)
	if len(directory) != 2 || directory[0].ID != admin.ID || directory[1].Username != "arthur" || directory[1].Role != RoleUser {
		t.Fatalf("expected the new customer without any bank accounts in the admin directory, got %+v", directory)
	}
	doJSONRequest(t, withCookie(handler, cookies[0]), http.MethodGet, "/api/admin/users", nil, http.StatusForbidden, nil)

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

	deleteRequest := httptest.NewRequest(http.MethodDelete, "/api/admin/accounts/"+strconv.Itoa(account.ID), nil)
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

	adminHandler := withCookie(handler, adminCookie)
	path := "/api/admin/accounts/" + strconv.Itoa(account.ID)
	doJSONRequest(t, adminHandler, http.MethodPatch, path, map[string]string{"name": "Renamed", "reason": "Correct account label"}, 200, nil)
	doJSONRequest(t, adminHandler, http.MethodDelete, path,
		map[string]any{"confirm_account_id": account.ID + 1, "reason": "Customer requested closure"}, 400, nil)
	doJSONRequest(t, adminHandler, http.MethodDelete, path,
		map[string]any{"confirm_account_id": account.ID, "reason": "Customer requested closure"}, 204, nil)
	if _, err := accounts.GetAccount(context.Background(), account.ID); !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("expected deleted account to be gone, got %v", err)
	}
	_ = admin
}

func TestHTTPSendToAnotherUser(t *testing.T) {
	store := NewAccountStore()
	identities := NewIdentityStore()
	handler := NewHTTPHandler(NewAccountService(store), NewAuthService(identities))
	_, aliceCookie := addHTTPTestUser(t, identities, "alice", RoleUser)
	bobUser, bobCookie := addHTTPTestUser(t, identities, "Bob", RoleUser)
	_, adminCookie := addHTTPTestUser(t, identities, "admin", RoleAdmin)
	addHTTPTestUser(t, identities, "unfunded", RoleUser)

	alice := withCookie(handler, aliceCookie)
	bob := withCookie(handler, bobCookie)
	admin := withCookie(handler, adminCookie)
	doJSONRequest(t, alice, http.MethodPost, "/api/accounts", map[string]string{"owner": "Alice checking"}, 201, nil)
	doJSONRequest(t, bob, http.MethodPost, "/api/accounts", map[string]string{"owner": "Bob checking"}, 201, nil)
	doJSONRequest(t, bob, http.MethodPost, "/api/accounts", map[string]string{"owner": "Bob savings"}, 201, nil)
	doJSONRequest(t, handler, http.MethodGet, "/api/recipients/bob", nil, 401, nil)
	doJSONRequest(t, alice, http.MethodGet, "/api/recipients/unfunded", nil, 404, nil)
	doJSONRequest(t, alice, http.MethodGet, "/api/recipients/alice", nil, 400, nil)
	doJSONRequest(t, alice, http.MethodGet, "/api/recipients/bob", nil, 409, nil)
	doJSONRequest(t, bob, http.MethodPut, "/api/profile", Profile{FirstName: "Robert", MiddleName: "James", LastName: "Example"}, 200, nil)
	doJSONRequest(t, bob, http.MethodPut, "/api/receiving-account", map[string]int{"account_id": 1}, 404, nil)
	doJSONRequest(t, bob, http.MethodPut, "/api/receiving-account", map[string]int{"account_id": 3}, 200, nil)
	var recipient TransferRecipient
	doJSONRequest(t, alice, http.MethodGet, "/api/recipients/@bOB", nil, 200, &recipient)
	if recipient.Username != "Bob" || recipient.fullName() != "Robert James Example" ||
		recipient.ID != bobUser.ID || recipient.AccountID != 3 {
		t.Fatalf("unexpected recipient fields: %v", recipient)
	}

	funds := map[string]any{"amount": 500, "reason": "Initial funding"}
	doJSONRequest(t, alice, http.MethodPost, "/api/admin/accounts/1/credit", funds, 403, nil)
	doJSONRequest(t, admin, http.MethodPost, "/api/admin/accounts/1/credit", funds, 200, nil)
	doJSONRequest(t, alice, http.MethodGet, "/api/accounts/2", nil, 404, nil)
	doJSONRequest(t, alice, http.MethodPost, "/api/transfers",
		map[string]int{"from_account_id": 1, "to_account_id": 2, "amount": 100}, 404, nil)
	body := map[string]any{"from_account_id": 2, "username": "bob", "recipient_id": bobUser.ID,
		"to_account_id": 3, "reviewed_name": "Robert James Example", "amount": 100}
	doJSONRequest(t, alice, http.MethodPost, "/api/transfers/recipient", body, 404, nil)
	body["from_account_id"], body["amount"] = 1, 501
	doJSONRequest(t, alice, http.MethodPost, "/api/transfers/recipient", body, 409, nil)
	body["to_account_id"], body["amount"] = 2, 125
	doJSONRequest(t, alice, http.MethodPost, "/api/transfers/recipient", body, 409, nil)
	body["to_account_id"] = 3
	var sent, replay TransferResult
	doJSONRequest(t, alice, http.MethodPost, "/api/transfers/recipient", body, 200, &sent)
	if sent.ToAccount != nil || sent.Receipt.Recipient == nil || sent.FromAccount.Balance != 375 {
		t.Fatalf("unexpected transfer response fields: %v", sent)
	}
	doJSONRequest(t, bob, http.MethodPut, "/api/receiving-account", map[string]int{"account_id": 2}, 200, nil)
	doJSONRequest(t, alice, http.MethodPost, "/api/transfers/recipient", body, 200, &replay)
	if replay.Receipt.Reference != sent.Receipt.Reference || replay.FromAccount.Balance != sent.FromAccount.Balance {
		t.Fatalf("unexpected replay: %+v", replay)
	}
	body["amount"] = 126
	doJSONRequest(t, alice, http.MethodPost, "/api/transfers/recipient", body, 409, nil)
	receiptPath := "/api/transfers/receipts/" + sent.Receipt.Reference
	doJSONRequest(t, alice, http.MethodGet, receiptPath, nil, 200, nil)
	doJSONRequest(t, bob, http.MethodGet, receiptPath, nil, 404, nil)
	var bobAccounts []Account
	doJSONRequest(t, bob, http.MethodGet, "/api/accounts", nil, 200, &bobAccounts)
	if len(bobAccounts) != 2 || bobAccounts[0].Balance != 0 || bobAccounts[1].Balance != 125 {
		t.Fatalf("unexpected recipient balances: %+v", bobAccounts)
	}
	var bobActivity []AccountActivity
	doJSONRequest(t, bob, http.MethodGet, "/api/activity", nil, http.StatusOK, &bobActivity)
	if len(bobActivity) != 1 || bobActivity[0].Kind != ActivityReceived || bobActivity[0].Amount != 125 || bobActivity[0].AccountID != 3 {
		t.Fatalf("unexpected recipient activity: %+v", bobActivity)
	}
}

func newAuthenticatedHTTPHandler(t *testing.T, accounts *AccountService, role Role) http.Handler {
	t.Helper()
	identities := NewIdentityStore()
	handler := NewHTTPHandler(accounts, NewAuthService(identities))
	_, cookie := addHTTPTestUser(t, identities, "test-user", role)
	return withCookie(handler, cookie)
}

func withCookie(handler http.Handler, cookie *http.Cookie) http.Handler {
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
	request.Header.Set("Idempotency-Key", "fixture-transfer-key")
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
