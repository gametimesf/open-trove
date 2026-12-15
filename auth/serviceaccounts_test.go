package auth

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"
)

// memoryAccounts is an in-package ServiceAccountRepository.
type memoryAccounts struct {
	accounts map[string]ServiceAccount
}

func newMemoryAccounts() *memoryAccounts {
	return &memoryAccounts{accounts: map[string]ServiceAccount{}}
}

func (m *memoryAccounts) CreateServiceAccount(_ context.Context, a ServiceAccount) error {
	if _, ok := m.accounts[a.Name]; ok {
		return ErrServiceAccountExists
	}
	m.accounts[a.Name] = a
	return nil
}

func (m *memoryAccounts) GetServiceAccount(_ context.Context, name string) (ServiceAccount, error) {
	a, ok := m.accounts[name]
	if !ok {
		return ServiceAccount{}, ErrServiceAccountNotFound
	}
	return a, nil
}

func (m *memoryAccounts) UpdateServiceAccount(_ context.Context, name string, update func(*ServiceAccount) error) (ServiceAccount, error) {
	a, ok := m.accounts[name]
	if !ok {
		return ServiceAccount{}, ErrServiceAccountNotFound
	}
	a.Managers = append([]Manager(nil), a.Managers...)
	if err := update(&a); err != nil {
		return ServiceAccount{}, err
	}
	m.accounts[name] = a
	return a, nil
}

func (m *memoryAccounts) DeleteServiceAccount(_ context.Context, name string) error {
	if _, ok := m.accounts[name]; !ok {
		return ErrServiceAccountNotFound
	}
	delete(m.accounts, name)
	return nil
}

func (m *memoryAccounts) ListManagedServiceAccounts(_ context.Context, email string) ([]ServiceAccount, error) {
	var out []ServiceAccount
	for _, a := range m.accounts {
		if a.HasManager(email) {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

var (
	anaSession = Principal{Email: "ana@example.com", Source: SourceProxyJWT, Verified: true, Kind: PrincipalKindUser}
	benSession = Principal{Email: "ben@example.com", Source: SourceProxyJWT, Verified: true, Kind: PrincipalKindUser}
	// anaToken is Ana's personal token: it can act, but never manage.
	anaToken = Principal{Email: "ana@example.com", Source: SourceToken, Verified: true, Kind: PrincipalKindUser}
)

// countingReader yields a different byte on every read, so each minted token
// gets a distinct secret.
type countingReader struct{ next byte }

func (r *countingReader) Read(p []byte) (int, error) {
	for i := range p {
		r.next++
		p[i] = r.next
	}
	return len(p), nil
}

func newTestAccountService(now *time.Time) (*ServiceAccountService, *TokenService, *memoryTokens) {
	tokens, repo := newTestTokenService(now)
	tokens.random = &countingReader{}
	svc := NewServiceAccountService(newMemoryAccounts(), tokens, "")
	svc.now = func() time.Time { return *now }
	return svc, tokens, repo
}

func TestServiceAccountCreate(t *testing.T) {
	tests := []struct {
		name        string
		caller      Principal
		accountName string
		description string
		wantErr     error
	}{
		{name: "valid", caller: anaSession, accountName: "ci-reports", description: "nightly"},
		{name: "minimum length", caller: anaSession, accountName: "abc"},
		{name: "maximum length", caller: anaSession, accountName: strings.Repeat("a", 40)},
		{name: "too short", caller: anaSession, accountName: "ab", wantErr: ErrInvalidServiceAccount},
		{name: "too long", caller: anaSession, accountName: strings.Repeat("a", 41), wantErr: ErrInvalidServiceAccount},
		{name: "uppercase", caller: anaSession, accountName: "CI-reports", wantErr: ErrInvalidServiceAccount},
		{name: "leading hyphen", caller: anaSession, accountName: "-reports", wantErr: ErrInvalidServiceAccount},
		{name: "trailing hyphen", caller: anaSession, accountName: "reports-", wantErr: ErrInvalidServiceAccount},
		{name: "underscore", caller: anaSession, accountName: "ci_reports", wantErr: ErrInvalidServiceAccount},
		{name: "path escape", caller: anaSession, accountName: "../_tokens/x", wantErr: ErrInvalidServiceAccount},
		{name: "description too long", caller: anaSession, accountName: "ci-reports", description: strings.Repeat("x", 281), wantErr: ErrInvalidServiceAccount},
		{name: "asserted email", caller: assertedUser, accountName: "ci-reports", wantErr: ErrSessionRequired},
		{name: "token", caller: anaToken, accountName: "ci-reports", wantErr: ErrSessionRequired},
		{name: "anonymous", caller: Principal{}, accountName: "ci-reports", wantErr: ErrSessionRequired},
		{name: "service account principal", caller: Principal{Email: "bot@" + DefaultServiceAccountDomain, Source: SourceProxyJWT, Verified: true, Kind: PrincipalKindServiceAccount}, accountName: "ci-reports", wantErr: ErrSessionRequired},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := testNow
			svc, _, _ := newTestAccountService(&now)
			got, err := svc.Create(context.Background(), tt.caller, tt.accountName, tt.description)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Create error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				return
			}
			if got.Email != tt.accountName+"@service-accounts.invalid" || got.CreatedBy != tt.caller.Email || got.CreatedAt != testNow {
				t.Fatalf("account = %+v", got)
			}
			if len(got.Managers) != 1 || got.Managers[0].Email != tt.caller.Email || got.Managers[0].AddedBy != tt.caller.Email {
				t.Fatalf("managers = %+v, want only the creator", got.Managers)
			}
		})
	}
}

func TestServiceAccountCreateConflict(t *testing.T) {
	now := testNow
	svc, _, _ := newTestAccountService(&now)
	ctx := context.Background()
	if _, err := svc.Create(ctx, anaSession, "ci-reports", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, benSession, "ci-reports", ""); !errors.Is(err, ErrServiceAccountExists) {
		t.Fatalf("duplicate Create error = %v, want ErrServiceAccountExists", err)
	}
}

func TestServiceAccountCustomDomain(t *testing.T) {
	now := testNow
	tokens, _ := newTestTokenService(&now)
	svc := NewServiceAccountService(newMemoryAccounts(), tokens, "Bots.Example.COM")
	got, err := svc.Create(context.Background(), anaSession, "ci-reports", "")
	if err != nil || got.Email != "ci-reports@bots.example.com" {
		t.Fatalf("Create = %+v, %v", got, err)
	}
}

// TestServiceAccountAccess covers who may see and change an account. Anyone
// who isn't a manager, including a person with a valid session, gets
// not-found so account names don't leak.
func TestServiceAccountAccess(t *testing.T) {
	ctx := context.Background()
	operations := map[string]func(*ServiceAccountService, Principal) error{
		"get": func(s *ServiceAccountService, p Principal) error {
			_, err := s.Get(ctx, p, "ci-reports")
			return err
		},
		"update": func(s *ServiceAccountService, p Principal) error {
			_, err := s.UpdateDescription(ctx, p, "ci-reports", "new")
			return err
		},
		"add manager": func(s *ServiceAccountService, p Principal) error {
			_, err := s.AddManager(ctx, p, "ci-reports", "cy@example.com")
			return err
		},
		"remove manager": func(s *ServiceAccountService, p Principal) error {
			_, err := s.RemoveManager(ctx, p, "ci-reports", "ana@example.com")
			return err
		},
		"mint": func(s *ServiceAccountService, p Principal) error {
			_, _, err := s.CreateToken(ctx, p, "ci-reports", "key", 0)
			return err
		},
		"list keys": func(s *ServiceAccountService, p Principal) error {
			_, err := s.ListTokens(ctx, p, "ci-reports")
			return err
		},
		"revoke": func(s *ServiceAccountService, p Principal) error {
			return s.RevokeToken(ctx, p, "ci-reports", tokenID64)
		},
		"delete": func(s *ServiceAccountService, p Principal) error {
			_, err := s.Delete(ctx, p, "ci-reports")
			return err
		},
	}
	callers := []struct {
		name   string
		caller Principal
		want   error
	}{
		{"non-manager with session", benSession, ErrServiceAccountNotFound},
		{"manager's asserted email", assertedUser, ErrSessionRequired},
		{"manager's own token", anaToken, ErrSessionRequired},
	}
	for opName, op := range operations {
		for _, c := range callers {
			t.Run(opName+"/"+c.name, func(t *testing.T) {
				now := testNow
				svc, _, _ := newTestAccountService(&now)
				if _, err := svc.Create(ctx, anaSession, "ci-reports", ""); err != nil {
					t.Fatal(err)
				}
				if err := op(svc, c.caller); !errors.Is(err, c.want) {
					t.Fatalf("error = %v, want %v", err, c.want)
				}
				// Nothing changed.
				got, err := svc.Get(ctx, anaSession, "ci-reports")
				if err != nil || got.Description != "" || len(got.Managers) != 1 {
					t.Fatalf("account after denied %s = %+v, %v", opName, got, err)
				}
			})
		}
	}
}

const tokenID64 = "0000000000000000000000000000000000000000000000000000000000000001"

func TestServiceAccountUnknownIsNotFoundForEveryone(t *testing.T) {
	now := testNow
	svc, _, _ := newTestAccountService(&now)
	if _, err := svc.Get(context.Background(), anaSession, "missing-account"); !errors.Is(err, ErrServiceAccountNotFound) {
		t.Fatalf("Get error = %v, want ErrServiceAccountNotFound", err)
	}
	if _, err := svc.Get(context.Background(), anaSession, "../x"); !errors.Is(err, ErrServiceAccountNotFound) {
		t.Fatalf("Get invalid name error = %v, want ErrServiceAccountNotFound", err)
	}
}

func TestServiceAccountManagers(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) (*ServiceAccountService, *time.Time) {
		now := testNow
		svc, _, _ := newTestAccountService(&now)
		if _, err := svc.Create(ctx, anaSession, "ci-reports", ""); err != nil {
			t.Fatal(err)
		}
		return svc, &now
	}

	t.Run("add records who and when and normalizes the address", func(t *testing.T) {
		svc, now := setup(t)
		*now = now.Add(time.Hour)
		got, err := svc.AddManager(ctx, anaSession, "ci-reports", " Ben@Example.com ")
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Managers) != 2 || got.Managers[1].Email != "ben@example.com" || got.Managers[1].AddedBy != "ana@example.com" || !got.Managers[1].AddedAt.Equal(*now) {
			t.Fatalf("managers = %+v", got.Managers)
		}
	})

	t.Run("adding twice is a no-op", func(t *testing.T) {
		svc, _ := setup(t)
		for i := 0; i < 2; i++ {
			if _, err := svc.AddManager(ctx, anaSession, "ci-reports", "ben@example.com"); err != nil {
				t.Fatal(err)
			}
		}
		got, _ := svc.Get(ctx, anaSession, "ci-reports")
		if len(got.Managers) != 2 {
			t.Fatalf("managers = %+v", got.Managers)
		}
	})

	invalid := []struct{ name, email string }{
		{"empty", ""},
		{"not an email", "ben"},
		{"display name form", "Ben <ben@example.com>"},
		{"service account domain", "other-bot@service-accounts.invalid"},
		{"service account domain uppercase", "Other-Bot@SERVICE-ACCOUNTS.INVALID"},
	}
	for _, tt := range invalid {
		t.Run("rejects "+tt.name, func(t *testing.T) {
			svc, _ := setup(t)
			if _, err := svc.AddManager(ctx, anaSession, "ci-reports", tt.email); !errors.Is(err, ErrInvalidManager) {
				t.Fatalf("AddManager error = %v, want ErrInvalidManager", err)
			}
		})
	}

	t.Run("new manager can manage, removed manager cannot", func(t *testing.T) {
		svc, _ := setup(t)
		if _, err := svc.AddManager(ctx, anaSession, "ci-reports", "ben@example.com"); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Get(ctx, benSession, "ci-reports"); err != nil {
			t.Fatalf("new manager Get: %v", err)
		}
		if _, err := svc.RemoveManager(ctx, benSession, "ci-reports", "ana@example.com"); err != nil {
			t.Fatalf("manager removing another manager: %v", err)
		}
		if _, err := svc.Get(ctx, anaSession, "ci-reports"); !errors.Is(err, ErrServiceAccountNotFound) {
			t.Fatalf("removed manager Get error = %v, want ErrServiceAccountNotFound", err)
		}
	})

	t.Run("last manager cannot be removed", func(t *testing.T) {
		svc, _ := setup(t)
		if _, err := svc.RemoveManager(ctx, anaSession, "ci-reports", "ana@example.com"); !errors.Is(err, ErrLastManager) {
			t.Fatalf("RemoveManager error = %v, want ErrLastManager", err)
		}
		got, _ := svc.Get(ctx, anaSession, "ci-reports")
		if len(got.Managers) != 1 {
			t.Fatalf("managers = %+v", got.Managers)
		}
	})

	t.Run("removing a non-manager", func(t *testing.T) {
		svc, _ := setup(t)
		if _, err := svc.RemoveManager(ctx, anaSession, "ci-reports", "ben@example.com"); !errors.Is(err, ErrManagerNotFound) {
			t.Fatalf("RemoveManager error = %v, want ErrManagerNotFound", err)
		}
	})

	t.Run("removing a manager keeps the keys they minted", func(t *testing.T) {
		svc, _ := setup(t)
		if _, err := svc.AddManager(ctx, anaSession, "ci-reports", "ben@example.com"); err != nil {
			t.Fatal(err)
		}
		plaintext, key, err := svc.CreateToken(ctx, benSession, "ci-reports", "ben key", 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.RemoveManager(ctx, anaSession, "ci-reports", "ben@example.com"); err != nil {
			t.Fatal(err)
		}
		if owner, err := svc.tokens.Verify(ctx, plaintext); err != nil || owner != "ci-reports@service-accounts.invalid" {
			t.Fatalf("Verify = %q, %v; key should survive its minter's removal", owner, err)
		}
		keys, err := svc.ListTokens(ctx, anaSession, "ci-reports")
		if err != nil || len(keys) != 1 || keys[0].ID != key.ID || keys[0].CreatedBy != "ben@example.com" {
			t.Fatalf("keys = %+v, %v", keys, err)
		}
	})
}

func TestServiceAccountUpdateDescription(t *testing.T) {
	now := testNow
	svc, _, _ := newTestAccountService(&now)
	ctx := context.Background()
	if _, err := svc.Create(ctx, anaSession, "ci-reports", "old"); err != nil {
		t.Fatal(err)
	}
	got, err := svc.UpdateDescription(ctx, anaSession, "ci-reports", "  new  ")
	if err != nil || got.Description != "new" {
		t.Fatalf("UpdateDescription = %+v, %v", got, err)
	}
	if _, err := svc.UpdateDescription(ctx, anaSession, "ci-reports", strings.Repeat("x", 281)); !errors.Is(err, ErrInvalidServiceAccount) {
		t.Fatalf("long description error = %v", err)
	}
}

func TestServiceAccountKeys(t *testing.T) {
	ctx := context.Background()
	now := testNow
	svc, tokens, _ := newTestAccountService(&now)
	if _, err := svc.Create(ctx, anaSession, "ci-reports", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddManager(ctx, anaSession, "ci-reports", "ben@example.com"); err != nil {
		t.Fatal(err)
	}

	plaintext, key, err := svc.CreateToken(ctx, anaSession, "ci-reports", "pipeline", 30*24*time.Hour)
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	if key.OwnerEmail != "ci-reports@service-accounts.invalid" || key.CreatedBy != "ana@example.com" {
		t.Fatalf("key = %+v, want owner the account and created_by the manager", key)
	}
	owner, err := tokens.Verify(ctx, plaintext)
	if err != nil || owner != "ci-reports@service-accounts.invalid" {
		t.Fatalf("Verify = %q, %v", owner, err)
	}

	// The other manager sees and revokes a key they didn't mint.
	keys, err := svc.ListTokens(ctx, benSession, "ci-reports")
	if err != nil || len(keys) != 1 || keys[0].ID != key.ID {
		t.Fatalf("ListTokens = %+v, %v", keys, err)
	}
	if err := svc.RevokeToken(ctx, benSession, "ci-reports", key.ID); err != nil {
		t.Fatalf("RevokeToken: %v", err)
	}
	if _, err := tokens.Verify(ctx, plaintext); !errors.Is(err, ErrTokenNotFound) {
		t.Fatalf("Verify after revoke error = %v, want ErrTokenNotFound", err)
	}
	if err := svc.RevokeToken(ctx, benSession, "ci-reports", key.ID); !errors.Is(err, ErrTokenNotFound) {
		t.Fatalf("second revoke error = %v, want ErrTokenNotFound", err)
	}

	// Invalid key input surfaces as the token error.
	if _, _, err := svc.CreateToken(ctx, anaSession, "ci-reports", "", 0); !errors.Is(err, ErrInvalidTokenInput) {
		t.Fatalf("empty name error = %v, want ErrInvalidTokenInput", err)
	}
}

// TestServiceAccountKeyCannotManage is the property that lets a leaked key be
// contained: an account key acts as the account and nothing more.
func TestServiceAccountKeyCannotManage(t *testing.T) {
	ctx := context.Background()
	now := testNow
	svc, tokens, _ := newTestAccountService(&now)
	if _, err := svc.Create(ctx, anaSession, "ci-reports", ""); err != nil {
		t.Fatal(err)
	}
	plaintext, _, err := svc.CreateToken(ctx, anaSession, "ci-reports", "pipeline", 0)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := tokens.Verify(ctx, plaintext)
	if err != nil {
		t.Fatal(err)
	}
	keyPrincipal := Principal{Email: owner, Source: SourceToken, Verified: true, Kind: PrincipalKindServiceAccount}
	if _, err := svc.Create(ctx, keyPrincipal, "another-one", ""); !errors.Is(err, ErrSessionRequired) {
		t.Fatalf("key creating account error = %v, want ErrSessionRequired", err)
	}
	if _, _, err := svc.CreateToken(ctx, keyPrincipal, "ci-reports", "chained", 0); !errors.Is(err, ErrSessionRequired) {
		t.Fatalf("key minting key error = %v, want ErrSessionRequired", err)
	}
}

func TestServiceAccountDeleteRevokesKeys(t *testing.T) {
	ctx := context.Background()
	now := testNow
	svc, tokens, repo := newTestAccountService(&now)
	for _, name := range []string{"ci-reports", "other-account"} {
		if _, err := svc.Create(ctx, anaSession, name, ""); err != nil {
			t.Fatal(err)
		}
	}
	var doomed, survivor string
	var err error
	if doomed, _, err = svc.CreateToken(ctx, anaSession, "ci-reports", "one", 0); err != nil {
		t.Fatal(err)
	}
	var second string
	if second, _, err = svc.CreateToken(ctx, anaSession, "ci-reports", "two", 0); err != nil {
		t.Fatal(err)
	}
	if survivor, _, err = svc.CreateToken(ctx, anaSession, "other-account", "keep", 0); err != nil {
		t.Fatal(err)
	}
	personal, _, err := tokens.Create(ctx, anaSession, "laptop", 0)
	if err != nil {
		t.Fatal(err)
	}

	revoked, err := svc.Delete(ctx, anaSession, "ci-reports")
	if err != nil || revoked != 2 {
		t.Fatalf("Delete = %d, %v; want 2 keys revoked", revoked, err)
	}
	for _, key := range []string{doomed, second} {
		if _, err := tokens.Verify(ctx, key); !errors.Is(err, ErrTokenNotFound) {
			t.Fatalf("revoked key Verify error = %v, want ErrTokenNotFound", err)
		}
	}
	for name, key := range map[string]string{"other account key": survivor, "personal token": personal} {
		if _, err := tokens.Verify(ctx, key); err != nil {
			t.Fatalf("%s should survive: %v", name, err)
		}
	}
	if len(repo.tokens) != 2 {
		t.Fatalf("%d tokens left, want 2", len(repo.tokens))
	}
	if _, err := svc.Get(ctx, anaSession, "ci-reports"); !errors.Is(err, ErrServiceAccountNotFound) {
		t.Fatalf("Get after delete error = %v, want ErrServiceAccountNotFound", err)
	}
	// The name can be reused, and the new account starts with no keys.
	if _, err := svc.Create(ctx, anaSession, "ci-reports", ""); err != nil {
		t.Fatalf("re-Create: %v", err)
	}
	if keys, _ := svc.ListTokens(ctx, anaSession, "ci-reports"); len(keys) != 0 {
		t.Fatalf("recreated account has keys %+v", keys)
	}
}

func TestServiceAccountList(t *testing.T) {
	ctx := context.Background()
	now := testNow
	svc, _, _ := newTestAccountService(&now)
	for _, name := range []string{"zeta-bot", "alpha-bot"} {
		if _, err := svc.Create(ctx, anaSession, name, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.Create(ctx, benSession, "ben-bot", ""); err != nil {
		t.Fatal(err)
	}
	got, err := svc.List(ctx, anaSession)
	if err != nil || len(got) != 2 || got[0].Name != "alpha-bot" || got[1].Name != "zeta-bot" {
		t.Fatalf("List = %+v, %v", got, err)
	}
	if _, err := svc.List(ctx, assertedUser); !errors.Is(err, ErrSessionRequired) {
		t.Fatalf("List asserted error = %v, want ErrSessionRequired", err)
	}
}

func TestInServiceAccountDomain(t *testing.T) {
	tests := []struct {
		email, domain string
		want          bool
	}{
		{"bot@service-accounts.invalid", "service-accounts.invalid", true},
		{"Bot@Service-Accounts.Invalid", "service-accounts.invalid", true},
		{"bot@sub.service-accounts.invalid", "service-accounts.invalid", false},
		{"bot@notservice-accounts.invalid", "service-accounts.invalid", false},
		{"bot@service-accounts.invalid.example.com", "service-accounts.invalid", false},
		{"bot@service-accounts.invalid", "", false},
		{"no-at-sign", "service-accounts.invalid", false},
	}
	for _, tt := range tests {
		if got := InServiceAccountDomain(tt.email, tt.domain); got != tt.want {
			t.Errorf("InServiceAccountDomain(%q, %q) = %t, want %t", tt.email, tt.domain, got, tt.want)
		}
	}
}
