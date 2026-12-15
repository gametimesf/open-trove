package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/gametimesf/open-trove/auth"
)

// Service account records live at _service_accounts/<name>.json. An empty
// marker at _sa_managers/<sha256(email)>/<name> lets a person list the
// accounts they manage without scanning every record. The record is the
// source of truth: a marker whose record doesn't list the person is ignored.
const (
	serviceAccountPrefix = "_service_accounts/"
	saManagerPrefix      = "_sa_managers/"

	serviceAccountUpdateAttempts = 5
	serviceAccountUpdateTimeout  = 3 * time.Second
)

func serviceAccountKey(name string) string {
	return serviceAccountPrefix + name + ".json"
}

func saManagerMarkerPrefix(email string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
	return saManagerPrefix + hex.EncodeToString(sum[:]) + "/"
}

func managerEmails(account auth.ServiceAccount) []string {
	emails := make([]string, 0, len(account.Managers))
	for _, m := range account.Managers {
		emails = append(emails, strings.ToLower(m.Email))
	}
	return emails
}

func (s *s3Store) putManagerMarker(ctx context.Context, email, name string) error {
	if _, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(saManagerMarkerPrefix(email) + name),
		Body:   bytes.NewReader(nil),
	}); err != nil {
		return fmt.Errorf("indexing service account manager: %w", err)
	}
	return nil
}

func (s *s3Store) deleteManagerMarker(ctx context.Context, email, name string) error {
	if _, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(saManagerMarkerPrefix(email) + name),
	}); err != nil {
		return fmt.Errorf("deleting service account manager index: %w", err)
	}
	return nil
}

func (s *s3Store) CreateServiceAccount(ctx context.Context, account auth.ServiceAccount) error {
	if !auth.ValidServiceAccountName(account.Name) {
		return fmt.Errorf("%w: invalid name", auth.ErrInvalidServiceAccount)
	}
	data, err := json.Marshal(account)
	if err != nil {
		return fmt.Errorf("marshaling service account: %w", err)
	}
	// Markers go first: one left behind by a failed or conflicting create is
	// ignored until a record lists the person.
	for _, email := range managerEmails(account) {
		if err := s.putManagerMarker(ctx, email, account.Name); err != nil {
			return err
		}
	}
	if _, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(s.bucket),
		Key:         aws.String(serviceAccountKey(account.Name)),
		Body:        bytes.NewReader(data),
		ContentType: aws.String("application/json"),
		IfNoneMatch: aws.String("*"),
	}); err != nil {
		if s3ErrorCode(err, "PreconditionFailed", "ConditionalRequestConflict") {
			return auth.ErrServiceAccountExists
		}
		return fmt.Errorf("creating service account: %w", err)
	}
	return nil
}

func (s *s3Store) GetServiceAccount(ctx context.Context, name string) (auth.ServiceAccount, error) {
	account, _, err := s.getServiceAccount(ctx, name)
	return account, err
}

// getServiceAccount also returns the record's ETag for conditional updates.
func (s *s3Store) getServiceAccount(ctx context.Context, name string) (auth.ServiceAccount, string, error) {
	if !auth.ValidServiceAccountName(name) {
		return auth.ServiceAccount{}, "", auth.ErrServiceAccountNotFound
	}
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(serviceAccountKey(name)),
	})
	if err != nil {
		if s3ErrorCode(err, "NoSuchKey", "NotFound") {
			return auth.ServiceAccount{}, "", auth.ErrServiceAccountNotFound
		}
		return auth.ServiceAccount{}, "", fmt.Errorf("getting service account: %w", err)
	}
	var account auth.ServiceAccount
	decodeErr := json.NewDecoder(out.Body).Decode(&account)
	closeErr := out.Body.Close()
	if decodeErr != nil {
		return auth.ServiceAccount{}, "", fmt.Errorf("decoding service account: %w", decodeErr)
	}
	if closeErr != nil {
		return auth.ServiceAccount{}, "", fmt.Errorf("closing service account: %w", closeErr)
	}
	return account, aws.ToString(out.ETag), nil
}

// UpdateServiceAccount mirrors updateManifest: read, apply, write with
// If-Match, and retry when another writer got there first.
func (s *s3Store) UpdateServiceAccount(ctx context.Context, name string, update func(*auth.ServiceAccount) error) (auth.ServiceAccount, error) {
	ctx, cancel := context.WithTimeout(ctx, serviceAccountUpdateTimeout)
	defer cancel()
	for attempt := 0; attempt < serviceAccountUpdateAttempts; attempt++ {
		account, etag, err := s.getServiceAccount(ctx, name)
		if err != nil {
			return auth.ServiceAccount{}, err
		}
		before := managerEmails(account)
		if err := update(&account); err != nil {
			return auth.ServiceAccount{}, err
		}
		data, err := json.Marshal(account)
		if err != nil {
			return auth.ServiceAccount{}, fmt.Errorf("marshaling service account: %w", err)
		}
		after := managerEmails(account)
		added, removed := diffEmails(before, after)
		// Index new managers before the record lists them.
		for _, email := range added {
			if err := s.putManagerMarker(ctx, email, name); err != nil {
				return auth.ServiceAccount{}, err
			}
		}
		_, err = s.client.PutObject(ctx, &s3.PutObjectInput{
			Bucket:      aws.String(s.bucket),
			Key:         aws.String(serviceAccountKey(name)),
			Body:        bytes.NewReader(data),
			ContentType: aws.String("application/json"),
			IfMatch:     aws.String(etag),
		})
		if err == nil {
			for _, email := range removed {
				if err := s.deleteManagerMarker(ctx, email, name); err != nil {
					return auth.ServiceAccount{}, err
				}
			}
			return account, nil
		}
		if s3ErrorCode(err, "NoSuchKey", "NotFound") {
			return auth.ServiceAccount{}, auth.ErrServiceAccountNotFound
		}
		if !s3ErrorCode(err, "PreconditionFailed", "ConditionalRequestConflict") {
			return auth.ServiceAccount{}, fmt.Errorf("putting service account: %w", err)
		}
		if attempt+1 < serviceAccountUpdateAttempts {
			timer := time.NewTimer(time.Duration(attempt+1) * 10 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return auth.ServiceAccount{}, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return auth.ServiceAccount{}, fmt.Errorf("service account update conflict after %d attempts", serviceAccountUpdateAttempts)
}

func (s *s3Store) DeleteServiceAccount(ctx context.Context, name string) error {
	account, err := s.GetServiceAccount(ctx, name)
	if err != nil {
		return err
	}
	// Delete the record first so the account is gone even if index cleanup fails.
	if _, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(serviceAccountKey(name)),
	}); err != nil {
		return fmt.Errorf("deleting service account: %w", err)
	}
	for _, email := range managerEmails(account) {
		if err := s.deleteManagerMarker(ctx, email, name); err != nil {
			return err
		}
	}
	return nil
}

func (s *s3Store) ListManagedServiceAccounts(ctx context.Context, managerEmail string) ([]auth.ServiceAccount, error) {
	if strings.TrimSpace(managerEmail) == "" {
		return nil, nil
	}
	var (
		accounts     []auth.ServiceAccount
		continuation *string
	)
	for {
		out, err := s.client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{
			Bucket:            aws.String(s.bucket),
			Prefix:            aws.String(saManagerMarkerPrefix(managerEmail)),
			ContinuationToken: continuation,
		})
		if err != nil {
			return nil, fmt.Errorf("listing service accounts: %w", err)
		}
		for _, object := range out.Contents {
			account, err := s.GetServiceAccount(ctx, path.Base(aws.ToString(object.Key)))
			if err != nil {
				// A marker outlives its record when cleanup failed.
				if errors.Is(err, auth.ErrServiceAccountNotFound) {
					continue
				}
				return nil, err
			}
			if account.HasManager(managerEmail) {
				accounts = append(accounts, account)
			}
		}
		if !aws.ToBool(out.IsTruncated) || out.NextContinuationToken == nil {
			break
		}
		continuation = out.NextContinuationToken
	}
	sort.Slice(accounts, func(i, j int) bool { return accounts[i].Name < accounts[j].Name })
	return accounts, nil
}

// diffEmails returns the addresses only in after (added) and only in before
// (removed).
func diffEmails(before, after []string) (added, removed []string) {
	was := make(map[string]struct{}, len(before))
	for _, email := range before {
		was[email] = struct{}{}
	}
	is := make(map[string]struct{}, len(after))
	for _, email := range after {
		is[email] = struct{}{}
		if _, ok := was[email]; !ok {
			added = append(added, email)
		}
	}
	for _, email := range before {
		if _, ok := is[email]; !ok {
			removed = append(removed, email)
		}
	}
	return added, removed
}
