package auth

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// DefaultServiceAccountDomain is the reserved email domain service accounts
// act under when none is configured. .invalid is reserved by RFC 2606, so an
// address in it can never belong to a person or receive mail.
const DefaultServiceAccountDomain = "service-accounts.invalid"

const maxServiceAccountDescriptionLength = 280

// Service account errors.
var (
	ErrServiceAccountExists   = errors.New("auth: service account already exists")
	ErrServiceAccountNotFound = errors.New("auth: service account not found")
	ErrManagerNotFound        = errors.New("auth: manager not found")
	ErrLastManager            = errors.New("auth: a service account needs at least one manager")
	ErrInvalidServiceAccount  = errors.New("auth: invalid service account request")
	ErrInvalidManager         = errors.New("auth: invalid service account manager")
)

var serviceAccountNamePattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{1,38}[a-z0-9])$`)

// ValidServiceAccountName reports whether name is 3-40 lowercase letters,
// digits and hyphens, starting and ending with a letter or digit.
func ValidServiceAccountName(name string) bool {
	return serviceAccountNamePattern.MatchString(name)
}

// InServiceAccountDomain reports whether email is an address in domain. It is
// false when domain is empty (service accounts disabled).
func InServiceAccountDomain(email, domain string) bool {
	if domain == "" {
		return false
	}
	at := strings.LastIndexByte(email, '@')
	return at >= 0 && strings.EqualFold(email[at+1:], domain)
}

// ServiceAccount is the stored record for a named, non-human principal.
type ServiceAccount struct {
	Name        string    `json:"name"`
	Email       string    `json:"email"`
	Description string    `json:"description"`
	CreatedBy   string    `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
	Managers    []Manager `json:"managers"`
}

// Manager is a person who can administer a service account and mint its keys.
type Manager struct {
	Email   string    `json:"email"`
	AddedBy string    `json:"added_by"`
	AddedAt time.Time `json:"added_at"`
}

// HasManager reports whether email manages the account.
func (a ServiceAccount) HasManager(email string) bool {
	return a.managerIndex(email) >= 0
}

func (a ServiceAccount) managerIndex(email string) int {
	for i, m := range a.Managers {
		if strings.EqualFold(m.Email, email) {
			return i
		}
	}
	return -1
}

// ServiceAccountRepository is the persistence capability consumed by
// ServiceAccountService.
type ServiceAccountRepository interface {
	// CreateServiceAccount stores a new record and fails with
	// ErrServiceAccountExists if the name is taken.
	CreateServiceAccount(ctx context.Context, account ServiceAccount) error
	// GetServiceAccount returns ErrServiceAccountNotFound for unknown names.
	GetServiceAccount(ctx context.Context, name string) (ServiceAccount, error)
	// UpdateServiceAccount applies update to the current record and stores the
	// result, retrying when a concurrent writer changes it first. update may
	// run more than once and must not have side effects; an error it returns
	// aborts the update unchanged. It returns the stored record.
	UpdateServiceAccount(ctx context.Context, name string, update func(*ServiceAccount) error) (ServiceAccount, error)
	// DeleteServiceAccount removes the record and its manager index entries,
	// or returns ErrServiceAccountNotFound.
	DeleteServiceAccount(ctx context.Context, name string) error
	// ListManagedServiceAccounts returns the accounts that list managerEmail
	// as a manager, ordered by name.
	ListManagedServiceAccounts(ctx context.Context, managerEmail string) ([]ServiceAccount, error)
}

// ServiceAccountService creates service accounts, manages who administers
// them, and mints their keys. Every method requires a verified
// identity-proxy session and, for existing accounts, that the caller manages
// the account; to everyone else an account does not exist.
type ServiceAccountService struct {
	repo   ServiceAccountRepository
	tokens *TokenService
	now    func() time.Time
	domain string
}

// NewServiceAccountService returns a service backed by repo. Account keys are
// minted through tokens. domain is the reserved email domain accounts act
// under; empty selects DefaultServiceAccountDomain.
func NewServiceAccountService(repo ServiceAccountRepository, tokens *TokenService, domain string) *ServiceAccountService {
	if domain == "" {
		domain = DefaultServiceAccountDomain
	}
	return &ServiceAccountService{repo: repo, tokens: tokens, now: time.Now, domain: strings.ToLower(domain)}
}

// Domain returns the reserved service account email domain.
func (s *ServiceAccountService) Domain() string {
	return s.domain
}

// requireSession rejects callers that aren't a person with a verified
// identity-proxy session.
func (s *ServiceAccountService) requireSession(caller Principal) error {
	if !canManage(caller) || caller.Kind == PrincipalKindServiceAccount || InServiceAccountDomain(caller.Email, s.domain) {
		return ErrSessionRequired
	}
	return nil
}

// authorize loads the account and checks the caller manages it. Non-managers
// get ErrServiceAccountNotFound so names don't leak.
func (s *ServiceAccountService) authorize(ctx context.Context, caller Principal, name string) (ServiceAccount, error) {
	if err := s.requireSession(caller); err != nil {
		return ServiceAccount{}, err
	}
	account, err := s.repo.GetServiceAccount(ctx, name)
	if err != nil {
		return ServiceAccount{}, err
	}
	if !account.HasManager(caller.Email) {
		return ServiceAccount{}, ErrServiceAccountNotFound
	}
	return account, nil
}

// update applies change to the account when the caller still manages it at
// write time.
func (s *ServiceAccountService) update(ctx context.Context, caller Principal, name string, change func(*ServiceAccount) error) (ServiceAccount, error) {
	if err := s.requireSession(caller); err != nil {
		return ServiceAccount{}, err
	}
	account, err := s.repo.UpdateServiceAccount(ctx, name, func(a *ServiceAccount) error {
		if !a.HasManager(caller.Email) {
			return ErrServiceAccountNotFound
		}
		return change(a)
	})
	if err != nil {
		return ServiceAccount{}, err
	}
	return account, nil
}

// Create makes a new account with the caller as its first manager.
func (s *ServiceAccountService) Create(ctx context.Context, caller Principal, name, description string) (ServiceAccount, error) {
	if err := s.requireSession(caller); err != nil {
		return ServiceAccount{}, err
	}
	if !ValidServiceAccountName(name) {
		return ServiceAccount{}, fmt.Errorf("%w: name must be 3-40 lowercase letters, digits or hyphens, starting and ending with a letter or digit", ErrInvalidServiceAccount)
	}
	description, err := cleanDescription(description)
	if err != nil {
		return ServiceAccount{}, err
	}
	now := s.now().UTC()
	account := ServiceAccount{
		Name:        name,
		Email:       name + "@" + s.domain,
		Description: description,
		CreatedBy:   caller.Email,
		CreatedAt:   now,
		Managers:    []Manager{{Email: caller.Email, AddedBy: caller.Email, AddedAt: now}},
	}
	if err := s.repo.CreateServiceAccount(ctx, account); err != nil {
		return ServiceAccount{}, fmt.Errorf("creating service account: %w", err)
	}
	return account, nil
}

// Get returns an account the caller manages.
func (s *ServiceAccountService) Get(ctx context.Context, caller Principal, name string) (ServiceAccount, error) {
	account, err := s.authorize(ctx, caller, name)
	if err != nil {
		return ServiceAccount{}, wrapServiceAccountError("getting service account", err)
	}
	return account, nil
}

// List returns the accounts the caller manages.
func (s *ServiceAccountService) List(ctx context.Context, caller Principal) ([]ServiceAccount, error) {
	if err := s.requireSession(caller); err != nil {
		return nil, err
	}
	accounts, err := s.repo.ListManagedServiceAccounts(ctx, caller.Email)
	if err != nil {
		return nil, fmt.Errorf("listing service accounts: %w", err)
	}
	return accounts, nil
}

// UpdateDescription changes an account's description.
func (s *ServiceAccountService) UpdateDescription(ctx context.Context, caller Principal, name, description string) (ServiceAccount, error) {
	description, err := cleanDescription(description)
	if err != nil {
		return ServiceAccount{}, err
	}
	account, err := s.update(ctx, caller, name, func(a *ServiceAccount) error {
		a.Description = description
		return nil
	})
	if err != nil {
		return ServiceAccount{}, wrapServiceAccountError("updating service account", err)
	}
	return account, nil
}

// AddManager lets another person administer the account. Adding an existing
// manager changes nothing.
func (s *ServiceAccountService) AddManager(ctx context.Context, caller Principal, name, email string) (ServiceAccount, error) {
	if err := s.requireSession(caller); err != nil {
		return ServiceAccount{}, err
	}
	manager, err := s.normalizeManager(email)
	if err != nil {
		return ServiceAccount{}, err
	}
	now := s.now().UTC()
	account, err := s.update(ctx, caller, name, func(a *ServiceAccount) error {
		if !a.HasManager(manager) {
			a.Managers = append(a.Managers, Manager{Email: manager, AddedBy: caller.Email, AddedAt: now})
		}
		return nil
	})
	if err != nil {
		return ServiceAccount{}, wrapServiceAccountError("adding service account manager", err)
	}
	return account, nil
}

// RemoveManager stops a person administering the account. Keys they minted
// stay valid. The last manager can't be removed.
func (s *ServiceAccountService) RemoveManager(ctx context.Context, caller Principal, name, email string) (ServiceAccount, error) {
	if err := s.requireSession(caller); err != nil {
		return ServiceAccount{}, err
	}
	manager, err := s.normalizeManager(email)
	if err != nil {
		return ServiceAccount{}, err
	}
	account, err := s.update(ctx, caller, name, func(a *ServiceAccount) error {
		i := a.managerIndex(manager)
		if i < 0 {
			return ErrManagerNotFound
		}
		if len(a.Managers) == 1 {
			return ErrLastManager
		}
		managers := make([]Manager, 0, len(a.Managers)-1)
		managers = append(managers, a.Managers[:i]...)
		a.Managers = append(managers, a.Managers[i+1:]...)
		return nil
	})
	if err != nil {
		return ServiceAccount{}, wrapServiceAccountError("removing service account manager", err)
	}
	return account, nil
}

// Delete revokes every key the account has, then deletes the account. It
// returns how many keys were revoked.
func (s *ServiceAccountService) Delete(ctx context.Context, caller Principal, name string) (int, error) {
	account, err := s.authorize(ctx, caller, name)
	if err != nil {
		return 0, wrapServiceAccountError("deleting service account", err)
	}
	keys, err := s.tokens.ListFor(ctx, caller, account.Email)
	if err != nil {
		return 0, fmt.Errorf("listing service account keys: %w", err)
	}
	revoked := 0
	for _, key := range keys {
		if err := s.tokens.RevokeFor(ctx, caller, account.Email, key.ID); err != nil {
			if errors.Is(err, ErrTokenNotFound) {
				continue
			}
			return revoked, fmt.Errorf("revoking service account key: %w", err)
		}
		revoked++
	}
	if err := s.repo.DeleteServiceAccount(ctx, account.Name); err != nil {
		return revoked, wrapServiceAccountError("deleting service account", err)
	}
	return revoked, nil
}

// CreateToken mints an API key that acts as the account and returns its
// plaintext, which must be shown once.
func (s *ServiceAccountService) CreateToken(ctx context.Context, caller Principal, name, keyName string, ttl time.Duration) (string, Token, error) {
	account, err := s.authorize(ctx, caller, name)
	if err != nil {
		return "", Token{}, wrapServiceAccountError("minting service account key", err)
	}
	return s.tokens.CreateFor(ctx, caller, account.Email, keyName, ttl)
}

// ListTokens returns the account's keys, including ones other managers minted.
func (s *ServiceAccountService) ListTokens(ctx context.Context, caller Principal, name string) ([]Token, error) {
	account, err := s.authorize(ctx, caller, name)
	if err != nil {
		return nil, wrapServiceAccountError("listing service account keys", err)
	}
	return s.tokens.ListFor(ctx, caller, account.Email)
}

// RevokeToken deletes one of the account's keys.
func (s *ServiceAccountService) RevokeToken(ctx context.Context, caller Principal, name, id string) error {
	account, err := s.authorize(ctx, caller, name)
	if err != nil {
		return wrapServiceAccountError("revoking service account key", err)
	}
	return s.tokens.RevokeFor(ctx, caller, account.Email, id)
}

// normalizeManager returns the canonical manager address. Managers are
// people, so an address in the service account domain is refused.
func (s *ServiceAccountService) normalizeManager(email string) (string, error) {
	normalized := NormalizeEmail(email)
	if normalized == "" {
		return "", fmt.Errorf("%w: a valid email address is required", ErrInvalidManager)
	}
	if InServiceAccountDomain(normalized, s.domain) {
		return "", fmt.Errorf("%w: managers are people, not service accounts", ErrInvalidManager)
	}
	return normalized, nil
}

func cleanDescription(description string) (string, error) {
	description = strings.TrimSpace(description)
	if utf8.RuneCountInString(description) > maxServiceAccountDescriptionLength {
		return "", fmt.Errorf("%w: description must be at most %d characters", ErrInvalidServiceAccount, maxServiceAccountDescriptionLength)
	}
	return description, nil
}

// wrapServiceAccountError adds context to unexpected failures and passes the
// named errors callers branch on through unchanged.
func wrapServiceAccountError(action string, err error) error {
	switch {
	case errors.Is(err, ErrSessionRequired),
		errors.Is(err, ErrServiceAccountNotFound),
		errors.Is(err, ErrManagerNotFound),
		errors.Is(err, ErrLastManager):
		return err
	}
	return fmt.Errorf("%s: %w", action, err)
}
