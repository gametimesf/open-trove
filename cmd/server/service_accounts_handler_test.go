package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/gametimesf/open-trove/auth"
	"github.com/gametimesf/open-trove/storage/fake"
	"github.com/labstack/echo/v4"
)

const (
	benTestJWT   = "ben-jwt"
	benTestEmail = "ben@example.com"
	saDomain     = "service-accounts.invalid"
)

// multiProxy verifies several fixed JWTs, one per person.
type multiProxy map[string]string

func (m multiProxy) Verify(_ context.Context, token string) (string, error) {
	email, ok := m[token]
	if !ok {
		return "", errors.New("bad token")
	}
	return email, nil
}

// newServiceAccountTestEcho wires a server with service accounts enabled, a
// faked identity proxy that knows two people (tokenTestEmail and
// benTestEmail), and personal access tokens.
func newServiceAccountTestEcho(t *testing.T, mode auth.Mode) (*echo.Echo, *fake.Store) {
	t.Helper()
	srv, store := newTestServer()
	srv.tokens = auth.NewTokenService(store)
	srv.serviceAccounts = auth.NewServiceAccountService(store, srv.tokens, saDomain)
	resolver, err := auth.NewResolver(mode, auth.EnforceWrites, auth.Sources{
		Proxy:                multiProxy{tokenTestJWT: tokenTestEmail, benTestJWT: benTestEmail},
		Tokens:               srv.tokens,
		ServiceAccountDomain: saDomain,
	})
	if err != nil {
		t.Fatalf("NewResolver: %v", err)
	}
	srv.identity = resolver
	e := echo.New()
	registerRoutes(e, srv)
	e.POST("/_test/whoami", func(c echo.Context) error {
		return c.String(http.StatusOK, userEmail(c))
	})
	return e, store
}

func mustDecode(t *testing.T, rec *httptest.ResponseRecorder, into any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
		t.Fatalf("decoding %q: %v", rec.Body.String(), err)
	}
}

func expectStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d: %s", rec.Code, want, rec.Body.String())
	}
}

// TestServiceAccountEndToEndEnforce walks the whole feature: a person creates
// an account and a key, a job uploads with it, the upload belongs to the
// account, an outsider can't see the account, and revoking the key stops the job.
func TestServiceAccountEndToEndEnforce(t *testing.T) {
	e, store := newServiceAccountTestEcho(t, auth.ModeEnforce)
	const accountEmail = "ci-reports@" + saDomain

	created := doTokenRequest(t, e, tokenRequest{method: http.MethodPost, path: "/api/service-accounts", body: `{"name":"ci-reports","description":"nightly reports"}`, jwt: tokenTestJWT})
	expectStatus(t, created, http.StatusCreated)
	var account serviceAccountResponse
	mustDecode(t, created, &account)
	if account.Email != accountEmail || account.CreatedBy != tokenTestEmail || len(account.Managers) != 1 || account.Managers[0].Email != tokenTestEmail {
		t.Fatalf("account = %+v", account)
	}

	minted := doTokenRequest(t, e, tokenRequest{method: http.MethodPost, path: "/api/service-accounts/ci-reports/tokens", body: `{"name":"pipeline","expires_in_days":30}`, jwt: tokenTestJWT})
	expectStatus(t, minted, http.StatusCreated)
	var key createServiceAccountTokenResponse
	mustDecode(t, minted, &key)
	if !strings.HasPrefix(key.Token, auth.TokenPrefix) || key.CreatedBy != tokenTestEmail || key.Name != "pipeline" {
		t.Fatalf("key = %+v", key)
	}

	// The job acts as the account, whatever email it claims.
	who := doTokenRequest(t, e, tokenRequest{method: http.MethodPost, path: "/_test/whoami", bearer: key.Token, asserted: "someone-else@example.com"})
	if who.Code != http.StatusOK || who.Body.String() != accountEmail {
		t.Fatalf("key acts as %q (status %d), want %q", who.Body.String(), who.Code, accountEmail)
	}

	// Upload with the key.
	req := createMultipartRequest(t, "report.txt", []byte("nightly numbers"), "ci-report")
	req.Header.Set(echo.HeaderAuthorization, "Bearer "+key.Token)
	up := httptest.NewRecorder()
	e.ServeHTTP(up, req)
	expectStatus(t, up, http.StatusOK)
	meta, err := store.Metadata(t.Context(), "ci-report")
	if err != nil || meta.OwnerEmail != accountEmail {
		t.Fatalf("owner = %q, %v; want %q", meta.OwnerEmail, err, accountEmail)
	}
	owned, err := store.ListOwnedUploads(t.Context(), accountEmail)
	if err != nil || len(owned) != 1 || owned[0].Slug != "ci-report" {
		t.Fatalf("account's owned uploads = %+v, %v", owned, err)
	}
	if mine, _ := store.ListOwnedUploads(t.Context(), tokenTestEmail); len(mine) != 0 {
		t.Fatalf("the manager's own uploads = %+v, want none", mine)
	}

	// Managers see the account, its managers and keys, never plaintext.
	detail := doTokenRequest(t, e, tokenRequest{method: http.MethodGet, path: "/api/service-accounts/ci-reports", jwt: tokenTestJWT})
	expectStatus(t, detail, http.StatusOK)
	if strings.Contains(detail.Body.String(), key.Token) {
		t.Fatal("account detail leaked the plaintext key")
	}
	var got serviceAccountDetailResponse
	mustDecode(t, detail, &got)
	if got.Name != "ci-reports" || len(got.Managers) != 1 || len(got.Tokens) != 1 || got.Tokens[0].ID != key.ID || got.Tokens[0].CreatedBy != tokenTestEmail {
		t.Fatalf("detail = %+v", got)
	}

	// The account's key is not in the manager's personal token list.
	personal := doTokenRequest(t, e, tokenRequest{method: http.MethodGet, path: "/api/tokens", jwt: tokenTestJWT})
	expectStatus(t, personal, http.StatusOK)
	if strings.Contains(personal.Body.String(), key.ID) {
		t.Fatalf("personal token list shows the account key: %s", personal.Body.String())
	}

	// A person who doesn't manage the account can't tell it exists.
	for _, r := range []tokenRequest{
		{method: http.MethodGet, path: "/api/service-accounts/ci-reports"},
		{method: http.MethodPatch, path: "/api/service-accounts/ci-reports", body: `{"description":"mine now"}`},
		{method: http.MethodDelete, path: "/api/service-accounts/ci-reports"},
		{method: http.MethodPost, path: "/api/service-accounts/ci-reports/managers", body: `{"email":"ben@example.com"}`},
		{method: http.MethodPost, path: "/api/service-accounts/ci-reports/tokens", body: `{"name":"x"}`},
		{method: http.MethodDelete, path: "/api/service-accounts/ci-reports/tokens/" + key.ID},
	} {
		r.jwt = benTestJWT
		rec := doTokenRequest(t, e, r)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("non-manager %s %s status = %d, want 404: %s", r.method, r.path, rec.Code, rec.Body.String())
		}
	}
	missing := doTokenRequest(t, e, tokenRequest{method: http.MethodGet, path: "/api/service-accounts/no-such-bot", jwt: benTestJWT})
	unmanaged := doTokenRequest(t, e, tokenRequest{method: http.MethodGet, path: "/api/service-accounts/ci-reports", jwt: benTestJWT})
	if missing.Code != http.StatusNotFound || missing.Body.String() != unmanaged.Body.String() {
		t.Fatalf("unknown and unmanaged accounts must look the same: %q vs %q", missing.Body.String(), unmanaged.Body.String())
	}
	benList := doTokenRequest(t, e, tokenRequest{method: http.MethodGet, path: "/api/service-accounts", jwt: benTestJWT})
	if benList.Code != http.StatusOK || strings.Contains(benList.Body.String(), "ci-reports") {
		t.Fatalf("Ben's list = %d %s", benList.Code, benList.Body.String())
	}

	// Revoking the key stops the job.
	revoked := doTokenRequest(t, e, tokenRequest{method: http.MethodDelete, path: "/api/service-accounts/ci-reports/tokens/" + key.ID, jwt: tokenTestJWT})
	expectStatus(t, revoked, http.StatusNoContent)
	after := doTokenRequest(t, e, tokenRequest{method: http.MethodPost, path: "/_test/whoami", bearer: key.Token})
	if after.Code != http.StatusUnauthorized {
		t.Fatalf("revoked key status = %d, want 401", after.Code)
	}
}

func TestServiceAccountManagersAndDeleteFlow(t *testing.T) {
	e, _ := newServiceAccountTestEcho(t, auth.ModeEnforce)
	do := func(r tokenRequest) *httptest.ResponseRecorder {
		t.Helper()
		return doTokenRequest(t, e, r)
	}
	expectStatus(t, do(tokenRequest{method: http.MethodPost, path: "/api/service-accounts", body: `{"name":"shared-bot"}`, jwt: tokenTestJWT}), http.StatusCreated)
	expectStatus(t, do(tokenRequest{method: http.MethodPost, path: "/api/service-accounts", body: `{"name":"shared-bot"}`, jwt: benTestJWT}), http.StatusConflict)

	// The only manager can't leave.
	lastPath := "/api/service-accounts/shared-bot/managers/" + url.PathEscape(tokenTestEmail)
	expectStatus(t, do(tokenRequest{method: http.MethodDelete, path: lastPath, jwt: tokenTestJWT}), http.StatusConflict)

	expectStatus(t, do(tokenRequest{method: http.MethodPost, path: "/api/service-accounts/shared-bot/managers", body: `{"email":"` + benTestEmail + `"}`, jwt: tokenTestJWT}), http.StatusOK)
	list := do(tokenRequest{method: http.MethodGet, path: "/api/service-accounts", jwt: benTestJWT})
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "shared-bot") {
		t.Fatalf("Ben's list after being added = %d %s", list.Code, list.Body.String())
	}
	// Ben mints a key; the other manager removes Ben; the key lives on.
	minted := do(tokenRequest{method: http.MethodPost, path: "/api/service-accounts/shared-bot/tokens", body: `{"name":"ben key"}`, jwt: benTestJWT})
	expectStatus(t, minted, http.StatusCreated)
	var key createServiceAccountTokenResponse
	mustDecode(t, minted, &key)
	// A raw @ in the path reaches the handler as the address.
	expectStatus(t, do(tokenRequest{method: http.MethodDelete, path: "/api/service-accounts/shared-bot/managers/" + benTestEmail, jwt: tokenTestJWT}), http.StatusOK)
	expectStatus(t, do(tokenRequest{method: http.MethodGet, path: "/api/service-accounts/shared-bot", jwt: benTestJWT}), http.StatusNotFound)
	if rec := do(tokenRequest{method: http.MethodPost, path: "/_test/whoami", bearer: key.Token}); rec.Code != http.StatusOK || rec.Body.String() != "shared-bot@"+saDomain {
		t.Fatalf("key after its minter was removed: %d %q", rec.Code, rec.Body.String())
	}
	// A percent-encoded @ works too; Ben is no longer a manager.
	expectStatus(t, do(tokenRequest{method: http.MethodDelete, path: "/api/service-accounts/shared-bot/managers/" + url.PathEscape(benTestEmail), jwt: tokenTestJWT}), http.StatusNotFound)

	// Description edits.
	patched := do(tokenRequest{method: http.MethodPatch, path: "/api/service-accounts/shared-bot", body: `{"description":"the team bot"}`, jwt: tokenTestJWT})
	expectStatus(t, patched, http.StatusOK)
	if !strings.Contains(patched.Body.String(), "the team bot") {
		t.Fatalf("patched = %s", patched.Body.String())
	}
	expectStatus(t, do(tokenRequest{method: http.MethodPatch, path: "/api/service-accounts/shared-bot", body: `{}`, jwt: tokenTestJWT}), http.StatusBadRequest)

	// Deleting revokes the keys first.
	expectStatus(t, do(tokenRequest{method: http.MethodDelete, path: "/api/service-accounts/shared-bot", jwt: tokenTestJWT}), http.StatusNoContent)
	if rec := do(tokenRequest{method: http.MethodPost, path: "/_test/whoami", bearer: key.Token}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("key after account delete status = %d, want 401", rec.Code)
	}
	expectStatus(t, do(tokenRequest{method: http.MethodGet, path: "/api/service-accounts/shared-bot", jwt: tokenTestJWT}), http.StatusNotFound)
}

func TestServiceAccountRequestValidation(t *testing.T) {
	tests := []struct {
		name       string
		mode       auth.Mode
		req        tokenRequest
		wantStatus int
	}{
		{name: "short name", mode: auth.ModeEnforce, req: tokenRequest{method: http.MethodPost, path: "/api/service-accounts", body: `{"name":"ab"}`, jwt: tokenTestJWT}, wantStatus: http.StatusBadRequest},
		{name: "uppercase name", mode: auth.ModeEnforce, req: tokenRequest{method: http.MethodPost, path: "/api/service-accounts", body: `{"name":"Bot-Account"}`, jwt: tokenTestJWT}, wantStatus: http.StatusBadRequest},
		{name: "malformed body", mode: auth.ModeEnforce, req: tokenRequest{method: http.MethodPost, path: "/api/service-accounts", body: `{`, jwt: tokenTestJWT}, wantStatus: http.StatusBadRequest},
		{name: "enforce rejects asserted create", mode: auth.ModeEnforce, req: tokenRequest{method: http.MethodPost, path: "/api/service-accounts", body: `{"name":"ci-bot"}`, asserted: tokenTestEmail}, wantStatus: http.StatusUnauthorized},
		{name: "shadow asserted email cannot create", mode: auth.ModeShadow, req: tokenRequest{method: http.MethodPost, path: "/api/service-accounts", body: `{"name":"ci-bot"}`, asserted: tokenTestEmail}, wantStatus: http.StatusForbidden},
		{name: "shadow asserted email cannot list", mode: auth.ModeShadow, req: tokenRequest{method: http.MethodGet, path: "/api/service-accounts", asserted: tokenTestEmail}, wantStatus: http.StatusForbidden},
		{name: "shadow proxy session can create", mode: auth.ModeShadow, req: tokenRequest{method: http.MethodPost, path: "/api/service-accounts", body: `{"name":"ci-bot"}`, jwt: tokenTestJWT}, wantStatus: http.StatusCreated},
		{name: "enforce lists for a session", mode: auth.ModeEnforce, req: tokenRequest{method: http.MethodGet, path: "/api/service-accounts", jwt: tokenTestJWT}, wantStatus: http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, _ := newServiceAccountTestEcho(t, tt.mode)
			expectStatus(t, doTokenRequest(t, e, tt.req), tt.wantStatus)
		})
	}

	t.Run("manager validation", func(t *testing.T) {
		e, _ := newServiceAccountTestEcho(t, auth.ModeEnforce)
		expectStatus(t, doTokenRequest(t, e, tokenRequest{method: http.MethodPost, path: "/api/service-accounts", body: `{"name":"ci-bot"}`, jwt: tokenTestJWT}), http.StatusCreated)
		for _, body := range []string{`{"email":""}`, `{"email":"not-an-email"}`, `{"email":"other-bot@` + saDomain + `"}`} {
			rec := doTokenRequest(t, e, tokenRequest{method: http.MethodPost, path: "/api/service-accounts/ci-bot/managers", body: body, jwt: tokenTestJWT})
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("add manager %s status = %d, want 400: %s", body, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("key validation", func(t *testing.T) {
		e, _ := newServiceAccountTestEcho(t, auth.ModeEnforce)
		expectStatus(t, doTokenRequest(t, e, tokenRequest{method: http.MethodPost, path: "/api/service-accounts", body: `{"name":"ci-bot"}`, jwt: tokenTestJWT}), http.StatusCreated)
		for _, body := range []string{`{"name":""}`, `{"name":"x","expires_in_days":-1}`, `{"name":"x","expires_in_days":4000}`} {
			rec := doTokenRequest(t, e, tokenRequest{method: http.MethodPost, path: "/api/service-accounts/ci-bot/tokens", body: body, jwt: tokenTestJWT})
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("mint %s status = %d, want 400: %s", body, rec.Code, rec.Body.String())
			}
		}
		expectStatus(t, doTokenRequest(t, e, tokenRequest{method: http.MethodDelete, path: "/api/service-accounts/ci-bot/tokens/" + strings.Repeat("a", 64), jwt: tokenTestJWT}), http.StatusNotFound)
	})
}

// TestServiceAccountKeyCannotManageAccounts checks the containment property:
// a leaked key can write as the account but can't create accounts, change
// managers or mint and revoke keys.
func TestServiceAccountKeyCannotManageAccounts(t *testing.T) {
	e, _ := newServiceAccountTestEcho(t, auth.ModeEnforce)
	expectStatus(t, doTokenRequest(t, e, tokenRequest{method: http.MethodPost, path: "/api/service-accounts", body: `{"name":"ci-bot"}`, jwt: tokenTestJWT}), http.StatusCreated)
	minted := doTokenRequest(t, e, tokenRequest{method: http.MethodPost, path: "/api/service-accounts/ci-bot/tokens", body: `{"name":"job"}`, jwt: tokenTestJWT})
	var key createServiceAccountTokenResponse
	mustDecode(t, minted, &key)

	for _, r := range []tokenRequest{
		{method: http.MethodPost, path: "/api/service-accounts", body: `{"name":"another-bot"}`},
		{method: http.MethodGet, path: "/api/service-accounts"},
		{method: http.MethodGet, path: "/api/service-accounts/ci-bot"},
		{method: http.MethodPost, path: "/api/service-accounts/ci-bot/managers", body: `{"email":"attacker@example.com"}`},
		{method: http.MethodPost, path: "/api/service-accounts/ci-bot/tokens", body: `{"name":"chained"}`},
		{method: http.MethodDelete, path: "/api/service-accounts/ci-bot/tokens/" + key.ID},
		{method: http.MethodDelete, path: "/api/service-accounts/ci-bot"},
		{method: http.MethodPost, path: "/api/tokens", body: `{"name":"personal"}`},
	} {
		r.bearer = key.Token
		if rec := doTokenRequest(t, e, r); rec.Code != http.StatusForbidden {
			t.Fatalf("key %s %s status = %d, want 403: %s", r.method, r.path, rec.Code, rec.Body.String())
		}
	}
}

// TestAssertedServiceAccountEmailIsIgnored checks that nobody can write as an
// account by sending its address: the value is dropped before handlers see it.
func TestAssertedServiceAccountEmailIsIgnored(t *testing.T) {
	const botEmail = "ci-reports@" + saDomain
	tests := []struct {
		name       string
		mode       auth.Mode
		req        tokenRequest
		wantStatus int
		wantEmail  string
	}{
		{name: "shadow write with only the account address", mode: auth.ModeShadow, req: tokenRequest{method: http.MethodPost, path: "/_test/whoami", asserted: botEmail}, wantStatus: http.StatusBadRequest},
		{name: "shadow write with a session falls back to the person", mode: auth.ModeShadow, req: tokenRequest{method: http.MethodPost, path: "/_test/whoami", asserted: botEmail, jwt: tokenTestJWT}, wantStatus: http.StatusOK, wantEmail: tokenTestEmail},
		{name: "enforce write with only the account address", mode: auth.ModeEnforce, req: tokenRequest{method: http.MethodPost, path: "/_test/whoami", asserted: botEmail}, wantStatus: http.StatusUnauthorized},
		{name: "enforce write with a session uses the person", mode: auth.ModeEnforce, req: tokenRequest{method: http.MethodPost, path: "/_test/whoami", asserted: botEmail, jwt: tokenTestJWT}, wantStatus: http.StatusOK, wantEmail: tokenTestEmail},
		{name: "uppercase address is still reserved", mode: auth.ModeShadow, req: tokenRequest{method: http.MethodPost, path: "/_test/whoami", asserted: "CI-Reports@SERVICE-ACCOUNTS.INVALID"}, wantStatus: http.StatusBadRequest},
		{name: "ordinary asserted email still works in shadow", mode: auth.ModeShadow, req: tokenRequest{method: http.MethodPost, path: "/_test/whoami", asserted: "ana@example.com"}, wantStatus: http.StatusOK, wantEmail: "ana@example.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, store := newServiceAccountTestEcho(t, tt.mode)
			rec := doTokenRequest(t, e, tt.req)
			expectStatus(t, rec, tt.wantStatus)
			if tt.wantStatus == http.StatusOK && rec.Body.String() != tt.wantEmail {
				t.Fatalf("acted as %q, want %q", rec.Body.String(), tt.wantEmail)
			}
			if got, _ := store.ListOwnedUploads(t.Context(), botEmail); len(got) != 0 {
				t.Fatalf("account has uploads %+v", got)
			}
		})
	}

	t.Run("off mode upload with the account address", func(t *testing.T) {
		srv, store := newTestServer()
		resolver, err := auth.NewResolver(auth.ModeOff, auth.EnforceWrites, auth.Sources{ServiceAccountDomain: saDomain})
		if err != nil {
			t.Fatal(err)
		}
		srv.identity = resolver
		e := echo.New()
		registerRoutes(e, srv)
		req := createMultipartRequest(t, "report.txt", []byte("forged"), "forged-report")
		req.Header.Set(troveUserEmailHeader, botEmail)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		expectStatus(t, rec, http.StatusBadRequest)
		if _, err := store.Metadata(t.Context(), "forged-report"); err == nil {
			t.Fatal("upload with a reserved asserted email was stored")
		}
	})

	t.Run("cookie with the account address", func(t *testing.T) {
		e, _ := newServiceAccountTestEcho(t, auth.ModeShadow)
		req := httptest.NewRequest(http.MethodPost, "/_test/whoami", nil)
		req.AddCookie(&http.Cookie{Name: troveUserEmailCookie, Value: botEmail})
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		expectStatus(t, rec, http.StatusBadRequest)
	})
}

func TestServiceAccountRoutesAbsentWhenDisabled(t *testing.T) {
	// Tokens enabled, service accounts not.
	e := newTokenTestEcho(t, auth.ModeEnforce)
	for _, r := range []tokenRequest{
		{method: http.MethodGet, path: "/api/service-accounts", jwt: tokenTestJWT},
		{method: http.MethodPost, path: "/api/service-accounts", body: `{"name":"ci-bot"}`, jwt: tokenTestJWT},
		{method: http.MethodGet, path: "/api/service-accounts/ci-bot", jwt: tokenTestJWT},
		{method: http.MethodPost, path: "/api/service-accounts/ci-bot/tokens", body: `{"name":"x"}`, jwt: tokenTestJWT},
	} {
		if rec := doTokenRequest(t, e, r); rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s registered while disabled: status %d", r.method, r.path, rec.Code)
		}
	}
	// And with everything off.
	srv, _ := newTestServer()
	rec := doTokenRequest(t, newTestEcho(srv), tokenRequest{method: http.MethodGet, path: "/api/service-accounts"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestServiceAccountRoutesNotExposedAsMCPTools(t *testing.T) {
	e, _ := newServiceAccountTestEcho(t, auth.ModeEnforce)
	if err := mountMCP(e); err != nil {
		t.Fatalf("mountMCP: %v", err)
	}
	h := mcpHeaders{jwt: tokenTestJWT}
	initRec := mcpPost(t, e, h, "", map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2024-11-05", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "1"}},
	})
	expectStatus(t, initRec, http.StatusOK)
	list := mcpPost(t, e, h, initRec.Header().Get("Mcp-Session-Id"), map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": map[string]any{}})
	expectStatus(t, list, http.StatusOK)
	body := list.Body.String()
	if !strings.Contains(body, "api_artifacts") {
		t.Fatalf("tools/list returned no artifact tools, so this check proves nothing: %s", body)
	}
	for _, forbidden := range []string{"service_accounts", "service-accounts", "api_tokens"} {
		if strings.Contains(body, forbidden) {
			t.Errorf("tools/list exposes %q", forbidden)
		}
	}
}

func TestIdentityLogsPrincipalKind(t *testing.T) {
	e, _ := newServiceAccountTestEcho(t, auth.ModeEnforce)
	expectStatus(t, doTokenRequest(t, e, tokenRequest{method: http.MethodPost, path: "/api/service-accounts", body: `{"name":"ci-bot"}`, jwt: tokenTestJWT}), http.StatusCreated)
	var key createServiceAccountTokenResponse
	mustDecode(t, doTokenRequest(t, e, tokenRequest{method: http.MethodPost, path: "/api/service-accounts/ci-bot/tokens", body: `{"name":"job"}`, jwt: tokenTestJWT}), &key)

	var logs strings.Builder
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	doTokenRequest(t, e, tokenRequest{method: http.MethodPost, path: "/_test/whoami", bearer: key.Token})
	doTokenRequest(t, e, tokenRequest{method: http.MethodPost, path: "/_test/whoami", jwt: tokenTestJWT})
	doTokenRequest(t, e, tokenRequest{method: http.MethodGet, path: "/healthz"})

	// One identity line per request, in request order.
	var identity []string
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "request identity") {
			identity = append(identity, line)
		}
	}
	if len(identity) != 3 {
		t.Fatalf("identity lines = %d, want 3:\n%s", len(identity), logs.String())
	}
	wantKinds := []string{"principal_kind=service_account", "principal_kind=user", "principal_kind=none"}
	wantEmails := []string{`user_email="ci-bot@` + saDomain + `"`, `user_email="` + tokenTestEmail + `"`, `user_email=""`}
	for i, line := range identity {
		if !strings.Contains(line, wantKinds[i]) || !strings.Contains(line, wantEmails[i]) {
			t.Errorf("identity line %d = %q, want %s and %s", i, line, wantKinds[i], wantEmails[i])
		}
	}
	if strings.Contains(logs.String(), key.Token) {
		t.Error("logs contain the key plaintext")
	}
}
