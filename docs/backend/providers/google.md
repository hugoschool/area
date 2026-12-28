# Google provider

Google is an OAuth 2.0 provider used for external login, account linking and
the Google Calendar workflow reaction. For the shared provider platform, see
[providers/README.md](./README.md). For workflow engine semantics, see
[workflows/README.md](../workflows/README.md).

## Configuration

```sh
OAUTH_GOOGLE_CLIENT_ID=""
OAUTH_GOOGLE_CLIENT_SECRET=""
# Optional: OpenID Connect userinfo base URL (for tests or a local server)
GOOGLE_API_BASE_URL="https://openidconnect.googleapis.com"
```

Register these callback URLs in the Google OAuth application:

```text
<PUBLIC_BASE_URL>/auth/providers/google/callback   # external login
<PUBLIC_BASE_URL>/providers/google/callback        # account linking
```

The provider requests the `openid`, `email` and
`https://www.googleapis.com/auth/calendar.events` scopes. Login and linking add
`access_type=offline` and `prompt=consent` authorization parameters so Google
returns a refresh token; this lets a newly auto-linked account obtain usable
tokens.

External login uses Google's OpenID Connect userinfo endpoint (`sub`). See
[auth.md](../auth.md) for the generic external-login flow.

## Identity fetcher

`GoogleFetcher` in `backend/oauth/google.go` calls `GET /v1/userinfo` against
`GOOGLE_API_BASE_URL` (default `https://openidconnect.googleapis.com`) with a
10-second timeout and a 1 MiB response limit. The profile requires a non-empty
`sub` and maps `name` and `email` to `oauth.Profile`.

## Workflow capabilities

| Kind | Name | Publishes |
| --- | --- | --- |
| reaction | `create_event` | `event_id`, `html_link`, `start`, `end` |

`create_event` requires a linked Google account (`RequiresAccount: true`). It
creates an event in the linked account's primary Google Calendar using these
parameters:

- `summary` (title, required);
- `description` (optional);
- `start` (RFC 3339 timestamp, required);
- `duration_minutes` (number, default 60).

The access token is resolved server-side from the user's linked account. Google
does not register an `AccountTokenRefresher`, so an expired stored access token
is rejected by the engine before the reaction runs; the user must relink or
sign in again to refresh it. Tokens are never written to run payloads, step
outputs or errors.
