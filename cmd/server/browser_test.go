//go:build browser

// Browser tests drive the real viewer pages in headless Chrome against an
// in-process server. Run them with `make browser-test` (in Docker) or
// `go test -tags browser ./cmd/server/` with Chrome or Chromium installed;
// CHROME_PATH selects a specific binary.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/gametimesf/open-trove/comments"
	"github.com/gametimesf/open-trove/notify"
	"github.com/gametimesf/open-trove/storage"
)

const browserTimeout = 10 * time.Second

// spaRouter is a minimal single-page app: links that start with "?" change
// the view with pushState, the way Storybook and similar apps route.
const spaRouter = `<script>
function render() {
  var p = new URLSearchParams(location.search).get('path');
  document.getElementById('view').textContent = p ? 'Story ' + p.split('/').pop() : 'Home';
}
document.querySelectorAll('a[href^="?"]').forEach(function(a) {
  a.addEventListener('click', function(e) {
    e.preventDefault();
    history.pushState({}, '', a.getAttribute('href'));
    render();
  });
});
addEventListener('popstate', render);
render();
</script>`

const spaNav = `<nav>
<a id="go-a" href="?path=/story/a">A</a>
<a id="go-b" href="?path=/story/b">B</a>
<a id="go-details" href="#details">Details</a>
<a id="go-other" href="other%20page.html">Other</a>
</nav>
<h1 id="view"></h1>
<section id="details" data-trove-id="details">Details</section>`

var browserSiteFiles = map[string]string{
	"index.html": `<!doctype html><html><head><title>App</title></head><body>` + spaNav + spaRouter + `</body></html>`,
	// legacy.html hides the Navigation API, so the viewer falls back to
	// watching history.pushState.
	"legacy.html": `<!doctype html><html><head><script>
Object.defineProperty(window, 'navigation', {value: undefined, configurable: true});
</script></head><body>` + spaNav + spaRouter + `</body></html>`,
	// redirect.html picks its first view on load, as Storybook does.
	"redirect.html": `<!doctype html><html><body>` + spaNav + `<script>
if (!location.search) history.replaceState({}, '', '?path=/story/first');
</script>` + spaRouter + `</body></html>`,
	"other page.html": `<!doctype html><html><body><h1 id="view">Other page</h1></body></html>`,
}

type browserHarness struct {
	t      *testing.T
	ctx    context.Context
	server *httptest.Server
}

func newBrowserHarness(t *testing.T) *browserHarness {
	t.Helper()
	srv, store := newTestServer()
	ctx := context.Background()
	for name, body := range browserSiteFiles {
		if err := store.PutSiteFile(ctx, "site", name, bytes.NewBufferString(body), "text/html; charset=utf-8"); err != nil {
			t.Fatalf("PutSiteFile(%s) error = %v", name, err)
		}
	}
	if err := store.PutSiteManifest(ctx, "site", &storage.SiteManifest{Entry: "index.html", FileCount: len(browserSiteFiles)}); err != nil {
		t.Fatalf("PutSiteManifest() error = %v", err)
	}
	server := httptest.NewServer(newTestEcho(srv))
	t.Cleanup(server.Close)
	srv.baseURL = server.URL

	options := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.WindowSize(1280, 900))
	if path := os.Getenv("CHROME_PATH"); path != "" {
		options = append(options, chromedp.ExecPath(path))
	}
	if os.Geteuid() == 0 {
		options = append(options, chromedp.NoSandbox) // Chrome refuses its sandbox as root in containers.
	}
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), options...)
	t.Cleanup(cancelAlloc)
	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)
	t.Cleanup(cancelBrowser)
	if err := chromedp.Do(browserCtx); err != nil {
		t.Fatalf("starting Chrome: %v", err)
	}
	return &browserHarness{t: t, ctx: browserCtx, server: server}
}

func (h *browserHarness) run(actions ...chromedp.Action[chromedp.Void]) {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(h.ctx, 4*browserTimeout)
	defer cancel()
	if err := chromedp.Do(ctx, actions...); err != nil {
		h.t.Fatal(err)
	}
}

func (h *browserHarness) open(path string) {
	h.t.Helper()
	h.run(chromedp.Navigate(h.server.URL + path))
}

// waitFor polls a JavaScript expression in the viewer until it is truthy.
func (h *browserHarness) waitFor(what, expression string) {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(h.ctx, browserTimeout)
	defer cancel()
	if _, err := chromedp.Run(ctx, chromedp.Poll[bool](expression, chromedp.WithPollingInterval(50*time.Millisecond))); err != nil {
		state, _ := chromedp.Run(h.ctx, chromedp.Evaluate[string](`location.href + " | frame: " + (function() {
			try { return document.getElementById('site-frame').contentWindow.location.href; } catch (e) { return String(e); }
		})() + " | resource: " + document.body.dataset.troveResource +
			" | comments: " + (document.getElementById('trove-comments-count') || {}).textContent +
			" | status: " + (document.getElementById('trove-comment-status') || {}).textContent`))
		h.t.Fatalf("waiting for %s: %v (viewer at %s)", what, err, state)
	}
}

// evaluate returns the value of a JavaScript expression in the viewer.
func evaluate[T any](h *browserHarness, expression string) T {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(h.ctx, browserTimeout)
	defer cancel()
	value, err := chromedp.Run(ctx, chromedp.Evaluate[T](expression))
	if err != nil {
		h.t.Fatalf("evaluating %s: %v", expression, err)
	}
	return value
}

// identify saves the reader's email the way the viewer's prompt does, so
// comments load without the prompt.
func (h *browserHarness) identify(email string) {
	h.t.Helper()
	h.open("/healthz")
	evaluate[bool](h, fmt.Sprintf(`(document.cookie = "trove_user_email=" + encodeURIComponent(%q) + "; Path=/", true)`, email))
}

// viewerURL is the viewer's address relative to the server.
func (h *browserHarness) viewerURL() string {
	h.t.Helper()
	return evaluate[string](h, `location.pathname + location.search + location.hash`)
}

func (h *browserHarness) waitForViewerURL(want string) {
	h.t.Helper()
	h.waitFor("viewer URL "+want, fmt.Sprintf(`location.pathname + location.search + location.hash === %q`, want))
}

func (h *browserHarness) waitForView(want string) {
	h.t.Helper()
	h.waitFor("framed view "+want, fmt.Sprintf(`(function() {
		var doc = document.getElementById('site-frame').contentDocument;
		var view = doc && doc.getElementById('view');
		return !!view && view.textContent === %q;
	})()`, want))
}

// clickInFrame clicks an element of the framed page.
func (h *browserHarness) clickInFrame(id string) {
	h.t.Helper()
	evaluate[bool](h, fmt.Sprintf(`(document.getElementById('site-frame').contentDocument.getElementById(%q).click(), true)`, id))
}

func (h *browserHarness) createComment(body, resource string) string {
	h.t.Helper()
	return h.createAnchoredComment(body, map[string]string{"type": "file", "resource": resource})
}

func (h *browserHarness) createAnchoredComment(body string, anchor map[string]string) string {
	h.t.Helper()
	payload, _ := json.Marshal(map[string]any{"body": body, "anchor": anchor})
	req, err := http.NewRequest(http.MethodPost, h.server.URL+"/api/artifacts/site/comments", bytes.NewReader(payload))
	if err != nil {
		h.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(troveUserEmailHeader, testUserEmail)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	var created comments.Comment
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil || resp.StatusCode != http.StatusCreated {
		h.t.Fatalf("creating comment: status %d, %v", resp.StatusCode, err)
	}
	return created.ThreadID
}

func (h *browserHarness) listResources(location string) []string {
	h.t.Helper()
	resp, err := http.Get(h.server.URL + "/api/artifacts/site/comments?path=" + url.QueryEscape(location))
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	var listed CommentListResponse
	if err := json.NewDecoder(resp.Body).Decode(&listed); err != nil {
		h.t.Fatal(err)
	}
	resources := make([]string, 0, len(listed.Threads))
	for _, thread := range listed.Threads {
		resources = append(resources, thread.Root.Body+"@"+thread.Root.Anchor.Resource)
	}
	return resources
}

func TestBrowserSiteViewerAddressing(t *testing.T) {
	h := newBrowserHarness(t)

	t.Run("entry page keeps a bare URL", func(t *testing.T) {
		h.t = t
		h.open("/site")
		h.waitForView("Home")
		h.waitFor("resource reported", `document.body.dataset.troveResource === "index.html"`)
		if got := h.viewerURL(); got != "/site" {
			t.Fatalf("viewer URL = %q, want /site", got)
		}
	})

	t.Run("a link to a view opens it", func(t *testing.T) {
		h.t = t
		h.open("/site?page=index.html?path=/story/b")
		h.waitForView("Story b")
		h.waitForViewerURL("/site?page=index.html?path=/story/b")
	})

	t.Run("in-app navigation updates the viewer URL", func(t *testing.T) {
		h.t = t
		h.open("/site")
		h.waitForView("Home")
		h.clickInFrame("go-a")
		h.waitForViewerURL("/site?page=index.html?path=/story/a")
		h.waitFor("resource reported", `document.body.dataset.troveResource === "index.html?path=/story/a"`)
		h.run(chromedp.Reload())
		h.waitForView("Story a")
		h.waitForViewerURL("/site?page=index.html?path=/story/a")
	})

	t.Run("back returns to the previous view", func(t *testing.T) {
		h.t = t
		h.open("/site?page=index.html?path=/story/a")
		h.waitForView("Story a")
		h.clickInFrame("go-b")
		h.waitForViewerURL("/site?page=index.html?path=/story/b")
		h.run(chromedp.NavigateBack())
		h.waitForView("Story a")
		h.waitForViewerURL("/site?page=index.html?path=/story/a")
	})

	t.Run("fragment follows the view", func(t *testing.T) {
		h.t = t
		h.open("/site?page=index.html?path=/story/b")
		h.waitForView("Story b")
		h.clickInFrame("go-details")
		h.waitForViewerURL("/site?page=index.html?path=/story/b#details")
	})

	t.Run("without the Navigation API history changes still update the URL", func(t *testing.T) {
		h.t = t
		h.open("/site?page=legacy.html")
		h.waitForView("Home")
		if !evaluate[bool](h, `document.getElementById('site-frame').contentWindow.navigation === undefined`) {
			t.Fatal("legacy.html still exposes the Navigation API")
		}
		h.clickInFrame("go-b")
		h.waitForViewerURL("/site?page=legacy.html?path=/story/b")
	})

	t.Run("page file names are decoded", func(t *testing.T) {
		h.t = t
		h.open("/site")
		h.waitForView("Home")
		h.clickInFrame("go-other")
		h.waitForView("Other page")
		h.waitForViewerURL("/site?page=other%20page.html")
		h.waitFor("resource reported", `document.body.dataset.troveResource === "other page.html"`)
		open := evaluate[string](h, `document.getElementById('open-link').getAttribute('href')`)
		if want := h.server.URL + "/site/other%20page.html"; open != want {
			t.Fatalf("Open link = %q, want %q", open, want)
		}
	})

	t.Run("pages outside the site are refused", func(t *testing.T) {
		h.t = t
		h.open("/site?page=../other-artifact/index.html")
		h.waitForView("Home")
		h.waitForViewerURL("/site")
	})
}

func TestBrowserSiteComments(t *testing.T) {
	h := newBrowserHarness(t)
	h.identify(testUserEmail)
	storyA := "index.html?path=/story/a"
	threadA := h.createComment("on story a", storyA)

	t.Run("comments belong to the view", func(t *testing.T) {
		h.t = t
		h.open("/site?page=" + storyA)
		h.waitForView("Story a")
		h.waitFor("one comment on story a", `document.getElementById('trove-comments-count').textContent === "1"`)
		h.clickInFrame("go-b")
		h.waitFor("no comments on story b", `document.getElementById('trove-comments-count').textContent === "0"`)
	})

	t.Run("a notification link opens the thread on its view", func(t *testing.T) {
		h.t = t
		link := notify.CommentURL(h.server.URL, "site", storyA, threadA)
		h.run(chromedp.Navigate(link))
		h.waitForView("Story a")
		h.waitFor("linked thread shown", fmt.Sprintf(
			`!!document.querySelector('.trove-comment-thread--linked[data-thread-id=%q]')`, threadA))
		if !strings.Contains(h.viewerURL(), "comment="+threadA) {
			t.Fatalf("viewer URL %q lost the comment link", h.viewerURL())
		}
	})

	t.Run("an existing link still opens its thread when the page picks another view", func(t *testing.T) {
		h.t = t
		thread := h.createComment("before views had addresses", "redirect.html")
		h.open("/site?page=redirect.html&comment=" + url.QueryEscape(thread))
		h.waitForView("Story first")
		h.waitFor("linked thread shown", fmt.Sprintf(
			`!!document.querySelector('.trove-comment-thread--linked[data-thread-id=%q]')`, thread))
	})

	t.Run("an existing link focuses its target when the page picks another view", func(t *testing.T) {
		h.t = t
		thread := h.createAnchoredComment("details before views had addresses", map[string]string{
			"type": "element", "resource": "redirect.html", "stable_id": "details", "selector": `[data-trove-id="details"]`,
		})
		h.open("/site?page=redirect.html&comment=" + url.QueryEscape(thread))
		h.waitForView("Story first")
		h.waitFor("linked thread shown", fmt.Sprintf(
			`!!document.querySelector('.trove-comment-thread--linked[data-thread-id=%q]')`, thread))
		h.waitFor("target highlighted", `!document.getElementById('trove-comment-anchor-box').hidden`)
		if got := h.viewerURL(); !strings.HasPrefix(got, "/site?page=redirect.html?path=/story/first") {
			t.Fatalf("viewer URL = %q, want the page's chosen view", got)
		}
	})

	t.Run("a thread on a bare page opens that page from another view", func(t *testing.T) {
		h.t = t
		thread := h.createAnchoredComment("details on the home view", map[string]string{
			"type": "element", "resource": "index.html", "stable_id": "details", "selector": `[data-trove-id="details"]`,
		})
		h.open("/site?page=index.html?path=/story/b&comment=" + url.QueryEscape(thread))
		h.waitForView("Home")
		h.waitFor("resource reported", `document.body.dataset.troveResource === "index.html"`)
		h.waitFor("linked thread shown", fmt.Sprintf(
			`!!document.querySelector('.trove-comment-thread--linked[data-thread-id=%q]')`, thread))
		h.waitFor("target highlighted", `!document.getElementById('trove-comment-anchor-box').hidden`)
	})

	t.Run("a comment posted in the viewer records its view", func(t *testing.T) {
		h.t = t
		h.open("/site?page=index.html?path=/story/b")
		h.waitForView("Story b")
		h.waitFor("resource reported", `document.body.dataset.troveResource === "index.html?path=/story/b"`)
		h.run(chromedp.Click(chromedp.ID("trove-comments-toggle")))
		h.waitFor("comments drawer open", `document.body.classList.contains("trove-comments-open")`)
		h.run(
			chromedp.Sleep(400*time.Millisecond), // the drawer slides in
			chromedp.SendKeys(chromedp.ID("trove-comment-body"), "on story b"),
			chromedp.Click(chromedp.ID("trove-comment-submit")),
		)
		h.waitFor("comment posted", `document.getElementById('trove-comments-count').textContent === "1"`)
		got := h.listResources("index.html?path=/story/b")
		if len(got) != 1 || got[0] != "on story b@index.html?path=/story/b" {
			t.Fatalf("threads on story b = %v", got)
		}
	})
}
