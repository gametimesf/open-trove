package fake

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/gametimesf/open-trove/auth"
	"github.com/gametimesf/open-trove/storage"
)

func TestPutAndGet(t *testing.T) {
	store := NewStore()
	ctx := context.Background()

	err := store.Put(ctx, "test-slug", bytes.NewReader([]byte("hello")), storage.PutOptions{ContentType: "text/plain", Filename: "hello.txt", CustomSlug: false, Overwrite: false})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}

	body, meta, err := store.Get(ctx, "test-slug", "")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer body.Close()

	data, _ := io.ReadAll(body)
	if string(data) != "hello" {
		t.Errorf("expected body 'hello', got %q", string(data))
	}
	if meta.ContentType != "text/plain" {
		t.Errorf("expected content type 'text/plain', got %q", meta.ContentType)
	}
	if meta.Filename != "hello.txt" {
		t.Errorf("expected filename 'hello.txt', got %q", meta.Filename)
	}
}

func TestPutConflict(t *testing.T) {
	store := NewStore()
	ctx := context.Background()

	err := store.Put(ctx, "test", bytes.NewReader([]byte("a")), storage.PutOptions{ContentType: "text/plain", Filename: "a.txt", CustomSlug: false, Overwrite: false})
	if err != nil {
		t.Fatalf("first Put: %v", err)
	}

	err = store.Put(ctx, "test", bytes.NewReader([]byte("b")), storage.PutOptions{ContentType: "text/plain", Filename: "b.txt", CustomSlug: false, Overwrite: false})
	if err != storage.ErrSlugConflict {
		t.Errorf("expected ErrSlugConflict, got %v", err)
	}
}

func TestPutOverwrite(t *testing.T) {
	store := NewStore()
	ctx := context.Background()

	err := store.Put(ctx, "test", bytes.NewReader([]byte("a")), storage.PutOptions{ContentType: "text/plain", Filename: "a.txt", CustomSlug: true, Overwrite: false})
	if err != nil {
		t.Fatalf("first Put: %v", err)
	}

	err = store.Put(ctx, "test", bytes.NewReader([]byte("b")), storage.PutOptions{ContentType: "text/plain", Filename: "b.txt", CustomSlug: true, Overwrite: true})
	if err != nil {
		t.Fatalf("overwrite Put: %v", err)
	}

	body, meta, err := store.Get(ctx, "test", "")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer body.Close()

	data, _ := io.ReadAll(body)
	if string(data) != "b" {
		t.Errorf("expected body 'b' after overwrite, got %q", string(data))
	}
	if meta.Filename != "b.txt" {
		t.Errorf("expected filename 'b.txt', got %q", meta.Filename)
	}
}

func TestGetNotFound(t *testing.T) {
	store := NewStore()
	ctx := context.Background()

	_, _, err := store.Get(ctx, "nope", "")
	if err != storage.ErrNotFound {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
}

func TestMetadata(t *testing.T) {
	store := NewStore()
	ctx := context.Background()

	err := store.Put(ctx, "doc", bytes.NewReader([]byte("<html>")), storage.PutOptions{ContentType: "text/html; charset=utf-8", Filename: "index.html", CustomSlug: false, Overwrite: false})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}

	meta, err := store.Metadata(ctx, "doc")
	if err != nil {
		t.Fatalf("Metadata: %v", err)
	}
	if meta.ContentType != "text/html; charset=utf-8" {
		t.Errorf("expected 'text/html; charset=utf-8', got %q", meta.ContentType)
	}
	if meta.Filename != "index.html" {
		t.Errorf("expected 'index.html', got %q", meta.Filename)
	}
}

func TestMetadataNotFound(t *testing.T) {
	store := NewStore()
	ctx := context.Background()

	_, err := store.Metadata(ctx, "nope")
	if err != storage.ErrNotFound {
		t.Errorf("expected ErrNotFound, got %v", err)
	}
}

func TestHeadSiteFile(t *testing.T) {
	store := NewStore()
	ctx := context.Background()
	if err := store.PutSiteFile(ctx, "site", "index.html", bytes.NewReader([]byte("<html>")), "text/html; charset=utf-8"); err != nil {
		t.Fatalf("PutSiteFile: %v", err)
	}

	meta, err := store.HeadSiteFile(ctx, "site", "index.html")
	if err != nil {
		t.Fatalf("HeadSiteFile: %v", err)
	}
	if meta.Filename != "index.html" || meta.ContentType != "text/html; charset=utf-8" || meta.Version == "" {
		t.Fatalf("HeadSiteFile metadata = %#v", meta)
	}
	if _, err := store.HeadSiteFile(ctx, "site", "missing.html"); err != storage.ErrNotFound {
		t.Fatalf("HeadSiteFile missing error = %v, want ErrNotFound", err)
	}
}

func TestRecordUpload(t *testing.T) {
	store := NewStore()
	ctx := context.Background()

	err := store.RecordUpload(ctx, "user1", storage.ActivityRecord{Slug: "s1", Filename: "f.txt", ContentType: "text/plain"})
	if err != nil {
		t.Fatalf("RecordUpload: %v", err)
	}

	m, err := store.GetManifest(ctx, "user1")
	if err != nil {
		t.Fatalf("GetManifest: %v", err)
	}
	if len(m.Uploads) != 1 {
		t.Fatalf("expected 1 upload, got %d", len(m.Uploads))
	}
	if m.Uploads[0].Slug != "s1" {
		t.Errorf("expected slug 's1', got %q", m.Uploads[0].Slug)
	}
}

func TestRecordViewDedup(t *testing.T) {
	store := NewStore()
	ctx := context.Background()

	store.RecordView(ctx, "user1", storage.ActivityRecord{Slug: "s1", Filename: "a.txt", ContentType: "text/plain"})
	store.RecordView(ctx, "user1", storage.ActivityRecord{Slug: "s2", Filename: "b.txt", ContentType: "text/plain"})
	store.RecordView(ctx, "user1", storage.ActivityRecord{Slug: "s1", Filename: "a.txt", ContentType: "text/plain"})

	m, _ := store.GetManifest(ctx, "user1")
	if len(m.Views) != 2 {
		t.Errorf("expected 2 views (deduped), got %d", len(m.Views))
	}
}

func TestGetManifestEmpty(t *testing.T) {
	store := NewStore()
	ctx := context.Background()

	m, err := store.GetManifest(ctx, "nobody")
	if err != nil {
		t.Fatalf("GetManifest: %v", err)
	}
	if len(m.Uploads) != 0 || len(m.Views) != 0 {
		t.Errorf("expected empty manifest, got %+v", m)
	}
}

func TestPutIfMatch(t *testing.T) {
	ctx := context.Background()
	s := NewStore()
	if err := s.Put(ctx, "doc", strings.NewReader("v1"), storage.PutOptions{IfMatch: "x"}); !errors.Is(err, storage.ErrVersionMismatch) {
		t.Fatalf("missing object: %v", err)
	}
	if err := s.Put(ctx, "doc", strings.NewReader("v1"), storage.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	meta, _ := s.Metadata(ctx, "doc")
	if err := s.Put(ctx, "doc", strings.NewReader("v2"), storage.PutOptions{IfMatch: "stale"}); !errors.Is(err, storage.ErrVersionMismatch) {
		t.Fatalf("stale version: %v", err)
	}
	if err := s.Put(ctx, "doc", strings.NewReader("v2"), storage.PutOptions{IfMatch: meta.Version}); err != nil {
		t.Fatalf("current version: %v", err)
	}
}

func TestOwnedUploadsParity(t *testing.T) {
	store := NewStore()
	ctx := context.Background()

	if err := store.RecordOwnedUpload(ctx, "Owner@Example.com", storage.ActivityRecord{Slug: "a", At: "2026-01-02T00:00:00Z"}); err != nil {
		t.Fatalf("RecordOwnedUpload: %v", err)
	}
	// Older replay keeps the newer time; empty email is a no-op.
	if err := store.RecordOwnedUpload(ctx, "owner@example.com", storage.ActivityRecord{Slug: "a", At: "2026-01-01T00:00:00Z"}); err != nil {
		t.Fatalf("RecordOwnedUpload: %v", err)
	}
	if err := store.RecordOwnedUpload(ctx, "", storage.ActivityRecord{Slug: "ignored"}); err != nil {
		t.Fatalf("RecordOwnedUpload empty: %v", err)
	}
	got, err := store.ListOwnedUploads(ctx, "OWNER@example.com")
	if err != nil {
		t.Fatalf("ListOwnedUploads: %v", err)
	}
	if len(got) != 1 || got[0].At != "2026-01-02T00:00:00Z" {
		t.Fatalf("got %+v", got)
	}
	if other, _ := store.ListOwnedUploads(ctx, "other@example.com"); len(other) != 0 {
		t.Fatalf("other owner saw %+v", other)
	}
}

// TestServiceAccountsParity mirrors the s3 store's service account behavior.
func TestServiceAccountsParity(t *testing.T) {
	store := NewStore()
	ctx := context.Background()
	account := func(name string, managers ...string) auth.ServiceAccount {
		a := auth.ServiceAccount{Name: name, Email: name + "@service-accounts.invalid"}
		for _, email := range managers {
			a.Managers = append(a.Managers, auth.Manager{Email: email})
		}
		return a
	}

	if err := store.CreateServiceAccount(ctx, account("ci-reports", "ana@example.com", "ben@example.com")); err != nil {
		t.Fatalf("CreateServiceAccount: %v", err)
	}
	if err := store.CreateServiceAccount(ctx, account("another-bot", "ana@example.com")); err != nil {
		t.Fatalf("CreateServiceAccount: %v", err)
	}
	if err := store.CreateServiceAccount(ctx, account("ci-reports", "cy@example.com")); !errors.Is(err, auth.ErrServiceAccountExists) {
		t.Fatalf("duplicate create error = %v", err)
	}
	if err := store.CreateServiceAccount(ctx, account("../x", "ana@example.com")); !errors.Is(err, auth.ErrInvalidServiceAccount) {
		t.Fatalf("invalid name create error = %v", err)
	}
	if _, err := store.GetServiceAccount(ctx, "missing-bot"); !errors.Is(err, auth.ErrServiceAccountNotFound) {
		t.Fatalf("missing get error = %v", err)
	}

	list, err := store.ListManagedServiceAccounts(ctx, "ANA@example.com")
	if err != nil || len(list) != 2 || list[0].Name != "another-bot" || list[1].Name != "ci-reports" {
		t.Fatalf("Ana's accounts = %+v, %v", list, err)
	}

	// Updates apply atomically; an error leaves the record unchanged.
	errAbort := errors.New("abort")
	if _, err := store.UpdateServiceAccount(ctx, "ci-reports", func(a *auth.ServiceAccount) error {
		a.Managers = a.Managers[:1]
		return errAbort
	}); !errors.Is(err, errAbort) {
		t.Fatalf("aborted update error = %v", err)
	}
	if got, _ := store.GetServiceAccount(ctx, "ci-reports"); len(got.Managers) != 2 {
		t.Fatalf("managers = %+v after aborted update", got.Managers)
	}
	if _, err := store.UpdateServiceAccount(ctx, "ci-reports", func(a *auth.ServiceAccount) error {
		a.Managers = a.Managers[:1]
		return nil
	}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if list, _ := store.ListManagedServiceAccounts(ctx, "ben@example.com"); len(list) != 0 {
		t.Fatalf("Ben's accounts after removal = %+v", list)
	}

	if err := store.DeleteServiceAccount(ctx, "ci-reports"); err != nil {
		t.Fatalf("DeleteServiceAccount: %v", err)
	}
	if err := store.DeleteServiceAccount(ctx, "ci-reports"); !errors.Is(err, auth.ErrServiceAccountNotFound) {
		t.Fatalf("second delete error = %v", err)
	}
	if list, _ := store.ListManagedServiceAccounts(ctx, "ana@example.com"); len(list) != 1 {
		t.Fatalf("Ana's accounts after delete = %+v", list)
	}
}
