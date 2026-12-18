package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gametimesf/open-trove/storage"
	"github.com/gametimesf/open-trove/storage/fake"
)

type staticSource []entry

func (s staticSource) List(context.Context) ([]entry, error) { return s, nil }

func seed(t *testing.T) (*fake.Store, staticSource) {
	t.Helper()
	ctx := context.Background()
	store := fake.NewStore()
	put := func(slug, owner string) {
		opts := storage.PutOptions{ContentType: "text/plain", Filename: slug + ".txt", OwnerEmail: owner}
		if err := store.Put(ctx, slug, strings.NewReader("x"), opts); err != nil {
			t.Fatal(err)
		}
	}
	put("alpha", "Owner@Example.com")
	put("bravo", "owner@example.com")
	put("ownerless", "")
	if err := store.PutSiteManifest(ctx, "site-one", &storage.SiteManifest{Entry: "index.html", OwnerEmail: "other@example.com"}); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	return store, staticSource{
		{Key: "alpha", LastModified: old},
		{Key: "bravo", LastModified: old.Add(time.Hour)},
		{Key: "ownerless", LastModified: old},
		{Key: "_sites/site-one.json", LastModified: old},
		{Key: "gone", LastModified: old},
	}
}

// wantIncomplete asserts the seeded "gone" key made the run report failure.
func wantIncomplete(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, errIncomplete) {
		t.Fatalf("err = %v, want errIncomplete", err)
	}
}

func TestRunDryRunWritesNothing(t *testing.T) {
	store, src := seed(t)
	sum, err := run(t.Context(), src, store, false, 2)
	wantIncomplete(t, err)
	if sum.Scanned != 5 || sum.WithOwner != 3 || sum.NoOwner != 1 || sum.Errors != 1 || sum.Written != 0 {
		t.Fatalf("summary = %+v", sum)
	}
	got, _ := store.ListOwnedUploads(t.Context(), "owner@example.com")
	if len(got) != 0 {
		t.Fatalf("dry run wrote %+v", got)
	}
	var out bytes.Buffer
	printSummary(&out, sum, false)
	if strings.Contains(out.String(), "@") {
		t.Fatalf("output leaks an email: %s", out.String())
	}
}

func TestRunApplyIsIdempotent(t *testing.T) {
	store, src := seed(t)
	var snapshots [2][]storage.ActivityRecord
	for i := range snapshots {
		sum, err := run(t.Context(), src, store, true, 2)
		wantIncomplete(t, err)
		if sum.Written != 3 {
			t.Fatalf("run %d summary = %+v", i, sum)
		}
		snapshots[i], _ = store.ListOwnedUploads(t.Context(), "owner@example.com")
	}
	if len(snapshots[0]) != 2 || len(snapshots[1]) != 2 {
		t.Fatalf("want 2 uploads, got %+v then %+v", snapshots[0], snapshots[1])
	}
	for _, r := range snapshots[1] {
		want := "2025-01-02T03:04:05Z"
		if r.Slug == "bravo" {
			want = "2025-01-02T04:04:05Z"
		}
		if r.At != want {
			t.Errorf("%s at = %s, want %s", r.Slug, r.At, want)
		}
	}
	site, _ := store.ListOwnedUploads(t.Context(), "other@example.com")
	if len(site) != 1 || site[0].Slug != "site-one" {
		t.Fatalf("site not recorded: %+v", site)
	}
}

func TestRunNeverMovesTimeBackwards(t *testing.T) {
	store, src := seed(t)
	live := storage.ActivityRecord{Slug: "alpha", At: "2026-06-01T00:00:00Z"}
	if err := store.RecordOwnedUpload(t.Context(), "owner@example.com", live); err != nil {
		t.Fatal(err)
	}
	_, err := run(t.Context(), src, store, true, 1)
	wantIncomplete(t, err)
	got, _ := store.ListOwnedUploads(t.Context(), "owner@example.com")
	for _, r := range got {
		if r.Slug == "alpha" && r.At != live.At {
			t.Fatalf("alpha moved to %s", r.At)
		}
	}
}

func TestRunSucceedsWhenEveryArtifactIsHandled(t *testing.T) {
	store, src := seed(t)
	clean := src[:len(src)-1] // drop the missing "gone" key
	sum, err := run(t.Context(), clean, store, true, 2)
	if err != nil {
		t.Fatalf("err = %v, summary = %+v", err, sum)
	}
	if sum.Errors != 0 || sum.Written != 3 {
		t.Fatalf("summary = %+v", sum)
	}
}

func TestIsArtifactKey(t *testing.T) {
	tests := []struct {
		key  string
		want bool
	}{
		{"slug", true},
		{"_users/a.json", false},
		{"_owners/a.json", false},
		{"_sites/my-site.json", true},
		{"_sites/nested/a.json", false},
		{"_sites/readme.txt", false},
		{"my-site/index.html", false},
		{"_prompt", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := isArtifactKey(tt.key); got != tt.want {
			t.Errorf("isArtifactKey(%q) = %v, want %v", tt.key, got, tt.want)
		}
	}
}
