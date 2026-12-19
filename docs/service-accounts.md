# Service accounts

Status: proposed. Builds on [authentication.md](authentication.md) (personal
access tokens) and is meant to sit alongside the per-artifact sharing proposal.

## Problem

Personal access tokens cover one person's laptop CLI or MCP client. They don't
cover the other ways people publish to Trove:

- A CI job, scheduled report or agent pipeline that publishes on its own. Today
  it either borrows someone's personal token, which stops working when that
  person leaves or the token expires, or sends an asserted email.
- A team that publishes together, such as a status page several people refresh.
  Every upload is attributed to whoever ran it last, and nobody but that person
  can see, rotate or revoke the credential.

We want someone on My Trove to click **Add service account**, get an API key,
and hand it to the job. The account's uploads are attributed to the account, and
everyone who manages it can see them and rotate its keys.

## Goals

- A **service account** is a named, non-human principal that uploads, comments
  and overwrites like a person.
- Any verified person can create one and becomes its first **manager**. Managers
  can add other managers, so one account can be shared by a team.
- Managers mint and revoke the account's API keys. A key acts only as the
  account.
- My Trove shows each account you manage, its keys and its uploads.
- Every key records who minted it, and every management action is logged.

## Non-goals

- Keys that act as another person. Minting a credential that writes as someone
  else is impersonation, and there's no consent step that would make it safe.
  "Let someone else use this" is covered by adding them as a manager.
- Group-owned accounts (an Okta group as manager). The model leaves room for it;
  see [Later](#later).
- Scoped keys (read-only, one artifact). Every key acts with the account's full
  rights, as personal tokens do today.

## Who a key can act as

| Key | Acts as | Minted by | Managed by |
|---|---|---|---|
| Personal access token (exists) | The person who minted it | That person | That person |
| Service account key (new) | The service account | Any manager | Any manager |

So the four cases people ask for map like this:

- **My own key:** a personal access token, unchanged.
- **A key for another person:** they mint their own personal token. If the job
  should outlive one person, make a service account and add them as a manager.
- **A shared account:** a service account with several managers.
- **A real service account:** a service account, typically with the owning
  team's leads as managers.

## Model

### Identity

A service account has a `name` (lowercase letters, digits and hyphens, 3 to 40
characters, unique per deployment) and acts as the email-shaped address
`<name>@<domain>`. The domain comes from configuration and defaults to
`service-accounts.invalid`:

- Trove keys ownership, attribution, history and comments by email today, so an
  address-shaped identity works everywhere without a second identifier type.
- `.invalid` is reserved (RFC 2606), so the address can never belong to a real
  person or receive mail. Notifiers skip it rather than try to look it up.
- Asserted emails in the service-account domain are ignored, as if no email was
  sent. An account's identity comes only from its keys, so in `shadow` and
  `enforce` nobody can claim to be an account by sending a header. (In `off`,
  where any asserted email is accepted, accounts aren't available at all; see
  [Gate](#gate).)

`auth.Principal` gains `Kind` (`user` or `service_account`) so logs and later
authorization can tell them apart. Existing call sites keep using
`Principal.Email`.

### Account record

```json
{
  "name": "ci-reports",
  "email": "ci-reports@service-accounts.invalid",
  "description": "Nightly data-quality reports from the dq-pipeline repo",
  "created_by": "ana@example.com",
  "created_at": "2026-12-15T18:00:00Z",
  "managers": [
    {"email": "ana@example.com", "added_by": "ana@example.com", "added_at": "2026-12-15T18:00:00Z"},
    {"email": "ben@example.com", "added_by": "ana@example.com", "added_at": "2026-12-15T18:05:00Z"}
  ]
}
```

- An account always has at least one manager. Removing the last one is refused;
  delete the account instead.
- Managers are people, never other service accounts.
- Adding a manager gives that person the ability to act as the account. It's
  recorded with who added them, logged, and shown on the account.
- Deleting an account keeps its record as a tombstone (`deleted_at`,
  `deleted_by`), so the name can never be created again. Uploads, the owner
  index and ownership are keyed by the address, and a reused name would inherit
  them.

### Keys

Service account keys reuse the personal token machinery, so verification,
expiry, last-used tracking, the `trv_` prefix and secret scanning all stay the
same:

- The token record's `owner_email` is the address the key acts as: the person
  for a personal token, the account for an account key. Existing records keep
  working unchanged.
- New field `created_by`: the verified person who minted it. Personal tokens
  set it to themselves; older records without it are personal tokens.
- Any manager can list and revoke every key on the account, including keys
  another manager minted.
- Removing a manager doesn't take their access away by itself: they may have
  copied any key they saw. Keys stay in place, because the jobs using them still
  belong to the account, and the account page then asks the remaining managers
  to rotate them, showing who minted each key.
- Verifying an account key also reads the account record and rejects the key if
  the account is missing or deleted. Delete writes the tombstone first, then
  revokes the keys, and minting refuses a deleted account. A key minted while
  delete is running is therefore dead on arrival, and because names are never
  reused, no old key can come back to life.

### Authority

All management requires a verified identity-proxy session, the same rule as
personal tokens today (`canManage` in `auth/tokens.go`). An account key can
upload and comment as the account, but it can't create accounts, change
managers, or mint and revoke keys. A leaked key therefore can't make itself
harder to remove.

| Action | Who |
|---|---|
| Create an account | Any verified person |
| View an account, its managers and keys | Its managers |
| Edit description, add or remove managers, mint or revoke keys | Its managers |
| Delete an account | Its managers |

Non-managers get 404 for an account, so names aren't disclosed beyond the
creation conflict.

### Uploads and My Trove

A valid Trove key decides who the request is, for account keys and personal
keys alike. Any asserted email (`X-Trove-User-Email` or the cookie) sent
alongside it is ignored, so a job that also sends a person's email still
uploads as the account.

Uploads with an account key are owned by the account's address. They land in
the account's owner list (`_owners/<hash>.json`, from the My Trove owner index),
so My Trove can show, for each account the viewer manages, that account's
uploads next to the viewer's own.

Overwrite rules are whatever Trove applies to everyone else. The sharing
proposal makes owner-only actions (visibility, delete) check the owner; when it
lands, the managers of an account that owns an artifact count as its owner.

## Gate

Service accounts need verified identity to be meaningful, so they're available
only when all of these hold. Startup fails if `service_accounts.enabled` is set
without them:

- `auth.tokens.enabled: true`
- an identity proxy configured (`auth.cloudflare_access`), so managers can sign
  in
- `auth.mode` is `shadow` or `enforce`

```yaml
auth:
  mode: shadow
  cloudflare_access: { team_domain: "...", audience: "..." }
  tokens:
    enabled: true
  service_accounts:
    enabled: true
    domain: "service-accounts.invalid" # default
```

With the gate off, the routes aren't registered and My Trove hides the section.

## Storage

- `_service_accounts/<name>.json`: the account record. Created with
  `If-None-Match: *` so two people can't take the same name, and updated with
  `If-Match` and bounded retry, like the activity manifests.
- `_sa_managers/<sha256(email)>/<name>`: empty markers so My Trove lists the
  accounts a person manages without scanning every record (the same pattern as
  `_token_owners/`). The record is the source of truth; a stale marker is
  ignored when the record doesn't list the person.
- Keys stay under `_tokens/` and `_token_owners/<sha256(account email)>/`.

Every key is server-written and unreachable through artifact routes, like the
other `_` prefixes.

## API

Registered only when the gate is on, and excluded from MCP tools, like
`/api/tokens`. Minting credentials through an agent's tool call would put the
plaintext in a transcript.

| Route | Purpose |
|---|---|
| `POST /api/service-accounts` | Create `{name, description}`. 201, or 409 if the name is taken or belonged to a deleted account. |
| `GET /api/service-accounts` | Accounts the caller manages. |
| `GET /api/service-accounts/:name` | Record, managers and keys (no plaintext). |
| `PATCH /api/service-accounts/:name` | Edit description. |
| `DELETE /api/service-accounts/:name` | Tombstone the record, revoke all keys, then remove the manager markers. |
| `POST /api/service-accounts/:name/managers` | Add `{email}`. |
| `DELETE /api/service-accounts/:name/managers/:email` | Remove; 409 for the last manager. |
| `POST /api/service-accounts/:name/tokens` | Mint `{name, expires_in_days}`; returns the plaintext once. |
| `DELETE /api/service-accounts/:name/tokens/:id` | Revoke. |

Errors follow the existing JSON style: 403 without a verified sign-in, 404 for
non-managers and unknown accounts, 400 for invalid input, 409 for conflicts.

## Browser

My Trove gains a **Service accounts** section next to **API tokens**:

- **Add service account:** name and description. The new account opens with a
  **Create key** form (name and expiry, default 90 days) that shows the key once
  with a copy button.
- Each account shows its address, managers (add and remove), keys with who
  minted them and when they were last used (revoke), and its recent uploads.

## Observability

One line per action, with no key material:

```
INFO  service account created name=ci-reports created_by="ana@example.com"
INFO  service account manager added name=ci-reports manager="ben@example.com" added_by="ana@example.com"
INFO  token created user_email="ci-reports@service-accounts.invalid" kind=service_account created_by="ben@example.com" token_id=3f9a1c...
```

The `request identity` line gains `principal_kind`, so service-account traffic
is easy to separate from people in shadow-mode review.

## Testing

- `auth`: account service table tests over manager and non-manager, last
  manager, key minting from a proxy session versus a token, revoked and expired
  account keys, keys on a deleted account (including one minted mid-delete), a
  key plus an asserted email resolving to the key's owner, and asserted emails
  in the reserved domain.
- Storage: create conflict, re-create of a tombstoned name refused, conditional
  update retry, marker cleanup on delete, fake parity.
- Handlers: the gate (routes absent when off), 404 for non-managers, the full
  create, mint, upload-as-account, appears in My Trove, revoke flow, and MCP
  exclusion.

## Rollout

Each step is its own PR and is inert until an operator enables the gate.

1. `auth.ServiceAccountService`, token `created_by`, `Principal.Kind`, reserved
   domain handling, storage, API and config gate.
2. My Trove UI, README and `llms.txt` guidance for agents using an account key.

Gametime enables it on staging after `shadow` is live there.

## Later

- **Group managers.** Let an Okta group manage an account once `Principal`
  carries groups. Token callers still have no groups claim, the same open
  question as in authentication.md.
- **Scoped keys.** Read-only keys, or keys limited to slugs with a prefix, if
  jobs need less than full rights.
- **Expiry reminders.** DM managers before an account key expires, through the
  existing notifier.
- **Owner-only overwrite.** Today anyone can overwrite any artifact. Service
  accounts make long-lived automated writers more common, which raises the
  value of limiting overwrites to the owner and members, as the sharing
  proposal does for restricted artifacts.

## Alternatives considered

- **Admins mint keys that act as any person.** Covers "a key for someone else",
  but it's impersonation without consent and would put every account a single
  admin action away from being spoofed.
- **A separate identifier type instead of an address.** Cleaner in principle,
  but every owner, attribution, history and notification path keys by email
  today, so it would be a much larger change for no difference users can see.
- **Shared personal tokens.** What people do today. Attribution points at one
  person, nobody else can rotate it, and it breaks when that person leaves.
