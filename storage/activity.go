package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/gametimesf/open-trove/auth"
)

// OwnerHash returns the hex SHA-256 of the normalized (lowercased) owner
// email, or "" when the email is empty or invalid. It names the owner's
// manifest and is safe to print where the address is not.
func OwnerHash(ownerEmail string) string {
	email := auth.NormalizeEmail(ownerEmail)
	if email == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(email))
	return hex.EncodeToString(sum[:])
}

// stampAt returns at when it is a valid RFC3339Nano time, else the current time.
func stampAt(at string) string {
	if _, err := time.Parse(time.RFC3339Nano, at); err == nil {
		return at
	}
	return time.Now().UTC().Format(time.RFC3339Nano)
}

// MergeUploads combines upload lists into one entry per slug, keeping the
// record with the latest At (later lists win ties). Order follows each slug's
// first appearance.
func MergeUploads(lists ...[]ActivityRecord) []ActivityRecord {
	total := 0
	for _, list := range lists {
		total += len(list)
	}
	out := make([]ActivityRecord, 0, total)
	index := make(map[string]int, total)
	for _, list := range lists {
		for _, record := range list {
			i, seen := index[record.Slug]
			if !seen {
				index[record.Slug] = len(out)
				out = append(out, record)
				continue
			}
			previous, _ := time.Parse(time.RFC3339Nano, out[i].At)
			current, _ := time.Parse(time.RFC3339Nano, record.At)
			if !current.Before(previous) {
				out[i] = record
			}
		}
	}
	return out
}

// RecordView keeps one entry per artifact without allowing a delayed writer to
// move its last-viewed time backwards. Timestamps are supplied by the caller.
func (m *UserManifest) RecordView(record ActivityRecord) {
	// Older artifacts lack object-level attribution, but this browser may have
	// the original upload record. Never use the viewer's email as the owner.
	if record.OwnerEmail == "" {
		var newest time.Time
		for _, upload := range m.Uploads {
			at, _ := time.Parse(time.RFC3339Nano, upload.At)
			if upload.Slug == record.Slug && !at.Before(newest) {
				record.OwnerEmail = upload.OwnerEmail
				if record.OwnerEmail == "" {
					record.OwnerEmail = upload.UserEmail
				}
				newest = at
			}
		}
	}
	m.Views = mergeActivity(m.Views, record)
}

func (m *UserManifest) RecordUpload(record ActivityRecord) {
	m.Uploads = mergeActivity(m.Uploads, record)
}

func mergeActivity(records []ActivityRecord, record ActivityRecord) []ActivityRecord {
	newTime, _ := time.Parse(time.RFC3339Nano, record.At)
	out := make([]ActivityRecord, 0, len(records)+1)
	for _, previous := range records {
		if previous.Slug != record.Slug {
			out = append(out, previous)
			continue
		}
		previousTime, _ := time.Parse(time.RFC3339Nano, previous.At)
		if previousTime.After(newTime) {
			record, newTime = previous, previousTime
		}
	}
	return append(out, record)
}
