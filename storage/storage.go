// Package storage defines the store interface, shared types, and backend
// implementations for trove. Use NewStore to create a store by type name.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/gametimesf/open-trove/auth"
	"github.com/gametimesf/open-trove/comments"
	"github.com/gametimesf/open-trove/intake"
	"github.com/gametimesf/open-trove/internal/config"
	"github.com/gametimesf/open-trove/preview"
)

var (
	ErrSlugConflict = errors.New("slug already exists")
	ErrNotFound     = errors.New("object not found")
	// ErrVersionMismatch means a conditional write found a different version
	// (or no object) at the slug.
	ErrVersionMismatch = errors.New("artifact version mismatch")
)

// Store is the interface that storage backends must implement.
type Store interface {
	comments.Repository
	auth.TokenRepository
	auth.ServiceAccountRepository
	preview.CardRepository
	intake.VerdictCache

	Put(ctx context.Context, slug string, body io.Reader, opts PutOptions) error
	Get(ctx context.Context, slug string, rangeHeader string) (io.ReadCloser, *FileMetadata, error)
	Delete(ctx context.Context, slug string) error
	Metadata(ctx context.Context, slug string) (*FileMetadata, error)
	RecordUpload(ctx context.Context, userID string, record ActivityRecord) error
	RecordView(ctx context.Context, userID string, record ActivityRecord) error
	GetManifest(ctx context.Context, userID string) (*UserManifest, error)
	// RecordOwnedUpload adds an upload to the manifest keyed by the owner's
	// email, so it is listed no matter which client uploaded it. An empty
	// email is a no-op. A record with no At is stamped with the current time.
	RecordOwnedUpload(ctx context.Context, ownerEmail string, record ActivityRecord) error
	// ListOwnedUploads returns the uploads recorded for the owner's email.
	ListOwnedUploads(ctx context.Context, ownerEmail string) ([]ActivityRecord, error)

	// Site (multi-file) operations
	PutSiteFile(ctx context.Context, siteSlug, path string, body io.Reader, contentType string) error
	GetSiteFile(ctx context.Context, siteSlug, path string) (io.ReadCloser, *FileMetadata, error)
	HeadSiteFile(ctx context.Context, siteSlug, path string) (*FileMetadata, error)
	HeadSite(ctx context.Context, siteSlug string) (bool, error)
	PutSiteManifest(ctx context.Context, siteSlug string, m *SiteManifest) error
	GetSiteManifest(ctx context.Context, siteSlug string) (*SiteManifest, error)
}

// PutOptions describes a file upload, including attribution (not authorization).
type PutOptions struct {
	ContentType string
	Filename    string
	OwnerEmail  string
	CustomSlug  bool
	Overwrite   bool
	// IfMatch, when set, replaces the object only if its current Version
	// equals this value; otherwise Put returns ErrVersionMismatch.
	IfMatch string
}

// SiteManifest tracks metadata for a multi-file site upload.
type SiteManifest struct {
	Entry      string `json:"entry"`
	FileCount  int    `json:"file_count"`
	OwnerEmail string `json:"owner_email,omitempty"`
	// Version identifies the uploaded ZIP's content; empty for sites
	// uploaded before versions existed.
	Version string `json:"version,omitempty"`
}

// FileMetadata holds metadata about a stored file.
type FileMetadata struct {
	OwnerEmail     string // uploader attribution, not verified ownership
	ContentType    string
	Filename       string
	Version        string // storage-backed version identifier, currently the S3 ETag
	CustomSlug     bool
	Flagged        bool     // intake scanner detected sensitive content
	FlagReason     string   // human-readable reason from the inspector
	FlagCategories []string // tags like "hr", "executive", "customer_pii"
	ContentRange   string   // set on 206 partial-content responses
	ContentLength  int64    // bytes in this response body; set on 206 partial-content responses
}

// ActivityRecord represents a single upload or view event.
type ActivityRecord struct {
	Slug        string `json:"slug"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	UserEmail   string `json:"user_email,omitempty"`
	OwnerEmail  string `json:"owner_email,omitempty"`
	At          string `json:"at"`
}

// UserManifest tracks a user's upload and view history.
type UserManifest struct {
	Uploads []ActivityRecord `json:"uploads"`
	Views   []ActivityRecord `json:"views"`
}

// NewStore creates a Store based on the store config's Type field.
func NewStore(ctx context.Context, cfg config.Store) (Store, error) {
	switch cfg.Type {
	case "s3":
		return newS3Store(ctx, S3Config{
			Bucket:   cfg.S3.Bucket,
			Endpoint: cfg.S3.Endpoint,
			Region:   cfg.S3.Region,
		})
	default:
		return nil, fmt.Errorf("storage: unknown store type %q", cfg.Type)
	}
}
