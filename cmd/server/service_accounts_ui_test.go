package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gametimesf/open-trove/auth"
	"github.com/gametimesf/open-trove/storage"
	"github.com/gametimesf/open-trove/storage/fake"
	"github.com/labstack/echo/v4"
)

// failingAccountStore fails account listing, the way a storage outage would.
type failingAccountStore struct{ *fake.Store }

func (failingAccountStore) ListManagedServiceAccounts(context.Context, string) ([]auth.ServiceAccount, error) {
	return nil, errors.New("storage unavailable")
}

// failingUploadsStore fails the owned-uploads listing for service account
// addresses only, so the page's own upload list still loads.
type failingUploadsStore struct{ *fake.Store }

func (f failingUploadsStore) ListOwnedUploads(ctx context.Context, owner string) ([]storage.ActivityRecord, error) {
	if strings.HasSuffix(owner, "@"+saDomain) {
		return nil, errors.New("storage unavailable")
	}
	return f.Store.ListOwnedUploads(ctx, owner)
}

func getMine(t *testing.T, e *echo.Echo, jwt, asserted string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/mine", nil)
	if jwt != "" {
		req.Header.Set(auth.CloudflareAccessHeader, jwt)
	}
	if asserted != "" {
		req.Header.Set(troveUserEmailHeader, asserted)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func createAccount(t *testing.T, e *echo.Echo, jwt, body string) {
	t.Helper()
	expectStatus(t, doTokenRequest(t, e, tokenRequest{method: http.MethodPost, path: "/api/service-accounts", body: body, jwt: jwt}), http.StatusCreated)
}

func TestMyTroveServiceAccountsShowManagedAccountsAndUploads(t *testing.T) {
	e, store := newServiceAccountTestEcho(t, auth.ModeEnforce)
	createAccount(t, e, tokenTestJWT, `{"name":"ci-reports","description":"nightly reports"}`)
	createAccount(t, e, benTestJWT, `{"name":"ben-only","description":"not yours"}`)
	// Twelve uploads, the newest being slug-11; only ten show, newest first.
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 12; i++ {
		record := storage.ActivityRecord{Slug: fmt.Sprintf("slug-%02d", i), Filename: fmt.Sprintf("file-%02d.txt", i), At: base.Add(time.Duration(i) * time.Hour).Format(time.RFC3339Nano)}
		if err := store.RecordOwnedUpload(t.Context(), "ci-reports@"+saDomain, record); err != nil {
			t.Fatal(err)
		}
	}

	rec := getMine(t, e, tokenTestJWT, "")
	expectStatus(t, rec, http.StatusOK)
	body := rec.Body.String()
	for _, want := range []string{"Service accounts", "sa-create-form", `data-name="ci-reports"`, "ci-reports@" + saDomain, "nightly reports", `href="/slug-11"`, `href="/slug-02"`, "Authorization: Bearer"} {
		if !strings.Contains(body, want) {
			t.Errorf("page missing %q", want)
		}
	}
	if strings.Contains(body, `href="/slug-01"`) || strings.Contains(body, `href="/slug-00"`) {
		t.Error("page lists more than ten uploads")
	}
	if strings.Index(body, `href="/slug-11"`) > strings.Index(body, `href="/slug-10"`) {
		t.Error("uploads are not newest first")
	}
	if strings.Contains(body, "ben-only") {
		t.Error("page shows an account the viewer does not manage")
	}
}

func TestMyTroveServiceAccountsNeedVerifiedSignIn(t *testing.T) {
	e, _ := newServiceAccountTestEcho(t, auth.ModeShadow)
	createAccount(t, e, tokenTestJWT, `{"name":"ci-reports"}`)

	rec := getMine(t, e, "", tokenTestEmail)
	expectStatus(t, rec, http.StatusOK)
	body := rec.Body.String()
	if !strings.Contains(body, "Service accounts") || !strings.Contains(body, "manage service accounts") {
		t.Error("asserted-only identity should see the sign-in line")
	}
	for _, unwanted := range []string{"sa-create-form", "ci-reports", `class="sa-card"`} {
		if strings.Contains(body, unwanted) {
			t.Errorf("asserted-only identity sees %q", unwanted)
		}
	}
}

func TestMyTroveServiceAccountsHiddenWhenDisabled(t *testing.T) {
	e := newTokenTestEcho(t, auth.ModeShadow)
	rec := getMine(t, e, tokenTestJWT, "")
	expectStatus(t, rec, http.StatusOK)
	if strings.Contains(rec.Body.String(), "Service accounts") || strings.Contains(rec.Body.String(), "sa-create-form") {
		t.Error("service accounts section rendered while disabled")
	}
	if !strings.Contains(rec.Body.String(), "API tokens") {
		t.Error("tokens section should still render")
	}
}

func TestMyTroveServiceAccountFailuresStayInline(t *testing.T) {
	tests := []struct {
		name string
		wrap func(*fake.Store) (auth.ServiceAccountRepository, storage.Store)
	}{
		{"listing accounts", func(s *fake.Store) (auth.ServiceAccountRepository, storage.Store) {
			return failingAccountStore{s}, s
		}},
		{"listing uploads", func(s *fake.Store) (auth.ServiceAccountRepository, storage.Store) {
			return s, failingUploadsStore{s}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, store := newServiceAccountTestEcho(t, auth.ModeEnforce)
			createAccount(t, e, tokenTestJWT, `{"name":"ci-reports"}`)
			srv, _ := newTestServer()
			repo, serverStore := tt.wrap(store)
			srv.store = serverStore
			srv.tokens = auth.NewTokenService(store)
			srv.serviceAccounts = auth.NewServiceAccountService(repo, srv.tokens, saDomain)
			resolver, err := auth.NewResolver(auth.ModeEnforce, auth.EnforceWrites, auth.Sources{
				Proxy: multiProxy{tokenTestJWT: tokenTestEmail}, Tokens: srv.tokens, ServiceAccountDomain: saDomain,
			})
			if err != nil {
				t.Fatal(err)
			}
			srv.identity = resolver
			failing := newTestEcho(srv)

			rec := getMine(t, failing, tokenTestJWT, "")
			expectStatus(t, rec, http.StatusOK)
			body := rec.Body.String()
			for _, want := range []string{serviceAccountsLoadError, "My Uploads", "API tokens", "sa-create-form"} {
				if !strings.Contains(body, want) {
					t.Errorf("page missing %q", want)
				}
			}
			if strings.Contains(body, `class="sa-card"`) {
				t.Error("failed listing still rendered account cards")
			}
		})
	}
}

func TestMyTroveServiceAccountTextIsEscaped(t *testing.T) {
	e, store := newServiceAccountTestEcho(t, auth.ModeEnforce)
	const evil = `<script>alert("desc")</script>`
	createAccount(t, e, tokenTestJWT, `{"name":"ci-reports","description":"<script>alert(\"desc\")</script>"}`)
	record := storage.ActivityRecord{Slug: "doc", Filename: `<img src=x onerror=alert(1)>.txt`, At: time.Now().UTC().Format(time.RFC3339Nano)}
	if err := store.RecordOwnedUpload(t.Context(), "ci-reports@"+saDomain, record); err != nil {
		t.Fatal(err)
	}
	rec := getMine(t, e, tokenTestJWT, "")
	expectStatus(t, rec, http.StatusOK)
	body := rec.Body.String()
	if strings.Contains(body, evil) || strings.Contains(body, "<img src=x") {
		t.Fatal("service account text is not escaped")
	}
	if !strings.Contains(body, "&lt;script&gt;alert(") {
		t.Fatal("escaped description missing")
	}
}

// TestServiceAccountManagerPathWithPlusAddress guards the path the page's
// Remove button builds: the address left as is.
func TestServiceAccountManagerPathWithPlusAddress(t *testing.T) {
	e, _ := newServiceAccountTestEcho(t, auth.ModeEnforce)
	createAccount(t, e, tokenTestJWT, `{"name":"ci-reports"}`)
	expectStatus(t, doTokenRequest(t, e, tokenRequest{method: http.MethodPost, path: "/api/service-accounts/ci-reports/managers", body: `{"email":"ben+ci@example.com"}`, jwt: tokenTestJWT}), http.StatusOK)
	expectStatus(t, doTokenRequest(t, e, tokenRequest{method: http.MethodDelete, path: "/api/service-accounts/ci-reports/managers/ben+ci@example.com", jwt: tokenTestJWT}), http.StatusOK)
}
