package main

import (
	"errors"
	"strings"
	"testing"
)

func TestParseSiteLocation(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    string
		wantErr error
	}{
		{name: "empty is the entry page", value: "", want: "index.html"},
		{name: "plain page", value: "reports/summary.html", want: "reports/summary.html"},
		{name: "leading slash", value: "/pricing.html", want: "pricing.html"},
		{name: "query string kept raw", value: "index.html?path=/story/a--b&args=x:1", want: "index.html?path=/story/a--b&args=x:1"},
		{name: "encoded query not decoded", value: "index.html?q=a%2Fb+c", want: "index.html?q=a%2Fb+c"},
		{name: "query on the entry page", value: "?path=/story/a", want: "index.html?path=/story/a"},
		{name: "path cleaned", value: "docs/./guide.html", want: "docs/guide.html"},
		{name: "file name with a space", value: "my page.html", want: "my page.html"},
		{name: "traversal", value: "../other/index.html", wantErr: errInvalidSiteLocation},
		{name: "traversal hidden by cleaning", value: "a/../../b.html", wantErr: errInvalidSiteLocation},
		{name: "fragment is not part of a location", value: "index.html#top", wantErr: errInvalidSiteLocation},
		{name: "backslash", value: `a\b.html`, wantErr: errInvalidSiteLocation},
		{name: "control character", value: "a\nb.html", wantErr: errInvalidSiteLocation},
		{name: "too long", value: "index.html?q=" + strings.Repeat("x", maxSiteLocationLength), wantErr: errSiteLocationTooLong},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseSiteLocation(tt.value)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("parseSiteLocation(%q) error = %v, want %v", tt.value, err, tt.wantErr)
			}
			if tt.wantErr == nil && got.String() != tt.want {
				t.Fatalf("parseSiteLocation(%q) = %q, want %q", tt.value, got.String(), tt.want)
			}
		})
	}
}
