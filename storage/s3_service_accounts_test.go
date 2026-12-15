package storage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gametimesf/open-trove/auth"
)

func testAccount(name string, managers ...string) auth.ServiceAccount {
	account := auth.ServiceAccount{
		Name: name, Email: name + "@service-accounts.invalid", CreatedBy: managers[0], CreatedAt: tokenTestTime,
	}
	for _, email := range managers {
		account.Managers = append(account.Managers, auth.Manager{Email: email, AddedBy: managers[0], AddedAt: tokenTestTime})
	}
	return account
}

func markerKeys(api *conditionalS3API) []string {
	var keys []string
	for key := range api.objects {
		if strings.HasPrefix(key, saManagerPrefix) {
			keys = append(keys, key)
		}
	}
	return keys
}

func TestS3ServiceAccountLifecycle(t *testing.T) {
	ctx := context.Background()
	api := newConditionalS3API()
	store := &s3Store{client: api, bucket: "b"}

	ci := testAccount("ci-reports", "ana@example.com", "ben@example.com")
	other := testAccount("another-bot", "ana@example.com")
	for _, a := range []auth.ServiceAccount{ci, other} {
		if err := store.CreateServiceAccount(ctx, a); err != nil {
			t.Fatalf("CreateServiceAccount(%s): %v", a.Name, err)
		}
	}
	if err := store.CreateServiceAccount(ctx, testAccount("ci-reports", "cy@example.com")); !errors.Is(err, auth.ErrServiceAccountExists) {
		t.Fatalf("duplicate create error = %v, want ErrServiceAccountExists", err)
	}
	if err := store.CreateServiceAccount(ctx, testAccount("../x", "ana@example.com")); !errors.Is(err, auth.ErrInvalidServiceAccount) {
		t.Fatalf("invalid name create error = %v, want ErrInvalidServiceAccount", err)
	}

	got, err := store.GetServiceAccount(ctx, "ci-reports")
	if err != nil || got.Email != ci.Email || len(got.Managers) != 2 {
		t.Fatalf("GetServiceAccount = %+v, %v", got, err)
	}
	if _, err := store.GetServiceAccount(ctx, "missing-bot"); !errors.Is(err, auth.ErrServiceAccountNotFound) {
		t.Fatalf("missing get error = %v", err)
	}
	if _, err := store.GetServiceAccount(ctx, "../_tokens/x"); !errors.Is(err, auth.ErrServiceAccountNotFound) {
		t.Fatalf("path-escaping get error = %v", err)
	}

	list, err := store.ListManagedServiceAccounts(ctx, "ana@example.com")
	if err != nil || len(list) != 2 || list[0].Name != "another-bot" || list[1].Name != "ci-reports" {
		t.Fatalf("Ana's accounts = %+v, %v", list, err)
	}
	list, err = store.ListManagedServiceAccounts(ctx, "BEN@example.com")
	if err != nil || len(list) != 1 || list[0].Name != "ci-reports" {
		t.Fatalf("Ben's accounts = %+v, %v", list, err)
	}
	if list, err := store.ListManagedServiceAccounts(ctx, "nobody@example.com"); err != nil || len(list) != 0 {
		t.Fatalf("nobody's accounts = %+v, %v", list, err)
	}
	if list, err := store.ListManagedServiceAccounts(ctx, ""); err != nil || len(list) != 0 {
		t.Fatalf("empty email accounts = %+v, %v", list, err)
	}
}

func TestS3ServiceAccountUpdateKeepsMarkersInSync(t *testing.T) {
	ctx := context.Background()
	api := newConditionalS3API()
	store := &s3Store{client: api, bucket: "b"}
	if err := store.CreateServiceAccount(ctx, testAccount("ci-reports", "ana@example.com")); err != nil {
		t.Fatal(err)
	}

	added, err := store.UpdateServiceAccount(ctx, "ci-reports", func(a *auth.ServiceAccount) error {
		a.Managers = append(a.Managers, auth.Manager{Email: "ben@example.com", AddedBy: "ana@example.com", AddedAt: tokenTestTime})
		a.Description = "nightly"
		return nil
	})
	if err != nil || len(added.Managers) != 2 || added.Description != "nightly" {
		t.Fatalf("add manager = %+v, %v", added, err)
	}
	if list, _ := store.ListManagedServiceAccounts(ctx, "ben@example.com"); len(list) != 1 {
		t.Fatalf("Ben's accounts after add = %+v", list)
	}

	if _, err := store.UpdateServiceAccount(ctx, "ci-reports", func(a *auth.ServiceAccount) error {
		a.Managers = a.Managers[:1]
		return nil
	}); err != nil {
		t.Fatalf("remove manager: %v", err)
	}
	if list, _ := store.ListManagedServiceAccounts(ctx, "ben@example.com"); len(list) != 0 {
		t.Fatalf("Ben's accounts after removal = %+v", list)
	}
	if keys := markerKeys(api); len(keys) != 1 {
		t.Fatalf("markers after removal = %v, want only Ana's", keys)
	}

	// An error from the update function aborts without writing.
	errAbort := errors.New("abort")
	if _, err := store.UpdateServiceAccount(ctx, "ci-reports", func(a *auth.ServiceAccount) error {
		a.Description = "should not stick"
		return errAbort
	}); !errors.Is(err, errAbort) {
		t.Fatalf("aborted update error = %v", err)
	}
	if got, _ := store.GetServiceAccount(ctx, "ci-reports"); got.Description != "nightly" {
		t.Fatalf("description = %q after aborted update", got.Description)
	}

	if _, err := store.UpdateServiceAccount(ctx, "missing-bot", func(*auth.ServiceAccount) error { return nil }); !errors.Is(err, auth.ErrServiceAccountNotFound) {
		t.Fatalf("update missing error = %v", err)
	}
}

func TestS3ServiceAccountUpdateRetriesOnConflict(t *testing.T) {
	ctx := context.Background()
	api := newConditionalS3API()
	store := &s3Store{client: api, bucket: "b"}
	if err := store.CreateServiceAccount(ctx, testAccount("ci-reports", "ana@example.com")); err != nil {
		t.Fatal(err)
	}

	// Another writer lands a change between this update's read and write.
	interleaved := false
	api.beforePut = func(key string) {
		if key == serviceAccountKey("ci-reports") && !interleaved {
			interleaved = true
			if _, err := store.UpdateServiceAccount(ctx, "ci-reports", func(a *auth.ServiceAccount) error {
				a.Managers = append(a.Managers, auth.Manager{Email: "cy@example.com", AddedBy: "ana@example.com", AddedAt: tokenTestTime})
				return nil
			}); err != nil {
				t.Errorf("interleaved update: %v", err)
			}
		}
	}
	runs := 0
	got, err := store.UpdateServiceAccount(ctx, "ci-reports", func(a *auth.ServiceAccount) error {
		runs++
		a.Managers = append(a.Managers, auth.Manager{Email: "ben@example.com", AddedBy: "ana@example.com", AddedAt: tokenTestTime})
		return nil
	})
	if err != nil {
		t.Fatalf("UpdateServiceAccount: %v", err)
	}
	if runs != 2 {
		t.Fatalf("update ran %d times, want 2 (one retry)", runs)
	}
	if len(got.Managers) != 3 {
		t.Fatalf("managers = %+v; both writers' changes should survive", got.Managers)
	}
}

func TestS3ServiceAccountUpdateGivesUpAfterRepeatedConflicts(t *testing.T) {
	ctx := context.Background()
	api := newConditionalS3API()
	store := &s3Store{client: api, bucket: "b"}
	if err := store.CreateServiceAccount(ctx, testAccount("ci-reports", "ana@example.com")); err != nil {
		t.Fatal(err)
	}
	// Every attempt loses the race.
	steals := 0
	api.beforePut = func(key string) {
		if key == serviceAccountKey("ci-reports") {
			steals++
			api.etags[key] = fmt.Sprintf(`"stolen-%d"`, steals)
		}
	}
	runs := 0
	_, err := store.UpdateServiceAccount(ctx, "ci-reports", func(*auth.ServiceAccount) error {
		runs++
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "conflict") {
		t.Fatalf("error = %v, want conflict", err)
	}
	if runs != serviceAccountUpdateAttempts {
		t.Fatalf("update ran %d times, want %d", runs, serviceAccountUpdateAttempts)
	}
}

func TestS3ServiceAccountDeleteRemovesMarkers(t *testing.T) {
	ctx := context.Background()
	api := newConditionalS3API()
	store := &s3Store{client: api, bucket: "b"}
	if err := store.CreateServiceAccount(ctx, testAccount("ci-reports", "ana@example.com", "ben@example.com")); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateServiceAccount(ctx, testAccount("keeper-bot", "ana@example.com")); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteServiceAccount(ctx, "ci-reports"); err != nil {
		t.Fatalf("DeleteServiceAccount: %v", err)
	}
	if _, err := store.GetServiceAccount(ctx, "ci-reports"); !errors.Is(err, auth.ErrServiceAccountNotFound) {
		t.Fatalf("Get after delete error = %v", err)
	}
	if keys := markerKeys(api); len(keys) != 1 || !strings.HasSuffix(keys[0], "/keeper-bot") {
		t.Fatalf("markers after delete = %v, want only keeper-bot's", keys)
	}
	if err := store.DeleteServiceAccount(ctx, "ci-reports"); !errors.Is(err, auth.ErrServiceAccountNotFound) {
		t.Fatalf("second delete error = %v", err)
	}
	// The name is free again.
	if err := store.CreateServiceAccount(ctx, testAccount("ci-reports", "cy@example.com")); err != nil {
		t.Fatalf("re-create: %v", err)
	}
}

func TestS3ListManagedIgnoresStaleMarkers(t *testing.T) {
	ctx := context.Background()
	api := newConditionalS3API()
	store := &s3Store{client: api, bucket: "b"}
	if err := store.CreateServiceAccount(ctx, testAccount("ci-reports", "ana@example.com")); err != nil {
		t.Fatal(err)
	}
	// Ben has a marker, but the record doesn't list him (a removal whose
	// cleanup failed, or a create that lost the name race).
	if err := store.putManagerMarker(ctx, "ben@example.com", "ci-reports"); err != nil {
		t.Fatal(err)
	}
	// Ana also has a marker for an account whose record is gone.
	if err := store.putManagerMarker(ctx, "ana@example.com", "deleted-bot"); err != nil {
		t.Fatal(err)
	}
	if list, err := store.ListManagedServiceAccounts(ctx, "ben@example.com"); err != nil || len(list) != 0 {
		t.Fatalf("Ben's accounts = %+v, %v; a stale marker must not grant access", list, err)
	}
	if list, err := store.ListManagedServiceAccounts(ctx, "ana@example.com"); err != nil || len(list) != 1 || list[0].Name != "ci-reports" {
		t.Fatalf("Ana's accounts = %+v, %v", list, err)
	}
}

func TestS3ServiceAccountKeysUseTokenIndex(t *testing.T) {
	// Account keys are ordinary token records indexed under the account's
	// address, so they never appear in a person's own list.
	ctx := context.Background()
	api := newConditionalS3API()
	store := &s3Store{client: api, bucket: "b"}
	key := testToken(tokenID(1), "ci-reports@service-accounts.invalid", tokenTestTime)
	key.CreatedBy = "ana@example.com"
	personal := testToken(tokenID(2), "ana@example.com", tokenTestTime)
	for _, tok := range []auth.Token{key, personal} {
		if err := store.CreateToken(ctx, tok); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.ListTokens(ctx, "ana@example.com")
	if err != nil || len(got) != 1 || got[0].ID != personal.ID {
		t.Fatalf("Ana's tokens = %+v, %v", got, err)
	}
	got, err = store.ListTokens(ctx, "ci-reports@service-accounts.invalid")
	if err != nil || len(got) != 1 || got[0].CreatedBy != "ana@example.com" {
		t.Fatalf("account tokens = %+v, %v", got, err)
	}
}
