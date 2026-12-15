// Package config loads trove application configuration from YAML files.
// It is a leaf package — no domain imports.
package config

import (
	"fmt"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// Config is the top-level application configuration.
type Config struct {
	// Nil selects the embedded default. Append extends it; override replaces it.
	LLMSTxtAppend   *string        `yaml:"llms_txt_append"`
	LLMSTxtOverride *string        `yaml:"llms_txt_override"`
	Port            string         `yaml:"port"`
	BaseURL         string         `yaml:"base_url"`
	Store           Store          `yaml:"store"`
	Intake          Intake         `yaml:"intake"`
	Uploads         Uploads        `yaml:"uploads"`
	ShareURLRules   []ShareURLRule `yaml:"share_url_rules"`
	ContentReview   ContentReview  `yaml:"content_review"`
	Auth            Auth           `yaml:"auth"`
	Slack           Slack          `yaml:"slack"`
	Clients         Clients        `yaml:"clients"`
}

// Clients lists the latest release of known upload clients. A client that
// identifies itself with an older version (X-Trove-Client: name/version) gets
// an update hint in the upload response.
type Clients struct {
	Latest map[string]ClientRelease `yaml:"latest"`
}

// ClientRelease is a client's latest version and how to update to it.
type ClientRelease struct {
	Version string `yaml:"version"`
	Update  string `yaml:"update"` // optional instructions, e.g. "Run /plugin and update trove."
}

// Slack configures the optional Slack app (docs/slack.md). Tokens are read only
// from SLACK_BOT_TOKEN and SLACK_APP_TOKEN, never from YAML.
type Slack struct {
	Enabled       bool `yaml:"enabled"`
	Notifications bool `yaml:"notifications"` // comment DMs; default true
	Unfurls       bool `yaml:"unfurls"`       // link previews over Socket Mode; default true

	BotToken string `yaml:"-"`
	AppToken string `yaml:"-"`
}

// Auth configures verified identity. See docs/authentication.md.
type Auth struct {
	Mode             string           `yaml:"mode"`       // off (default), shadow, enforce
	EnforceOn        string           `yaml:"enforce_on"` // writes (default; "all" is not supported yet)
	CloudflareAccess CloudflareAccess `yaml:"cloudflare_access"`
	Tokens           Tokens           `yaml:"tokens"`
	ServiceAccounts  ServiceAccounts  `yaml:"service_accounts"`
}

// DefaultServiceAccountDomain is the service account email domain when none is
// configured. .invalid is reserved (RFC 2606), so it can't belong to a person.
const DefaultServiceAccountDomain = "service-accounts.invalid"

// ServiceAccounts enables named, non-human principals that people manage and
// mint API keys for. See docs/service-accounts.md.
type ServiceAccounts struct {
	Enabled bool `yaml:"enabled"`
	// Domain is the reserved email domain accounts act under. It defaults to
	// service-accounts.invalid.
	Domain string `yaml:"domain"`
}

// Tokens enables personal access tokens for API and MCP clients.
type Tokens struct {
	Enabled bool `yaml:"enabled"`
}

// CloudflareAccess identifies the Access application whose signed JWTs Trove
// verifies. Neither value is secret.
type CloudflareAccess struct {
	TeamDomain string `yaml:"team_domain"` // e.g. example.cloudflareaccess.com
	Audience   string `yaml:"audience"`    // application audience (AUD) tag
}

// Configured reports whether Cloudflare Access verification is set up.
func (c CloudflareAccess) Configured() bool {
	return c.TeamDomain != "" || c.Audience != ""
}

// Uploads bounds request and ZIP expansion costs. All byte values are literal
// bytes, not compressed sizes.
type Uploads struct {
	MaxBytes         int64 `yaml:"max_bytes"`
	MaxSiteFiles     int   `yaml:"max_site_files"`
	MaxSiteBytes     int64 `yaml:"max_site_bytes"`
	MaxSiteFileBytes int64 `yaml:"max_site_file_bytes"`
}

// ShareURLRule lets a deployment publish selected slugs through an alternate
// URL without adding deployment-specific routing policy to the application.
type ShareURLRule struct {
	SlugPrefix string `yaml:"slug_prefix"`
	BaseURL    string `yaml:"base_url"`
	PathPrefix string `yaml:"path_prefix"`
}

// ContentReview controls the contact shown when an optional intake provider
// flags an upload.
type ContentReview struct {
	ContactName  string `yaml:"contact_name"`
	ContactEmail string `yaml:"contact_email"`
}

// defaultIntakeConcurrency is how many files of one site are inspected at
// once when intake.concurrency is unset.
const defaultIntakeConcurrency = 8

// Intake configures the upload intake pipeline. When Enabled is false,
// the inspector is a no-op and uploads pass straight through.
type Intake struct {
	Enabled      bool   `yaml:"enabled"`
	Provider     string `yaml:"provider"`        // "anthropic"
	Model        string `yaml:"model"`           // e.g. "claude-sonnet-4-6"
	APIKey       string `yaml:"api_key"`         // env-var fallback: ANTHROPIC_API_KEY
	PromptInline string `yaml:"prompt_inline"`   // operator-supplied guidance string
	PromptPath   string `yaml:"prompt_path"`     // operator-supplied guidance file
	FailMode     string `yaml:"fail_mode"`       // "closed" (default) or "open"
	MaxBytes     int    `yaml:"max_check_bytes"` // default 200KB
	TimeoutMS    int    `yaml:"timeout_ms"`      // default 15000
	Concurrency  int    `yaml:"concurrency"`     // files of one site checked at once; default 8
	Endpoint     string `yaml:"endpoint"`        // override; tests / proxies

	// PromptSourceBucket and PromptSourceKey point at the guidance blob
	// in S3. Confidentiality is provided by SSE-KMS on the bucket plus
	// IAM scoping. Refresh polls the source on this interval so updates
	// propagate without restart.
	PromptSourceBucket string `yaml:"prompt_source_bucket"`
	PromptSourceKey    string `yaml:"prompt_source_key"`
	PromptRefresh      string `yaml:"prompt_refresh"` // duration string, e.g. "10m"
}

// Store configures which storage backend to use.
type Store struct {
	Type string   `yaml:"type"`
	S3   S3Config `yaml:"s3"`
}

// S3Config holds S3-specific storage configuration.
type S3Config struct {
	Bucket   string `yaml:"bucket"`
	Endpoint string `yaml:"endpoint,omitempty"`
	Region   string `yaml:"region,omitempty"`
}

// Load reads configuration from a YAML file.
// Resolution order:
//  1. trove-{ENVIRONMENT}.yaml (if ENVIRONMENT env var is set and file exists)
//  2. trove.yaml (if it exists)
func Load() (*Config, error) {
	cfg := &Config{
		Port: "8080",
		Store: Store{
			Type: "s3",
		},
		Uploads: Uploads{
			MaxBytes:         200 << 20,
			MaxSiteFiles:     2_000,
			MaxSiteBytes:     200 << 20,
			MaxSiteFileBytes: 100 << 20,
		},
		ContentReview: ContentReview{
			ContactName: "the site administrator",
		},
		Auth: Auth{
			Mode:      "off",
			EnforceOn: "writes",
		},
		Slack: Slack{
			Notifications: true,
			Unfurls:       true,
		},
	}

	configFile, err := configPath()
	if err != nil {
		return nil, err
	}

	if configFile != "" {
		data, err := os.ReadFile(configFile)
		if err != nil {
			return nil, fmt.Errorf("reading config file: %w", err)
		}
		if err := decodeStrict(data, cfg); err != nil {
			return nil, fmt.Errorf("parsing config file: %w", err)
		}
	}

	if inline := os.Getenv("TROVE_CONFIG_YAML"); inline != "" {
		if err := decodeStrict([]byte(inline), cfg); err != nil {
			return nil, fmt.Errorf("parsing TROVE_CONFIG_YAML: %w", err)
		}
	}

	if value := strings.TrimSpace(os.Getenv("TROVE_PORT")); value != "" {
		cfg.Port = value
	}
	if value := strings.TrimSpace(os.Getenv("TROVE_BASE_URL")); value != "" {
		cfg.BaseURL = value
	}
	cfg.Slack.BotToken = strings.TrimSpace(os.Getenv("SLACK_BOT_TOKEN"))
	cfg.Slack.AppToken = strings.TrimSpace(os.Getenv("SLACK_APP_TOKEN"))

	if cfg.BaseURL == "" {
		cfg.BaseURL = fmt.Sprintf("http://localhost:%s", cfg.Port)
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

// configPath returns the path to the config file to load.
func configPath() (string, error) {
	if explicit := strings.TrimSpace(os.Getenv("TROVE_CONFIG")); explicit != "" {
		if _, err := os.Stat(explicit); err != nil {
			return "", fmt.Errorf("TROVE_CONFIG %q: %w", explicit, err)
		}
		return explicit, nil
	}
	if env := os.Getenv("ENVIRONMENT"); env != "" {
		envPath := fmt.Sprintf("trove-%s.yaml", env)
		if _, err := os.Stat(envPath); err == nil {
			return envPath, nil
		}
	}
	if _, err := os.Stat("trove.yaml"); err == nil {
		return "trove.yaml", nil
	}
	return "", nil
}

func decodeStrict(data []byte, cfg *Config) error {
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	return decoder.Decode(cfg)
}

// Validate rejects configuration that would produce ambiguous or unsafe URLs
// and non-positive resource limits.
func (c *Config) Validate() error {
	if c.LLMSTxtOverride != nil && c.LLMSTxtAppend != nil {
		return fmt.Errorf("config: llms_txt_override and llms_txt_append are mutually exclusive")
	}
	for _, field := range []struct {
		name  string
		value *string
	}{
		{"llms_txt_override", c.LLMSTxtOverride},
		{"llms_txt_append", c.LLMSTxtAppend},
	} {
		if field.value == nil {
			continue
		}
		content := *field.value
		switch {
		case !utf8.ValidString(content):
			return fmt.Errorf("config: %s must be valid UTF-8", field.name)
		case strings.TrimSpace(content) == "":
			return fmt.Errorf("config: %s must not be blank", field.name)
		case len(content) > 64<<10:
			return fmt.Errorf("config: %s must not exceed 65536 bytes", field.name)
		}
	}

	if strings.TrimSpace(c.Port) == "" {
		return fmt.Errorf("config: port is required")
	}
	if err := validateHTTPURL("base_url", c.BaseURL); err != nil {
		return err
	}
	if c.Uploads.MaxBytes <= 0 || c.Uploads.MaxSiteFiles <= 0 ||
		c.Uploads.MaxSiteBytes <= 0 || c.Uploads.MaxSiteFileBytes <= 0 {
		return fmt.Errorf("config: upload limits must be positive")
	}
	switch {
	case c.Intake.Concurrency < 0:
		return fmt.Errorf("config: intake.concurrency cannot be negative")
	case c.Intake.Concurrency == 0:
		c.Intake.Concurrency = defaultIntakeConcurrency
	}
	if c.Uploads.MaxSiteFileBytes > c.Uploads.MaxSiteBytes {
		return fmt.Errorf("config: uploads.max_site_file_bytes cannot exceed uploads.max_site_bytes")
	}
	for i := range c.ShareURLRules {
		rule := &c.ShareURLRules[i]
		rule.SlugPrefix = strings.TrimSpace(rule.SlugPrefix)
		rule.BaseURL = strings.TrimRight(strings.TrimSpace(rule.BaseURL), "/")
		if rule.SlugPrefix == "" {
			return fmt.Errorf("config: share_url_rules[%d].slug_prefix is required", i)
		}
		if strings.ContainsAny(rule.SlugPrefix, "/\\") {
			return fmt.Errorf("config: share_url_rules[%d].slug_prefix cannot contain a slash", i)
		}
		if err := validateHTTPURL(fmt.Sprintf("share_url_rules[%d].base_url", i), rule.BaseURL); err != nil {
			return err
		}
		if rule.PathPrefix != "" {
			if !strings.HasPrefix(rule.PathPrefix, "/") {
				return fmt.Errorf("config: share_url_rules[%d].path_prefix must start with /", i)
			}
			rule.PathPrefix = strings.TrimSuffix(path.Clean(rule.PathPrefix), "/")
		}
	}
	if err := c.Auth.validate(); err != nil {
		return err
	}
	if err := c.Slack.validate(); err != nil {
		return err
	}
	for name, rel := range c.Clients.Latest {
		if name == "" || !ValidVersion(rel.Version) {
			return fmt.Errorf("config: clients.latest.%s.version must be dotted numbers like 1.3.0", name)
		}
	}
	return nil
}

// ValidVersion reports whether v is dotted numbers, e.g. "1.3.0".
func ValidVersion(v string) bool {
	_, ok := parseVersion(v)
	return ok
}

// OlderVersion reports whether a is older than b; both must be valid.
func OlderVersion(a, b string) bool {
	pa, okA := parseVersion(a)
	pb, okB := parseVersion(b)
	if !okA || !okB {
		return false
	}
	for i := range max(len(pa), len(pb)) {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			return x < y
		}
	}
	return false
}

func parseVersion(v string) ([]int, bool) {
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".")
	nums := make([]int, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil, false
		}
		nums = append(nums, n)
	}
	return nums, len(nums) > 0
}

func (s *Slack) validate() error {
	if !s.Enabled {
		return nil
	}
	if !s.Notifications && !s.Unfurls {
		return fmt.Errorf("config: slack.enabled needs notifications or unfurls")
	}
	if !strings.HasPrefix(s.BotToken, "xoxb-") {
		return fmt.Errorf("config: slack.enabled requires SLACK_BOT_TOKEN (a bot token, xoxb-)")
	}
	if s.Unfurls && !strings.HasPrefix(s.AppToken, "xapp-") {
		return fmt.Errorf("config: slack.unfurls requires SLACK_APP_TOKEN (an app-level token, xapp-) for Socket Mode")
	}
	return nil
}

func (a *Auth) validate() error {
	if a.Mode == "" {
		a.Mode = "off"
	}
	if a.EnforceOn == "" {
		a.EnforceOn = "writes"
	}
	switch a.Mode {
	case "off", "shadow", "enforce":
	default:
		return fmt.Errorf("config: auth.mode must be off, shadow, or enforce")
	}
	// "all" would also gate health checks and public assets; it needs a
	// public-route design first (docs/authentication.md).
	if a.EnforceOn != "writes" {
		return fmt.Errorf("config: auth.enforce_on must be writes")
	}
	cf := &a.CloudflareAccess
	cf.TeamDomain = strings.TrimSpace(cf.TeamDomain)
	cf.Audience = strings.TrimSpace(cf.Audience)
	if cf.Configured() {
		if cf.TeamDomain == "" || cf.Audience == "" {
			return fmt.Errorf("config: auth.cloudflare_access requires team_domain and audience")
		}
		if strings.ContainsAny(cf.TeamDomain, "/:") || !strings.Contains(cf.TeamDomain, ".") {
			return fmt.Errorf("config: auth.cloudflare_access.team_domain must be a bare host name")
		}
	}
	if a.Mode != "off" && !cf.Configured() {
		return fmt.Errorf("config: auth.mode %s requires a verified credential source", a.Mode)
	}
	// Tokens are minted only from an identity-proxy session, so they need one.
	if a.Tokens.Enabled && (a.Mode == "off" || !cf.Configured()) {
		return fmt.Errorf("config: auth.tokens requires auth.mode shadow or enforce with cloudflare_access")
	}
	return a.ServiceAccounts.validate(a)
}

// serviceAccountDomainLabel matches one DNS label of the service account domain.
var serviceAccountDomainLabel = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$`)

func (sa *ServiceAccounts) validate(a *Auth) error {
	sa.Domain = strings.ToLower(strings.TrimSpace(sa.Domain))
	if sa.Domain == "" {
		sa.Domain = DefaultServiceAccountDomain
	}
	labels := strings.Split(sa.Domain, ".")
	valid := len(sa.Domain) <= 253 && len(labels) >= 2
	for _, label := range labels {
		valid = valid && len(label) <= 63 && serviceAccountDomainLabel.MatchString(label)
	}
	if !valid {
		return fmt.Errorf("config: auth.service_accounts.domain must be a valid domain name with a dot")
	}
	if !sa.Enabled {
		return nil
	}
	// Accounts are only meaningful with verified identity: managers sign in
	// through the proxy and keys are personal access tokens.
	if !a.Tokens.Enabled {
		return fmt.Errorf("config: auth.service_accounts requires auth.tokens.enabled")
	}
	if !a.CloudflareAccess.Configured() {
		return fmt.Errorf("config: auth.service_accounts requires auth.cloudflare_access")
	}
	if a.Mode == "off" {
		return fmt.Errorf("config: auth.service_accounts requires auth.mode shadow or enforce")
	}
	return nil
}

func validateHTTPURL(field, value string) error {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return fmt.Errorf("config: %s must be an absolute http(s) URL", field)
	}
	return nil
}
