// Command backfill-owners records every existing artifact in its owner's
// email-keyed upload manifest (_owners/<hash>.json) so My Trove lists uploads
// made before that manifest existed, including CLI, API, and MCP uploads.
//
// It walks single-file objects and site manifests (_sites/*.json), reads each
// artifact's owner email, and records it with the object's LastModified time as
// the activity time. Re-runs are idempotent and never move a time backwards.
// The default is a dry run that prints counts per owner hash, never emails.
//
//	go run ./cmd/backfill-owners --bucket trove-uploads-staging
//	go run ./cmd/backfill-owners --bucket trove-uploads-staging -apply
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/gametimesf/open-trove/internal/config"
	"github.com/gametimesf/open-trove/storage"
)

const (
	sitesPrefix      = "_sites/"
	siteManifestExt  = ".json"
	siteContentType  = "text/html; charset=utf-8"
	ownerHashDisplay = 12
)

// entry is a listed bucket object.
type entry struct {
	Key          string
	LastModified time.Time
}

// source lists the bucket's candidate objects.
type source interface {
	List(ctx context.Context) ([]entry, error)
}

// ownerStore is the part of storage.Store the backfill uses.
type ownerStore interface {
	Metadata(ctx context.Context, slug string) (*storage.FileMetadata, error)
	GetSiteManifest(ctx context.Context, siteSlug string) (*storage.SiteManifest, error)
	RecordOwnedUpload(ctx context.Context, ownerEmail string, record storage.ActivityRecord) error
}

// summary is the outcome of a run.
type summary struct {
	Scanned   int
	WithOwner int
	NoOwner   int
	Written   int
	Errors    int
	PerOwner  map[string]int // owner hash -> artifact count
}

// errIncomplete reports that some artifacts could not be read or recorded.
// The run still finishes and prints its summary; re-running is safe.
var errIncomplete = errors.New("some artifacts failed, see ERROR lines")

type found struct {
	email  string
	record storage.ActivityRecord
}

func main() {
	var (
		bucket      = flag.String("bucket", "", "S3 bucket (defaults to cfg.Store.S3.Bucket)")
		apply       = flag.Bool("apply", false, "write owner manifests (default is a dry run)")
		concurrency = flag.Int("concurrency", 4, "parallel owner lookups")
	)
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("loading config: %v", err)
	}
	if *bucket != "" {
		cfg.Store.S3.Bucket = *bucket
	}
	if cfg.Store.S3.Bucket == "" {
		log.Fatal("backfill-owners: no bucket configured (set --bucket or cfg.Store.S3.Bucket)")
	}

	ctx := context.Background()
	store, err := storage.NewStore(ctx, cfg.Store)
	if err != nil {
		log.Fatalf("building store: %v", err)
	}
	client, err := newS3Client(cfg.Store.S3.Endpoint, cfg.Store.S3.Region)
	if err != nil {
		log.Fatalf("building S3 client: %v", err)
	}

	mode := "dry-run"
	if *apply {
		mode = "apply"
	}
	log.Printf("backfill-owners: bucket=%s mode=%s", cfg.Store.S3.Bucket, mode)
	sum, err := run(ctx, s3Source{client: client, bucket: cfg.Store.S3.Bucket}, store, *apply, *concurrency)
	printSummary(os.Stdout, sum, *apply)
	if err != nil {
		log.Fatalf("backfill-owners: %v", err)
	}
}

// run reads each artifact's owner concurrently, then (when apply is set)
// records them sequentially so writers to one owner's manifest never contend.
func run(ctx context.Context, src source, store ownerStore, apply bool, concurrency int) (summary, error) {
	sum := summary{PerOwner: make(map[string]int)}
	entries, err := src.List(ctx)
	if err != nil {
		return sum, fmt.Errorf("listing bucket: %w", err)
	}
	if concurrency < 1 {
		concurrency = 1
	}

	type result struct {
		found *found
		err   error
	}
	results := make([]result, len(entries))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				f, err := lookup(ctx, store, entries[i])
				results[i] = result{found: f, err: err}
			}
		}()
	}
	for i := range entries {
		jobs <- i
	}
	close(jobs)
	wg.Wait()

	for i, r := range results {
		sum.Scanned++
		switch {
		case r.err != nil:
			sum.Errors++
			log.Printf("ERROR reading owner key=%q: %v", entries[i].Key, r.err)
		case r.found == nil:
			sum.NoOwner++
		default:
			sum.WithOwner++
			sum.PerOwner[storage.OwnerHash(r.found.email)]++
			if !apply {
				continue
			}
			if err := store.RecordOwnedUpload(ctx, r.found.email, r.found.record); err != nil {
				sum.Errors++
				log.Printf("ERROR recording owned upload slug=%s: %v", r.found.record.Slug, err)
				continue
			}
			sum.Written++
		}
	}
	if sum.Errors > 0 {
		return sum, fmt.Errorf("%w: errors=%d", errIncomplete, sum.Errors)
	}
	return sum, nil
}

// lookup returns the artifact's owner and activity record, or nil when it has
// no valid owner email.
func lookup(ctx context.Context, store ownerStore, e entry) (*found, error) {
	at := e.LastModified.UTC().Format(time.RFC3339Nano)
	if strings.HasPrefix(e.Key, sitesPrefix) {
		slug := strings.TrimSuffix(strings.TrimPrefix(e.Key, sitesPrefix), siteManifestExt)
		manifest, err := store.GetSiteManifest(ctx, slug)
		if err != nil {
			return nil, fmt.Errorf("getting site manifest: %w", err)
		}
		return newFound(manifest.OwnerEmail, storage.ActivityRecord{Slug: slug, Filename: slug, ContentType: siteContentType, At: at}), nil
	}
	meta, err := store.Metadata(ctx, e.Key)
	if err != nil {
		return nil, fmt.Errorf("getting metadata: %w", err)
	}
	return newFound(meta.OwnerEmail, storage.ActivityRecord{Slug: e.Key, Filename: meta.Filename, ContentType: meta.ContentType, At: at}), nil
}

func newFound(email string, record storage.ActivityRecord) *found {
	if storage.OwnerHash(email) == "" {
		return nil
	}
	record.UserEmail, record.OwnerEmail = email, email
	return &found{email: email, record: record}
}

func printSummary(w io.Writer, sum summary, apply bool) {
	hashes := make([]string, 0, len(sum.PerOwner))
	for h := range sum.PerOwner {
		hashes = append(hashes, h)
	}
	sort.Strings(hashes)
	for _, h := range hashes {
		fmt.Fprintf(w, "owner %s artifacts=%d\n", h[:ownerHashDisplay], sum.PerOwner[h])
	}
	mode := "dry-run (pass -apply to write)"
	if apply {
		mode = "applied"
	}
	fmt.Fprintf(w, "scanned=%d with_owner=%d without_owner=%d written=%d errors=%d owners=%d mode=%s\n",
		sum.Scanned, sum.WithOwner, sum.NoOwner, sum.Written, sum.Errors, len(sum.PerOwner), mode)
}

// s3Source lists single-file objects and site manifests, skipping every other
// internal (_*) key and nested site assets.
type s3Source struct {
	client *s3.Client
	bucket string
}

func (s s3Source) List(ctx context.Context) ([]entry, error) {
	var (
		out  []entry
		next *string
	)
	for {
		page, err := s.client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(s.bucket), ContinuationToken: next})
		if err != nil {
			return nil, err
		}
		for _, obj := range page.Contents {
			key := aws.ToString(obj.Key)
			if !isArtifactKey(key) {
				continue
			}
			out = append(out, entry{Key: key, LastModified: aws.ToTime(obj.LastModified)})
		}
		if page.NextContinuationToken == nil {
			return out, nil
		}
		next = page.NextContinuationToken
	}
}

// isArtifactKey reports whether a bucket key is a top-level artifact object or
// a site manifest.
func isArtifactKey(key string) bool {
	if strings.HasPrefix(key, sitesPrefix) {
		rest := strings.TrimPrefix(key, sitesPrefix)
		return strings.HasSuffix(rest, siteManifestExt) && !strings.Contains(rest, "/")
	}
	return key != "" && !strings.HasPrefix(key, "_") && !strings.Contains(key, "/")
}

func newS3Client(endpoint, region string) (*s3.Client, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var loadOpts []func(*awsconfig.LoadOptions) error
	if region != "" {
		loadOpts = append(loadOpts, awsconfig.WithRegion(region))
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, loadOpts...)
	if err != nil {
		return nil, fmt.Errorf("loading AWS config: %w", err)
	}
	var s3Opts []func(*s3.Options)
	if endpoint != "" {
		s3Opts = append(s3Opts, func(o *s3.Options) {
			o.BaseEndpoint = aws.String(endpoint)
			o.UsePathStyle = true
		})
	}
	return s3.NewFromConfig(awsCfg, s3Opts...), nil
}
