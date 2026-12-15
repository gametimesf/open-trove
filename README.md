# Trove

Self-hosted file sharing for humans and agents. Upload a file, receive a short
URL, and review it in the browser.

Trove renders HTML, Markdown, code, CSV, images, video, and DOCX files; hosts
multi-page sites from ZIP archives; exposes HTTP, OpenAPI, and MCP interfaces;
and keeps persistent comment threads anchored to files, text, and HTML
elements.

## Quick start

```bash
docker compose up
```

Open <http://localhost:8080>. MinIO stores data in a Docker volume, so uploads
survive container restarts.

## Features

- Drag-and-drop, paste, HTTP, and agent uploads
- Custom or generated slugs, overwrite support, and range downloads
- Multi-page site hosting from ZIP files
- Browser and API audit attribution through `X-Trove-User-Email`
- Whole-file comments on every artifact type
- Element and text comments on rendered HTML, including existing artifacts
- Threaded replies, edit/delete, collapse, resolve/reopen, and resolved history
- Optional LLM-backed upload intake with bounded, observable failure behavior
- S3 and S3-compatible storage, including MinIO
- MCP at `/mcp`, OpenAPI at `/openapi.json`, and agent guidance at `/llms.txt`

## Identity and access

My Uploads lists every artifact recorded for your email, no matter which client
uploaded it (browser, CLI, API, or MCP), merged with uploads from this browser's
`trove_id` cookie. Each upload is also written to an owner manifest at
`_owners/<sha256 of lowercased email>.json`. Under `auth.mode: enforce` only a
verified email (identity-proxy JWT or personal access token) selects that list;
an asserted email is ignored there. Under `off` and `shadow` the resolved email
is used, so anyone who enters an address can see that address's upload list.
Recently Viewed stays scoped to the browser's `trove_id` cookie. It includes your
own files and sites, ordered by last view; background assets and raw downloads do
not create visits. Rows show uploader attribution when available, or "unknown"
for older artifacts without it. Activity writes use bounded conditional S3
updates; loading failures are shown as errors rather than an empty history.

Artifacts uploaded before owner manifests existed are added by a one-time
backfill. It defaults to a dry run that prints counts per owner hash (never
emails); `-apply` writes, and re-runs are idempotent:

```bash
go run ./cmd/backfill-owners --bucket <bucket>          # dry run
go run ./cmd/backfill-owners --bucket <bucket> -apply   # write
```

Trove's built-in identity is intentionally **attribution, not authentication**.
The browser asks for an email once, stores it locally, and sends
`X-Trove-User-Email`. API and agent clients must send the same header on every
request. It is required for `POST`, `PUT`, `PATCH`, and `DELETE`.

The server validates the address format but does not verify ownership. Put
Trove behind your own authentication and authorization layer when access
control matters. Verified identity sources (identity-proxy JWTs and personal
access tokens) are configured under `auth`; see
[`docs/authentication.md`](docs/authentication.md). With `auth.tokens.enabled`,
signed-in users create personal access tokens on My Trove and send them as
`Authorization: Bearer trv_...`.

With `auth.service_accounts.enabled`, a signed-in person can create a named
service account for a job or a team, add other managers, and mint API keys that
act as the account (`<name>@service-accounts.invalid` by default). Its uploads
are owned by the account. Keys use the same `Bearer trv_...` header and can't
manage accounts or keys. Accounts need `auth.tokens`, `cloudflare_access` and
`shadow` or `enforce` mode. Manage them from the **Service accounts** section
of My Trove (`/mine`) or the API under `/api/service-accounts`. See
[`docs/service-accounts.md`](docs/service-accounts.md).

```bash
export TROVE_BASE_URL=http://localhost:8080
export TROVE_USER_EMAIL=you@example.com

curl -X POST "$TROVE_BASE_URL/upload" \
  -H "X-Trove-User-Email: $TROVE_USER_EMAIL" \
  -F file=@report.html \
  -F slug=my-report
```

## Comments

Every viewer has a Comments mode. Opening the drawer resizes the artifact
instead of covering it. Users can comment on the whole file, select a rendered
element, or highlight text. Threads support replies, editing, deletion,
collapse, resolution, reopening, and resolved-history filtering.

No special markup is required. For durable anchors across regenerated HTML,
add unique, stable component identifiers:

```html
<section
  data-trove-id="revenue-chart"
  data-trove-label="Quarterly revenue chart">
  ...
</section>
```

Use `data-trove-comment-ignore` for transient controls that should not be
selectable. See [`docs/llms.txt`](docs/llms.txt) for the complete authoring and
comments API contract.

## Configuration

Resolution order, from lowest to highest precedence:

1. Built-in defaults
2. `trove-$ENVIRONMENT.yaml`, when present
3. `trove.yaml`, as the fallback file
4. The explicit file named by `TROVE_CONFIG`
5. Inline YAML in `TROVE_CONFIG_YAML`
6. `TROVE_PORT` and `TROVE_BASE_URL`

Unknown YAML fields and invalid URLs fail startup instead of silently falling
back.

```yaml
port: "8080"
base_url: "https://trove.example.com"

store:
  type: s3
  s3:
    bucket: "trove-uploads"
    endpoint: "" # empty for AWS S3
    region: "us-west-2"

uploads:
  max_bytes: 209715200
  max_site_files: 2000
  max_site_bytes: 209715200
  max_site_file_bytes: 104857600

# Optional: publish selected slugs through another route.
share_url_rules:
  - slug_prefix: "partner-"
    base_url: "https://proxy.example.com"
    path_prefix: "/shared/trove"

content_review:
  contact_name: "the security team"
  contact_email: "security@example.com"

# Optional: verified identity. Defaults keep asserted-email attribution.
# See docs/authentication.md before enabling shadow or enforce.
auth:
  mode: "off" # off | shadow | enforce
  enforce_on: "writes" # writes ("all" not supported yet)
  cloudflare_access:
    team_domain: "" # e.g. example.cloudflareaccess.com
    audience: "" # Access application AUD tag
  tokens:
    enabled: false # personal access tokens; needs shadow/enforce + cloudflare_access
  service_accounts:
    enabled: false # named accounts with manager-minted keys; needs tokens (docs/service-accounts.md)
    domain: "service-accounts.invalid" # reserved email domain accounts act under

# Optional: Slack app (comment DMs, link previews). See docs/slack.md.
# Tokens come only from SLACK_BOT_TOKEN and SLACK_APP_TOKEN.
slack:
  enabled: false
  notifications: true
  unfurls: true

# Optional: latest releases of upload clients that send X-Trove-Client
# (name/version). Older clients get an update hint in the upload response.
clients:
  latest:
    trove-skill:
      version: "1.3.0"
      update: "Update the trove plugin."

intake:
  enabled: false
  provider: "anthropic"
  model: "claude-sonnet-4-6"
  fail_mode: "closed"
  max_check_bytes: 204800
  timeout_ms: 15000
  concurrency: 8
```

Every file in a ZIP site is inspected before anything is stored, up to
`concurrency` files at a time. Raise it for large sites if your Anthropic rate
limits allow; keep it low enough that one upload can't exhaust them.

Files the inspector allows are remembered by a hash of their name, type and
content together with the model and guidance, so re-uploading a file or site
only inspects what changed. Changing the model or guidance re-inspects
everything; blocked files are never cached.

When Anthropic intake is enabled, provide `ANTHROPIC_API_KEY` through your
secret manager. Guidance can come from `prompt_inline`, `prompt_path`, or the
S3 `prompt_source_bucket` and `prompt_source_key` fields. Do not commit secrets
or private review guidance.

For orchestrators that cannot mount files, pass the deployment YAML through
`TROVE_CONFIG_YAML`.

## Self-hosting

### Build your deployment image

OpenTrove publishes source releases, not hosted container images. Forkers and
operators build with this repository's Dockerfile and publish to their own
registry. Pin a source release/commit, build once, and promote the tested image
by immutable digest between environments.

```bash
docker build -t your-registry/trove:your-release .
```

To incorporate local authoring guidance at build time, put the file inside the
build context and outside paths excluded by `.dockerignore`:

```bash
docker build --build-arg LLMS_TXT_APPEND=custom/llms.txt \
  -t your-registry/trove:your-release .
```

The build embeds the complete default guide + two newline characters + the exact
appendix. To deliberately replace the entire guide instead, use
`LLMS_TXT_OVERRIDE=custom/llms.txt`. The modes are mutually exclusive. Without
either argument, the default guide is unchanged. Paths are build-context files,
not URLs. Missing files, blank/non-UTF-8 text, and customization over 65,536 bytes
fail the build. Keep custom files non-secret: the guide is served to readers and
included in the image. Editing the source file requires a rebuild and deploy,
not infrastructure configuration changes.

Do not also configure runtime `llms_txt_append` when the appendix is already
baked in, or it will be appended twice. Runtime override remains an explicit
replacement of the entire built guide. Configuration and secrets should still
be supplied at deployment, not copied into the build context.

For a local binary without Docker:

```bash
go build -o trove ./cmd/server
```

## API and MCP

```bash
# Upload a multi-page website
zip -r site.zip my-site/
curl -X POST "$TROVE_BASE_URL/upload" \
  -H "X-Trove-User-Email: $TROVE_USER_EMAIL" \
  -F file=@site.zip \
  -F slug=my-site

# View or download
open "$TROVE_BASE_URL/my-site"
curl "$TROVE_BASE_URL/my-report/raw" \
  -H "X-Trove-User-Email: $TROVE_USER_EMAIL"
```

The MCP endpoint uses Streamable HTTP at `/mcp`. A test client is included:

```bash
go run ./cmd/mcp-client -url "$TROVE_BASE_URL" -email "$TROVE_USER_EMAIL" tools
go run ./cmd/mcp-client -url "$TROVE_BASE_URL" -email "$TROVE_USER_EMAIL" run
```

Discovery surfaces:

- `GET /llms.txt`
- `GET /.well-known/agent.json`
- `GET /openapi.json`
- `GET /swagger/`

## Agent plugin

`plugins/trove` teaches coding agents to use a Trove server: find it, read its
`/llms.txt`, upload, share the link, update safely, and work with comments. It
is one [Agent Skill](https://agentskills.io) packaged as an
[Agent Plugin](https://agent-plugins.org). Point it at your server with
`TROVE_BASE_URL` (optional: `TROVE_USER_EMAIL`, `TROVE_TOKEN`), or give the
agent a Trove link.

- Claude Code: `/plugin marketplace add gametimesf/open-trove`, then
  `/plugin install trove@open-trove`
- Codex: `codex plugin marketplace add gametimesf/open-trove`, then install
  Trove from the plugin browser
- OpenCode and other Agent Skills clients: copy
  `plugins/trove/skills/trove/` into `~/.agents/skills/`

## Storage compatibility

Trove keeps the established S3 object layout:

- single-file artifacts at `<slug>`
- site manifests at `_sites/<slug>.json`
- site files at `<slug>/<path>`
- browser activity at `_users/<id>.json`
- per-owner upload lists at `_owners/<hash>.json`
- comments at `_comments/<slug>/<id>.json`
- allowed intake verdicts at `_intake/<hash>` (empty markers)

Upgrading from an existing Trove deployment does not require a data migration.

## Security model

Uploaded HTML is active, user-controlled content. The current same-origin
viewer enables scripts and same-origin access so element/text comments work.
This is appropriate for trusted-user deployments behind an access-control
boundary; it is **not** a safe anonymous Internet upload service.

Read [`SECURITY.md`](SECURITY.md) before exposing a deployment. At minimum,
require authentication in front of Trove, restrict writers, use a dedicated
origin, and set conservative upload limits.

## Development

```bash
make test
make lint
make integration-test
make test-all
```

See [`CONTRIBUTING.md`](CONTRIBUTING.md) and
[`ARCHITECTURE.md`](ARCHITECTURE.md).

## License

[MIT](LICENSE)

## Deployment-owned agent documentation

By default, `/llms.txt` serves the full agent/API guide embedded in the release.
To **extend that guide without copying or losing it**, set `llms_txt_append`:

```yaml
llms_txt_append: |
  ## Team authoring guidelines
  Use our document design conventions and include editable diagram source.
```

The response is the embedded guide, two newline characters, then the configured
appendix. Both input documents are preserved byte-for-byte. The default guide
therefore follows the installed release automatically, and clients get the full
API instructions and local guidance in one request. No template evaluation,
remote document store, runtime fetch, or copied upstream reference is involved.

For deployments that intentionally replace the entire guide, the existing
`llms_txt_override` field still serves its content verbatim. The two modes are
mutually exclusive: configuring both fails startup instead of silently dropping
content. When switching modes across configuration layers, explicitly set the
old field to null. Omitted/null fields select the unchanged embedded default.

Both fields accept non-blank UTF-8 text up to 65,536 bytes (the append limit applies
to the appendix, not the embedded guide). Invalid configuration fails startup.
GET/HEAD, `text/plain`, content lengths, and range requests apply to the selected
whole document. Content is captured once at startup; changes require redeployment.
For configured content, logs report source, response byte count and SHA-256,
never the document body.

For repo-local authoring guidance, prefer the Dockerfile's build-time arguments
above. Runtime customization remains supported for deployments that explicitly
choose to manage the guide as configuration. Remove runtime append/override
settings when migrating that content into the build; otherwise they still apply
to the built guide. No remote document store or runtime fetch is involved.
