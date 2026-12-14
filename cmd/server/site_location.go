package main

import (
	"errors"
	"path"
	"strings"
)

// siteEntryPage is the page a multi-page site opens on.
const siteEntryPage = "index.html"

// maxSiteLocationLength bounds a site location in comment anchors and links.
const maxSiteLocationLength = 2048

var (
	// errInvalidSiteLocation reports a site location that escapes the site or
	// contains characters a page address cannot.
	errInvalidSiteLocation = errors.New("invalid site page path")
	// errSiteLocationTooLong reports a site location over maxSiteLocationLength.
	errSiteLocationTooLong = errors.New("site page path is too long")
)

// siteLocation is a page of a multi-page site as a reader sees it: the site
// file it loads plus the query string it was opened with, such as
// index.html?path=/story/button--primary. It is a site's address in viewer
// links (?page=), comment anchors and notifications. Single-page apps choose
// what to show from the query string, so two locations on one file are two
// pages.
type siteLocation struct {
	// Path is the cleaned file path inside the site. It is never empty.
	Path string
	// Query is the raw query string without its "?", exactly as the page's
	// URL carries it. It is compared byte for byte, never decoded.
	Query string
}

// parseSiteLocation validates and normalizes a site location. An empty value,
// or one with only a query string, is on the entry page.
func parseSiteLocation(value string) (siteLocation, error) {
	value = strings.TrimPrefix(strings.TrimSpace(value), "/")
	if len(value) > maxSiteLocationLength {
		return siteLocation{}, errSiteLocationTooLong
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f || r == '#' || r == '\\' {
			return siteLocation{}, errInvalidSiteLocation
		}
	}
	page, query, _ := strings.Cut(value, "?")
	if page == "" {
		page = siteEntryPage
	}
	cleaned := path.Clean(page)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return siteLocation{}, errInvalidSiteLocation
	}
	return siteLocation{Path: cleaned, Query: query}, nil
}

// String returns the location in its canonical form: the path, then "?" and
// the query string when there is one.
func (l siteLocation) String() string {
	if l.Query == "" {
		return l.Path
	}
	return l.Path + "?" + l.Query
}
