# Google provider

Google is an OAuth 2.0 provider used for external login, account linking,
Gmail workflow triggers and reactions, and Google Calendar workflow triggers
and reactions. For the shared provider platform, see
[providers/README.md](./README.md). For workflow engine semantics, see
[workflows/README.md](../workflows/README.md).

## Configuration

```sh
OAUTH_GOOGLE_CLIENT_ID=""
OAUTH_GOOGLE_CLIENT_SECRET=""
# Optional overrides for tests or local servers:
GOOGLE_API_BASE_URL="https://openidconnect.googleapis.com"
GOOGLE_GMAIL_API_BASE_URL="https://gmail.googleapis.com/gmail/v1"
GOOGLE_CALENDAR_API_BASE_URL="https://www.googleapis.com/calendar/v3"
GOOGLE_POLL_INTERVAL="60s"
```

`GOOGLE_POLL_INTERVAL` controls how often the leader-elected Google event
source polls linked accounts. Values are clamped to 10 seconds through
15 minutes; the default is 60 seconds.

Register these callback URLs in the Google OAuth application:

```text
<PUBLIC_BASE_URL>/auth/providers/google/callback   # external login
<PUBLIC_BASE_URL>/providers/google/callback        # account linking
```

### Enable Google Cloud APIs

In the [Google Cloud Console](https://console.cloud.google.com/), select the
project that owns the OAuth client, open **APIs & Services > Library**, and
enable these APIs:

- **Gmail API** (`gmail.googleapis.com`) for `email_received` polling and the
  `send_email` reaction;
- **Google Calendar API** (`www.googleapis.com/calendar/v3`) for
  `event_created` polling and the `create_event` reaction.

The provider requests these OAuth scopes:

- `openid` and `email` for login identity;
- `https://www.googleapis.com/auth/calendar.events`;
- `https://www.googleapis.com/auth/gmail.readonly`;
- `https://www.googleapis.com/auth/gmail.send`.

Login and linking add `access_type=offline` and `prompt=consent` so Google
returns a refresh token. Accounts linked before the Gmail scopes were added
must be unlinked and linked again; Google rejects calls with the old token until
the user grants the new scopes. Relinking also repairs a missing or revoked
refresh token. Gmail scopes are restricted scopes: publishing an app outside
testing requires Google OAuth verification.

External login uses Google's OpenID Connect userinfo endpoint (`sub`). See
[auth.md](../auth.md) for the generic external-login flow.

## Identity fetcher

`GoogleFetcher` in `backend/oauth/google.go` calls `GET /v1/userinfo` against
`GOOGLE_API_BASE_URL` (default `https://openidconnect.googleapis.com`) with a
10-second timeout and a 1 MiB response limit. The profile requires a non-empty
`sub` and maps `name` and `email` to `oauth.Profile`.

## Workflow capabilities

Google capabilities require a linked Google account (`RequiresAccount: true`)
and a configured `google` provider.

| Kind | Name | Publishes |
| --- | --- | --- |
| action | `email_received` | `message_id`, `thread_id`, `from`, `to`, `cc`, `subject`, `snippet`, `body`, `timestamp`, `labels`, `message` |
| action | `event_created` | `event_id`, `summary`, `description`, `start`, `end`, `html_link`, `organizer`, `attendees`, `status`, `created`, `event` |
| reaction | `send_email` | `message_id`, `thread_id`, `label_ids` |
| reaction | `create_event` | `event_id`, `html_link`, `start`, `end` |

### Actions and polling

Google actions use the provider event outbox. Events are addressed to the
workflow owner and never offered to another user's workflows. The single
leader-elected Google source polls only accounts that belong to enabled
workflows using the relevant action.

- `email_received` polls Gmail history for messages added to `INBOX`. The first
  poll records the current history ID as a silent baseline, so existing mail
  is not replayed. Messages sent by the linked account and drafts are ignored.
  Optional `from` and `subject` parameters are case-insensitive substring
  filters.
- `event_created` performs an initial silent sync of the primary calendar using
  Google's incremental sync token, then emits newly created events. Updates,
  cancellations and deletions are ignored. All-day and timed events preserve
  their date or RFC 3339 date-time values.
- Publish payloads include normalized top-level fields and a nested `message`
  or `event` object. Text email bodies are extracted from `text/plain`, with
  an HTML-to-text fallback, and capped at 256 KiB.
- Delivery is poll-based: an event is observed on the next poll after it
  occurs. The initial baseline and a reset after an expired Gmail history ID or
  invalidated Calendar sync token do not replay older events.
- Temporary Google errors (`429`, transient `5xx` and rate-limit reasons) apply
  per-account exponential backoff up to 30 minutes and respect `Retry-After`.
  Authentication failures refresh the token once. Missing scopes or revoked
  refresh tokens pause that resource for 24 hours with a relink message.
- Disabled users and a disabled `google` service are excluded from polling.
  Cursors are removed when no enabled workflow subscribes to the resource, so
  a later enable starts a fresh silent baseline instead of replaying backlog.
- Polling and reactions verify that the targeted OAuth account still exists;
  unlinking the account removes its pending outbox events and polling cursor.
- Events are deduplicated with `google:gmail:<account>:<message_id>` and
  `google:calendar:<account>:<event_id>:<created>` event keys.

### Reactions

- `send_email` requires `to`, `subject` and `body`. `to` is a comma-separated
  list of valid email addresses. The message is plain-text UTF-8, sent as the
  linked Gmail account. CR/LF in headers is rejected, and the sender address
  cannot be overridden. Attachments, Cc/Bcc and threaded replies are not
  supported.
- `create_event` requires `summary` and an RFC 3339 `start`; `description` is
  optional and `duration_minutes` defaults to 60. It creates the event in the
  linked account's primary calendar.

### Tokens and access control

The engine resolves the linked account server-side and passes credentials to
reaction handlers. Expired access tokens are refreshed through the provider
OAuth configuration and stored refresh token, serialized per account with a
PostgreSQL advisory lock so reactions and polling cannot race or overwrite a
newer token. Refreshed tokens are persisted with a detached bounded context.
Tokens are never written to run payloads, step outputs, polling cursors, logs
or errors.

## Limitations

- Only the primary Google Calendar and Gmail inbox are supported.
- Email triggers cover new inbox messages only; labels, threads and outgoing
  mail are not triggers.
- Event triggers do not fire for updates, cancellations or reminders.
- Google push notifications (Pub/Sub and Calendar watch channels) are not used.
- Polling latency and Google API quotas depend on the configured interval and
  number of active accounts.
