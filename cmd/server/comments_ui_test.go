package main

import (
	"bytes"
	"context"
	"github.com/gametimesf/open-trove/storage"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCommentAssetsAreServed(t *testing.T) {
	srv, _ := newTestServer()
	e := newTestEcho(srv)

	tests := []struct {
		path        string
		contentType string
		contains    []string
	}{
		{
			path:        "/_trove/comments.js",
			contentType: "text/javascript",
			contains: []string{
				"data-trove-id",
				"getSelection",
				"/api/artifacts/",
				"trove:resource-change",
				"currentTarget.element.contains(element)",
				"/resolution",
				"Write a reply",
				`item.addEventListener("click"`,
				`event.target.closest("button, a, input, textarea, select, form")`,
				"Collapse thread",
				"trove-comment-thread__summary",
				"event.metaKey || event.ctrlKey",
				"submitForm.requestSubmit(submitButton)",
				"addSubmitShortcut(textarea, form, submit)",
				"addSubmitShortcut(replyBody, replyForm, replySubmit)",
				`URLSearchParams(window.location.search).get("comment")`,
				"trove-comment-thread--linked",
				"That comment is no longer available.",
				"container: containerID(element)",
				"container: containerID(range.startContainer)",
				"await revealContainer(anchor.container)",
				"location.hash = id",
				`win.addEventListener("hashchange"`,
				`query.set("pages", "all")`,
				"pendingFocus = comment",
				"frame.contentWindow.location.hash = window.location.hash",
				"openLinkedThread();",
			},
		},
		{
			path:        "/_trove/site-viewer.js",
			contentType: "text/javascript",
			contains: []string{
				"trove:resource-change",
				`addEventListener("currententrychange", sync)`,
				`["pushState", "replaceState"]`,
				"window.TroveSiteViewer",
			},
		},
		{
			path:        "/_trove/comments.css",
			contentType: "text/css",
			contains: []string{
				".trove-comments-drawer",
				".trove-comments-open",
				"grid-template-columns",
				".trove-comment-thread__summary",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Content-Type"); !strings.Contains(got, tt.contentType) {
				t.Fatalf("Content-Type = %q, want %q", got, tt.contentType)
			}
			for _, want := range tt.contains {
				if !strings.Contains(rec.Body.String(), want) {
					t.Errorf("asset does not contain %q", want)
				}
			}
		})
	}
}

func TestEveryViewerRendersCommentChrome(t *testing.T) {
	tests := []struct {
		name        string
		filename    string
		contentType string
		data        string
	}{
		{name: "HTML", filename: "report.html", contentType: "text/html; charset=utf-8", data: "<h1>Report</h1>"},
		{name: "text", filename: "report.txt", contentType: "text/plain; charset=utf-8", data: "Report"},
		{name: "image", filename: "image.png", contentType: "image/png", data: "not-a-real-image"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, store := newTestServer()
			if err := store.Put(context.Background(), "artifact", bytes.NewBufferString(tt.data), storage.PutOptions{ContentType: tt.contentType, Filename: tt.filename, CustomSlug: true, Overwrite: false}); err != nil {
				t.Fatalf("Put() error = %v", err)
			}
			e := newTestEcho(srv)
			req := httptest.NewRequest(http.MethodGet, "/artifact", nil)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
			for _, want := range []string{
				`id="trove-comments-toggle"`,
				`id="trove-comments-drawer"`,
				`id="trove-comments-list"`,
				`id="trove-comment-form"`,
				`id="trove-comments-show-resolved"`,
				`data-trove-slug="artifact"`,
				`/_trove/comments.css`,
				`/_trove/comments.js`,
			} {
				if !strings.Contains(rec.Body.String(), want) {
					t.Errorf("viewer does not contain %q", want)
				}
			}
		})
	}
}

func TestSiteViewerRendersCommentChrome(t *testing.T) {
	srv, store := newTestServer()
	if err := store.PutSiteManifest(t.Context(), "site", &storage.SiteManifest{Entry: "index.html", FileCount: 1}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSiteFile(context.Background(), "site", "index.html", bytes.NewBufferString("<h1>Home</h1>"), "text/html; charset=utf-8"); err != nil {
		t.Fatalf("PutSiteFile() error = %v", err)
	}
	e := newTestEcho(srv)
	req := httptest.NewRequest(http.MethodGet, "/site", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{
		`id="trove-comments-toggle"`,
		`id="trove-comments-drawer"`,
		`data-trove-resource=""`,
		`data-trove-base-url="http://localhost:8080"`,
		`id="trove-comments-show-resolved"`,
		`id="trove-comments-all-pages"`,
		`<script src="/_trove/site-viewer.js"></script>
<script src="/_trove/comments.js"></script>`,
	} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("site viewer does not contain %q", want)
		}
	}
}

func TestViewersSupportDeepLinks(t *testing.T) {
	tests := []struct {
		name, filename, contentType string
		want                        []string
	}{
		{name: "html passes #id to the document", filename: "deck.html", contentType: "text/html; charset=utf-8",
			want: []string{`id="doc-frame"`, `frame.src = frame.getAttribute('src') + window.location.hash`}},
		{name: "markdown headings get ids", filename: "notes.md", contentType: "text/markdown; charset=utf-8",
			want: []string{`renderer.heading = function(token)`, `'<h' + token.depth + ' id="' + id + '">'`, `target.scrollIntoView`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, store := newTestServer()
			if err := store.Put(context.Background(), "doc", bytes.NewBufferString("# x"), storage.PutOptions{ContentType: tt.contentType, Filename: tt.filename, CustomSlug: true}); err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			newTestEcho(srv).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/doc", nil))
			for _, want := range tt.want {
				if !strings.Contains(rec.Body.String(), want) {
					t.Errorf("viewer does not contain %q", want)
				}
			}
		})
	}
}
