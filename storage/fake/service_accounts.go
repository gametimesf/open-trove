package fake

import (
	"context"
	"sort"

	"github.com/gametimesf/open-trove/auth"
)

// CreateServiceAccount stores an account, failing if the name exists.
func (s *Store) CreateServiceAccount(_ context.Context, account auth.ServiceAccount) error {
	if !auth.ValidServiceAccountName(account.Name) {
		return auth.ErrInvalidServiceAccount
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.accounts[account.Name]; ok {
		return auth.ErrServiceAccountExists
	}
	s.accounts[account.Name] = cloneAccount(account)
	return nil
}

// GetServiceAccount returns an account or auth.ErrServiceAccountNotFound.
func (s *Store) GetServiceAccount(_ context.Context, name string) (auth.ServiceAccount, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	account, ok := s.accounts[name]
	if !ok {
		return auth.ServiceAccount{}, auth.ErrServiceAccountNotFound
	}
	return cloneAccount(account), nil
}

// UpdateServiceAccount applies update atomically; an error from update
// leaves the account unchanged.
func (s *Store) UpdateServiceAccount(_ context.Context, name string, update func(*auth.ServiceAccount) error) (auth.ServiceAccount, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	account, ok := s.accounts[name]
	if !ok {
		return auth.ServiceAccount{}, auth.ErrServiceAccountNotFound
	}
	account = cloneAccount(account)
	if err := update(&account); err != nil {
		return auth.ServiceAccount{}, err
	}
	s.accounts[name] = cloneAccount(account)
	return account, nil
}

// DeleteServiceAccount removes an account.
func (s *Store) DeleteServiceAccount(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.accounts[name]; !ok {
		return auth.ErrServiceAccountNotFound
	}
	delete(s.accounts, name)
	return nil
}

// ListManagedServiceAccounts returns the accounts managerEmail manages,
// ordered by name.
func (s *Store) ListManagedServiceAccounts(_ context.Context, managerEmail string) ([]auth.ServiceAccount, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	accounts := make([]auth.ServiceAccount, 0, len(s.accounts))
	for _, account := range s.accounts {
		if account.HasManager(managerEmail) {
			accounts = append(accounts, cloneAccount(account))
		}
	}
	sort.Slice(accounts, func(i, j int) bool { return accounts[i].Name < accounts[j].Name })
	return accounts, nil
}

func cloneAccount(account auth.ServiceAccount) auth.ServiceAccount {
	account.Managers = append(make([]auth.Manager, 0, len(account.Managers)), account.Managers...)
	return account
}
