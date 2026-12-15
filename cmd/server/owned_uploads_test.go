package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gametimesf/open-trove/auth"
	"github.com/labstack/echo/v4"
)

const cliOwner = "cli.owner@example.com"

func uploadAs(t *testing.T, e *echo.Echo, email, filename, slug string, content []byte) {
	t.Helper()
	req := createMultipartRequest(t, filename, content, slug)
	req.Header.Set(troveUserEmailHeader, email)
	res := httptest.NewRecorder()
	e.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("upload %s: status %d body %s", slug, res.Code, res.Body.String())
	}
}

func mineBody(t *testing.T, e *echo.Echo, configure func(*http.Request)) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/mine", nil)
	configure(req)
	res := httptest.NewRecorder()
	e.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("/mine status %d", res.Code)
	}
	return res.Body.String()
}

func uploadsSection(body string) string {
	section := strings.SplitN(body, "<h2>My Uploads</h2>", 2)[1]
	return strings.SplitN(section, "<h2>Recently Viewed</h2>", 2)[0]
}

func TestMineListsCLIUploadsByOwnerEmail(t *testing.T) {
	srv, _ := newTestServer()
	e := newTestEcho(srv)
	// CLI-style upload: email header, no trove_id cookie.
	uploadAs(t, e, cliOwner, "report.txt", "cli-report", []byte("hello"))

	tests := []struct {
		name      string
		configure func(*http.Request)
		want      bool
	}{
		{"fresh browser with email header", func(r *http.Request) { r.Header.Set(troveUserEmailHeader, cliOwner) }, true},
		{"fresh browser with email cookie", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: troveUserEmailCookie, Value: cliOwner}) }, true},
		{"different email", func(r *http.Request) { r.Header.Set(troveUserEmailHeader, "someone.else@example.com") }, false},
		{"no email", func(r *http.Request) {}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := strings.Contains(uploadsSection(mineBody(t, e, tt.configure)), `href="/cli-report"`)
			if got != tt.want {
				t.Fatalf("listed = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMineMergesCookieAndOwnerUploadsWithoutDuplicates(t *testing.T) {
	srv, _ := newTestServer()
	e := newTestEcho(srv)
	uid := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	// Browser upload: cookie and email both present, so it lands in both manifests.
	req := createMultipartRequest(t, "b.txt", []byte("b"), "browser-file")
	req.Header.Set(troveUserEmailHeader, cliOwner)
	req.AddCookie(&http.Cookie{Name: "trove_id", Value: uid})
	e.ServeHTTP(httptest.NewRecorder(), req)
	uploadAs(t, e, cliOwner, "c.txt", "cli-file", []byte("c"))

	body := uploadsSection(mineBody(t, e, func(r *http.Request) {
		r.Header.Set(troveUserEmailHeader, cliOwner)
		r.AddCookie(&http.Cookie{Name: "trove_id", Value: uid})
	}))
	if n := strings.Count(body, `href="/browser-file"`); n != 1 {
		t.Fatalf("browser-file listed %d times", n)
	}
	if !strings.Contains(body, `href="/cli-file"`) {
		t.Fatal("cli-file missing")
	}
}

func TestMineListsSiteUploadsByOwnerEmail(t *testing.T) {
	srv, _ := newTestServer()
	e := newTestEcho(srv)
	archive := createZIP(t, map[string][]byte{"index.html": []byte("<html></html>")})
	req := createMultipartRequest(t, "site.zip", archive, "cli-site")
	req.Header.Set(troveUserEmailHeader, cliOwner)
	res := httptest.NewRecorder()
	e.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("site upload status %d: %s", res.Code, res.Body.String())
	}
	body := uploadsSection(mineBody(t, e, func(r *http.Request) { r.Header.Set(troveUserEmailHeader, cliOwner) }))
	if !strings.Contains(body, `href="/cli-site"`) {
		t.Fatalf("site not listed: %s", body)
	}
}

func TestMineEnforceListsOnlyVerifiedOwner(t *testing.T) {
	const verified = "verified@example.com"
	resolver, err := auth.NewResolver(auth.ModeEnforce, auth.EnforceWrites, auth.Sources{Proxy: fakeProxy{token: "good-jwt", email: verified}})
	if err != nil {
		t.Fatal(err)
	}
	srv, store := newTestServer()
	srv.identity = resolver
	e := newTestEcho(srv)
	// Record as the verified owner would have (writes are verified in enforce).
	uploadWithJWT := createMultipartRequest(t, "v.txt", []byte("v"), "verified-file")
	uploadWithJWT.Header.Set(auth.CloudflareAccessHeader, "good-jwt")
	res := httptest.NewRecorder()
	e.ServeHTTP(res, uploadWithJWT)
	if res.Code != http.StatusOK {
		t.Fatalf("verified upload status %d: %s", res.Code, res.Body.String())
	}
	if got, _ := store.ListOwnedUploads(t.Context(), verified); len(got) != 1 {
		t.Fatalf("owner manifest = %+v", got)
	}

	tests := []struct {
		name      string
		configure func(*http.Request)
		want      bool
	}{
		{"asserted email only is not trusted", func(r *http.Request) { r.Header.Set(troveUserEmailHeader, verified) }, false},
		{"asserted cookie only is not trusted", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: troveUserEmailCookie, Value: verified}) }, false},
		{"verified principal lists it", func(r *http.Request) { r.Header.Set(auth.CloudflareAccessHeader, "good-jwt") }, true},
		{"verified wins over another asserted email", func(r *http.Request) {
			r.Header.Set(auth.CloudflareAccessHeader, "good-jwt")
			r.Header.Set(troveUserEmailHeader, "other@example.com")
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := strings.Contains(uploadsSection(mineBody(t, e, tt.configure)), `href="/verified-file"`)
			if got != tt.want {
				t.Fatalf("listed = %v, want %v", got, tt.want)
			}
		})
	}
}
