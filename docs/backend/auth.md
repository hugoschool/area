# Authentication

AREA supports local username/password authentication and external identity
providers. External login is intentionally separate from provider account
linking:

- **Authentication (OIDC / OAuth login)** answers *who the user is*. The
  backend creates or resolves a local user and returns the application JWT.
- **Provider authorisation (OAuth 2.0 linking)** answers *what AREA may do on
  the user's behalf*. Access and refresh tokens are stored in `oauth_accounts`
  and used by workflows.

A successful external login through a workflow OAuth 2.0 provider (GitHub,
Google, Discord, or a future OAuth 2.0 provider registered with a fetcher) also
creates or refreshes the matching workflow connection in `oauth_accounts` in
the same database transaction, so a new account created through GitHub, Google
or Discord starts with that provider linked and stores the exchanged delegated
token. Existing
connections and tokens are preserved; a later login that returns no refresh
token does not overwrite the stored refresh token. Google login requests
offline access with a consent prompt so a newly auto-linked account receives a
usable refresh token. Generic OIDC login is identity-only: its tokens are
validated and discarded, and it never creates or updates an `oauth_accounts`
row. No token is ever returned by the API.

## Supported providers

External login works with the built-in OAuth 2.0 providers that have a profile
fetcher (GitHub, Google and Discord) and with one generic OpenID Connect
provider.

### GitHub, Google and Discord

The existing provider settings are reused:

```sh
OAUTH_GITHUB_CLIENT_ID=""
OAUTH_GITHUB_CLIENT_SECRET=""
OAUTH_GOOGLE_CLIENT_ID=""
OAUTH_GOOGLE_CLIENT_SECRET=""
OAUTH_DISCORD_CLIENT_ID=""
OAUTH_DISCORD_CLIENT_SECRET=""
DISCORD_BOT_TOKEN=""
```

Register the login callback URL in each provider's developer console:

```
<PUBLIC_BASE_URL>/auth/providers/github/callback
<PUBLIC_BASE_URL>/auth/providers/google/callback
<PUBLIC_BASE_URL>/auth/providers/discord/callback
```

Provider account linking (separate from login) uses
`<PUBLIC_BASE_URL>/providers/discord/callback` for Discord; register both
callback URLs in the Discord Developer Portal.

GitHub does not implement OIDC; its OAuth 2.0 user API (`GET /user`) is used to
establish the GitHub identity (numeric user id). Google uses its OpenID Connect
userinfo endpoint (`sub`). Discord uses `GET /users/@me` on
`DISCORD_API_BASE_URL` (default `https://discord.com/api/v10`) and requires a
snowflake string `id` and a `username`. Discord external login requests the
`identify`, `email` and `guilds` scopes. It does **not** request the `bot` scope
and does not install the bot; logging in with Discord alone does not invite the
bot to any server. To give AREA Discord workflow capabilities, the user must
either link Discord through the Profile page (`POST /providers/discord/link`),
whose combined link + bot prompt requests `bot` with `permissions=68672` (View
Channel, Send Messages, Add Reactions and Read Message History), or use the
standalone **Add bot to server** action (`POST /providers/discord/install`,
available for already-linked and signed-in users) with `scope=bot` and the same
permissions. `DISCORD_BOT_TOKEN` is still required for Discord workflow events
and actions, and the privileged Message Content intent must be enabled in the
Discord Developer Portal. Optional `DISCORD_API_BASE_URL` and
`DISCORD_GATEWAY_URL` overrides are available for tests or self-hosted proxies.

### Generic OpenID Connect

Set the issuer, client credentials and optionally the display settings:

```sh
OIDC_ISSUER_URL="https://id.example.com"
OIDC_CLIENT_ID=""
OIDC_CLIENT_SECRET=""
# Optional:
OIDC_PROVIDER_ID="oidc"
OIDC_DISPLAY_NAME="OpenID Connect"
OIDC_SCOPES="openid profile email"
```

Discovery is loaded lazily from
`<OIDC_ISSUER_URL>/.well-known/openid-configuration`. The discovered issuer must
match `OIDC_ISSUER_URL`; authorization, token and JWKS endpoints must be absolute
HTTP(S) URLs. ID tokens are verified against the JWKS (signature, issuer,
audience, expiry and nonce) and the userinfo `sub`, when available, must match
the ID token subject. The external login callback is
`<PUBLIC_BASE_URL>/auth/providers/<OIDC_PROVIDER_ID>/callback`. Provider
account linking keeps its separate `/providers/:provider/callback` route (for
Discord, register both `/providers/discord/callback` and
`/auth/providers/discord/callback`).

`OIDC_PROVIDER_ID` is optional and defaults to `oidc`. It must be 1-64
lower-case ASCII letters, digits or hyphens, start and end with a letter or
digit, and must not equal a built-in or registered provider ID (`discord`,
`github`, `google`, `rss`, `timer`, `webhook`, or any ID present in the provider
registry). An invalid or reserved ID refuses the OIDC provider instead of
silently shadowing a registered provider or colliding with state-cookie routes.

## HTTP API

| Route                                          | Auth         | Purpose                                               |
| ---------------------------------------------- | ------------ | ----------------------------------------------------- |
| `GET /auth/providers`                          | none         | List configured login providers                       |
| `GET /auth/providers/:provider/login`          | none         | Start login and redirect to the provider              |
| `POST /auth/providers/:provider/login`         | none         | Return `{ "url": ... }` and set the state cookie       |
| `POST /auth/providers/:provider/link`          | bearer       | Link an external identity to the current local user   |
| `GET /auth/providers/:provider/callback`       | state cookie | Complete the external login callback                  |
| `POST /auth/exchange`                          | none         | Exchange a one-time login code for `{ "token": ... }` |
| `POST /providers/:provider/link`               | bearer       | Start workflow provider account linking (Discord adds bot install prompt) |
| `POST /providers/:provider/install`            | bearer       | Return standalone bot installation URL for installable providers |
| `DELETE /users/me/providers/:provider`         | bearer       | Unlink the workflow provider connection (not login)   |

Login/registration starts with the Authorization Code flow (PKCE S256 where the
provider supports it). State, nonce and PKCE verifier are stored in an
HMAC-signed HttpOnly cookie scoped to the callback path, valid for 10 minutes.
The callback stores a random single-use code (only its SHA-256 hash is kept in
`login_codes`, valid for one minute) and redirects to
`<FRONTEND_URL>/auth/callback?code=...`. The frontend exchanges that code at
`POST /auth/exchange` and receives the application JWT. A code can be consumed
only once, including across replicas.

Errors are JSON and use `400` for invalid state/code, `403` for disabled
accounts or providers on external link flows, `409` for identity link
conflicts, `502` for provider failures and `503` when a provider is not
configured. Tokens and codes are never logged.

## Identity resolution and linking

External identities are stored in `user_identities` and keyed by
`(issuer, subject)`, with a unique `(user_id, provider)` constraint so a local
user has at most one identity per provider. For generic OIDC the issuer is the
configured issuer URL; for built-in GitHub, Google and Discord the issuer is
the provider ID (`github`, `google`, `discord`). Changing `OIDC_ISSUER_URL`
therefore creates a distinct identity key and cannot map the new issuer's
subject onto a user linked under the old issuer. Existing identities never
have their issuer rewritten.

The first successful login creates a local user automatically. Usernames are
derived from the provider profile and made unique on collision; generated
accounts have no usable password hash, so they can only sign in through their
identity provider. For workflow OAuth 2.0 providers the same transaction creates
or updates the `oauth_accounts` row for the provider, storing delegated tokens
when a token was returned and preserving existing links/tokens (including the
refresh token when the provider omits it). Generic OIDC login and identity
linking only write `user_identities` and never create an `oauth_accounts` row.

Users who linked a GitHub, Google or Discord account to a local user before
login identities existed (an `oauth_accounts` row without a matching
`user_identities` row) are still supported: their next external login adopts
the matching provider identity for that same local user in the same transaction.

An existing local account is **never** linked automatically by email or
username. To link an external identity to a local user, the user must be
authenticated and use `POST /auth/providers/:provider/link` (the state cookie
binds the link intent to that user). Conflicts return `409`:

- the identity is already linked to another user;
- the user already has a different identity or provider connection for that
  provider.

`DELETE /users/me/providers/:provider` unlinks the **workflow provider
connection**: it deletes the user's `oauth_accounts` row (and cleans up provider
webhooks) but leaves the login identity in `user_identities`. The user can
still sign in with that external identity; the next successful login through a
workflow OAuth 2.0 provider automatically re-creates the `oauth_accounts`
connection with fresh tokens. Generic OIDC identities have no workflow
connection to unlink. Local users and their identities and connections are
deleted together by the database cascade.
