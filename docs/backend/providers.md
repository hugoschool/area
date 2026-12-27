# Providers

Providers are the external services AREA can connect to (GitHub, RSS, timers,
webhooks...). This document explains how they are implemented in the backend
and how to add a new one.

## Overview

Provider code lives in four packages:

| Package             | Responsibility                                                                               |
| ------------------- | -------------------------------------------------------------------------------------------- |
| `backend/config`    | Loads environment-backed settings, including OAuth provider credentials, once at startup      |
| `backend/providers` | Declares what a provider is, loads the built-in list, stores them in a registry              |
| `backend/oauth`     | Turns an OAuth 2.0 access token into a user `Profile` and links it with its token to a user  |
| `backend/routes`    | Exposes the registry, the account-link flow and the linked-providers endpoint                 |

The flow is: **declaration** (`providers.Provider`) → **registry**
(`providers.Registry`) → **HTTP** (`routes`) → **identity** (`oauth.Fetcher`) →
**link and token storage** (`oauth.LinkAccount`). Dependencies are built once in
`main` and passed explicitly through `config.Config`, `routes.Dependencies` and
the connector runtime.

Executable workflow capabilities (actions, conditions, reactions), their
parameters and the keys they publish live in `backend/connectors` and are
exposed by `GET /catalog`. See [workflows](./workflows.md) for that catalogue,
the workflow model and the execution engine.

Provider-managed webhooks share the public endpoint
`POST /providers/:provider/webhooks/:token`. The `:provider` segment identifies
the integration, and the endpoint path stays the same as new providers are added.
Each provider is responsible for its webhook registration lifecycle,
delivery authentication, payload parsing and supported event types. Provider
integrations register a `ProviderWebhookReceiver` in the workflow catalog for
inbound verification and decoding. Registrations and credentials are stored
per provider in `workflow_provider_webhooks`, scoped by provider and token, and
are never returned by the API.

## The provider model

A provider is a static declaration, defined in `backend/providers/providers.go`:

```go
type Provider struct {
    ID          string        // stable, URL-safe identifier ("github", "rss", ...)
    Name        string        // human readable name
    Description string        // shown by the frontend
    Auth        AuthType      // how users grant access
    OAuth2      *OAuth2Config // required iff Auth == AuthOAuth2
}
```

### Auth types

`AuthType` describes how access is granted:

| Constant     | Value       | Meaning                                                       |
| ------------ | ----------- | ------------------------------------------------------------- |
| `AuthNone`   | `"none"`    | No credentials needed (webhooks, timers, public feeds)        |
| `AuthOAuth2` | `"oauth2"`  | OAuth 2.0 authorization code flow                             |
| `AuthAPIKey` | `"api_key"` | Static token provider (**not usable yet**, storage is missing) |

`Provider.Configured()` decides whether a provider can be used right now:

- `AuthNone` → always `true`.
- `AuthOAuth2` → `true` only when the OAuth 2.0 client ID **and** secret are set.
- anything else → `false` (API key support is not implemented).

### OAuth 2.0 configuration

```go
type OAuth2Config struct {
    ClientID        string            // from OAUTH_<ID>_CLIENT_ID
    ClientSecret    string            // from OAUTH_<ID>_CLIENT_SECRET
    AuthURL         string            // provider authorization endpoint
    TokenURL        string            // provider token endpoint
    Scopes          []string          // base scopes used for login, linking and install unless overridden
    LoginAuthParams map[string]string // extra authorization query params for external login

    // Link-only settings. They apply only to provider account linking and not
    // to external login, token refresh, or bot installation.
    LinkScopes     []string
    LinkAuthParams map[string]string

    // Optional bot-only authorization/install flow. It reuses AuthURL and
    // ClientID and never includes ClientSecret.
    Install *InstallConfig
}

type InstallConfig struct {
    Scopes     []string          // scopes requested by the install flow, e.g. "bot"
    AuthParams map[string]string // extra query params, e.g. "permissions": "68672"
}
```

`OAuth2Config.Config(redirectURL)` builds a `golang.org/x/oauth2.Config` and
returns:

- `ErrNotOAuth2` when `AuthURL`/`TokenURL` are empty,
- `ErrNotConfigured` when the client ID/secret are missing.

`LoginAuthParams` adds authorization query parameters only to the external
login URL, not to workflow provider linking or bot installation. For example,
Google configures `access_type=offline` and `prompt=consent` so login can obtain
a refresh token for the automatically linked provider connection.

`LinkScopes` and `LinkAuthParams` add scopes and authorization query parameters
only to the provider account-linking URL (`POST /providers/:provider/link`).
They are not sent during external login, token refresh, or the standalone
install flow. Linking merges `Scopes` and `LinkScopes` in order without
duplicates. Google's link URL keeps the existing offline/consent behavior so it
can obtain a refresh token.

`Install`, when set, declares a bot-only authorization/install flow
(`Provider.Installable()`). `Provider.InstallURL()` builds the URL from the
provider's existing `AuthURL` and `ClientID`, the install `Scopes`, and sorted
install `AuthParams`; query parameters are URL-encoded and `client_secret` is
never included. It returns `ErrNotOAuth2` for non-OAuth providers,
`ErrNotInstallable` when `Install` is absent, and `ErrNotConfigured` when the
provider credentials are missing.

`Provider.Validate()` checks the declaration itself: non-empty `ID` and `Name`,
a known auth type, OAuth settings only on `AuthOAuth2` providers (including
`Install`, which is rejected on non-OAuth providers), absolute `http(s)` URLs
for both endpoints, non-empty single-token scopes, valid authorization
parameter names, at least one install scope when `Install` is set, and no
`client_secret` authorization parameter. The registry calls it on registration,
so an invalid provider fails at startup.

## The registry

`backend/providers/registry.go` owns the list of providers:

```go
registry.Register(p)       // validates, rejects duplicate IDs, stores a deep copy
registry.Get(id)           // returns a copy + whether it exists
registry.List()            // all providers, sorted by ID
registry.OAuth2Providers() // only AuthOAuth2 providers, sorted by ID
```

The registry is safe for concurrent use (guarded by a `sync.RWMutex`) and always
returns **copies**, so callers cannot mutate the stored providers.

## Built-in providers and loading

`backend/providers/builtin.go` contains `builtins()`, the hard-coded list of
providers known by the server. The current list is:

| ID        | Auth        | Purpose                                  |
| --------- | ----------- | ---------------------------------------- |
| `discord` | `oauth2`    | Discord messages and reactions           |
| `github`  | `oauth2`    | Repositories, issues and pull requests   |
| `google`  | `oauth2`    | Google account and calendar events       |
| `rss`     | `none`      | Public feeds and their new items         |
| `timer`   | `none`      | Time-based triggers and delays           |
| `webhook` | `none`      | Inbound webhooks and outbound HTTP calls |

At startup, `config.Load(os.Getenv)` reads the environment once and builds the
OAuth 2.0 credential map for every provider returned by
`providers.BuiltinOAuth2IDs()`. `main` then calls `providers.Load(credentials)`,
which:

1. starts an empty registry,
2. applies the configured client ID/secret to each built-in provider,
3. registers the provider.

Credentials use `EnvName(providerID, credential)`, which produces
`OAUTH_<ID>_<CREDENTIAL>` with the ID upper-cased and `-` replaced by `_`:

| Provider ID | Variable                      |
| ----------- | ----------------------------- |
| `discord`   | `OAUTH_DISCORD_CLIENT_ID`     |
| `discord`   | `OAUTH_DISCORD_CLIENT_SECRET` |
| `github`    | `OAUTH_GITHUB_CLIENT_ID`      |
| `github`    | `OAUTH_GITHUB_CLIENT_SECRET`  |
| `google`    | `OAUTH_GOOGLE_CLIENT_ID`      |
| `google`    | `OAUTH_GOOGLE_CLIENT_SECRET`  |

An invalid built-in declaration makes `providers.Load` return an error and
`main` panic at startup. The registry is injected explicitly into route handlers
and the connector runtime; there is no process-wide provider singleton.

Discord also uses `DISCORD_BOT_TOKEN` for Gateway event delivery and for
sending messages/reactions. The Discord provider is installable: its base
scopes are `identify`, `email` and `guilds`, linking adds the `bot` scope with
`permissions=68672` (View Channel, Send Messages, Add Reactions and Read
Message History), and the standalone install flow requests `scope=bot` with the
same permissions. Linking a Discord account therefore prompts for both the user
account authorization and adding the bot to a server in one flow; Discord
external login alone does not add the bot. Signed-in users can also add or
re-invite the bot from the Profile page ("Add bot to server"), which calls
`POST /providers/discord/install`. The optional `DISCORD_API_BASE_URL` overrides
the Discord REST base URL (default `https://discord.com/api/v10`) and the optional
`DISCORD_GATEWAY_URL` overrides the Gateway URL
(default `wss://gateway.discord.gg`). See
[workflows](./workflows.md#discord-connector) for bot permissions, the
privileged Message Content intent and the Discord setup checklist. Discord REST
responses are capped at 1 MiB and token refreshes are serialized per account.

## HTTP routes

Routes are wired in `backend/routes/register.go`:

| Route                                | Auth           | Handler                | Purpose                                |
| ------------------------------------ | -------------- | ---------------------- | -------------------------------------- |
| `GET /providers`                     | none           | `ProvidersHandler`     | List providers and their status        |
| `POST /providers/:provider/link`     | bearer token   | `OAuthHandler.Link`    | Return the provider authorization URL  |
| `POST /providers/:provider/install`  | bearer token   | `OAuthHandler.Install` | Return the bot installation URL        |
| `GET /providers/:provider/callback`  | state cookie   | `OAuthHandler.Callback`| Link the provider identity to the user |
| `GET /users/me/providers`            | bearer token   | `UserProvidersHandler` | List the providers linked to the user  |
| `DELETE /users/me/providers/:provider`| bearer token  | `UserProviderUnlinkHandler` | Unlink the user's workflow provider connection |

### Listing providers

`ProvidersHandler` returns `id`, `name`, `description`, `auth`, `configured`,
`installable` and, for OAuth 2.0 providers, `scopes`. `installable` is `true`
when the provider declares an `Install` flow. It **never** exposes client IDs
or secrets.

### Bot installation

`POST /providers/:provider/install` is authenticated with the bearer token and
returns `{"url": "..."}` for a configured provider that declares an `Install`
flow. It returns `503` when the provider credentials are missing and `400` (or
`404`) when the provider is unknown or not installable. The returned URL is
built by `Provider.InstallURL()` using the provider `AuthURL`, client ID,
install scopes and params; it never includes the client secret and does not set
an OAuth state cookie. The Profile page shows an **Add bot to server** button
for installable configured providers, including already-linked Discord
accounts and unlinked configured providers, and navigates to this URL.

Discord's standalone install URL is:

```text
https://discord.com/oauth2/authorize?client_id=<client-id>&permissions=68672&scope=bot
```

It reuses the same permission integer (`68672`: View Channel 1024 + Send
Messages 2048 + Add Reactions 64 + Read Message History 65536) as the link
flow. External Discord login does not install the bot.

### Linked providers

`UserProvidersHandler` (in `backend/routes/user.go`) reads the `oauth_accounts`
rows of the authenticated user and returns only `id`, `name` and
`provider_user_id` for each link. The `name` falls back to the provider ID when
the provider is no longer in the registry. A user has at most one linked account
per provider; this is enforced by a unique index on `(user_id, provider)`.
Access and refresh tokens are stored on the same rows and are never exposed by
this or any other API response.

### Token storage

OAuth tokens are persisted in `oauth_accounts`: migration `000007_oauth_tokens`
adds `access_token`, `refresh_token` and `token_expiry`, and migration
`000009_provider_webhooks` adds `token_type`:

| Column          | Purpose                                      |
| --------------- | -------------------------------------------- |
| `access_token`  | Bearer token used for provider API calls     |
| `refresh_token` | Optional refresh token returned by the IdP    |
| `token_type`    | Token type reported by the provider          |
| `token_expiry`  | Optional absolute expiry timestamp           |

The `OAuthAccount` model hides these columns from JSON with `json:"-"` and
redacts them when formatted. They are never logged or returned by routes. Tokens
are currently stored without encryption at rest; authenticated encryption is
tracked separately by `SEC-CRYPTO` (#48). Accounts linked before this migration
have an empty token until the user links the provider again. Unlinking a
provider deletes its row and therefore its token. `DELETE
/users/me/providers/:provider` removes only the workflow provider connection
(`oauth_accounts` row and its provider webhooks); the login identity in
`user_identities` remains, so the user can still sign in with that provider,
and the next successful external login automatically re-links the workflow
connection with fresh tokens. Generic OIDC logins never create `oauth_accounts`
rows.

### Account linking

Providers are **not** used for delegated account actions on an existing user
from the provider flow. A user can authenticate through an external identity
provider first (`/auth/providers/:provider/login`, with GitHub, Google, Discord
or a generic OIDC issuer — see [auth](./auth.md)) and then link provider access to that account
using `POST /providers/:provider/link`. The provider link flow never creates a
user and is deliberately separate from external login.

`OAuthHandler` (in `backend/routes/oauth.go`) is built by
`NewOAuthHandler(registry, db, cfg)`. It receives the database handle, JWT
secret, `PUBLIC_BASE_URL`, `FRONTEND_URL`, cookie policy and a
`map[string]oauth.Fetcher` keyed by provider ID from the loaded
`config.Config`; it does not read the environment after startup.

Link (`POST /providers/:provider/link`):

1. require a bearer token and look up the current user (otherwise `401`),
2. look up the provider and require `AuthOAuth2` (otherwise `400`),
3. require a registered fetcher (missing → `501 not implemented`),
4. require `PUBLIC_BASE_URL` (otherwise `500`),
5. build the OAuth config with the callback URL
   `<PUBLIC_BASE_URL>/providers/<id>/callback` (`503` when not configured),
6. merge the provider's `Scopes` with `LinkScopes` (deduplicated, preserving
   order) and apply sorted `LinkAuthParams` to the authorization URL; Google's
   existing offline/consent authorization parameters are preserved,
7. generate a random `state`, then sign it with `JWT_SECRET` (HMAC-SHA256) so the
   cookie binds the flow to the user, the provider and an expiry,
8. store the signed value in an HttpOnly `oauth_state_<id>` cookie, scoped to
   `<base-path>/providers/<id>`, valid for 10 minutes,
9. return `200 {"url": "<provider authorization URL>"}`. The client navigates to
   this URL. The callback contract and state cookie are unchanged.

Callback (`GET /providers/:provider/callback`):

1. validate the signed state cookie and compare `state` in constant time
   (otherwise `400`),
2. find the fetcher for this provider (missing → `501`),
3. exchange the code for a token (`502` on failure),
4. `fetcher.Fetch(ctx, token)` to get an `oauth.Profile` (`502` on failure),
5. `oauth.LinkAccount(ctx, db, userID, providerID, profile, token)`:
   - `ErrAccountLinked` → `409` (identity already linked to another user),
   - `ErrProviderAlreadyLinked` → `409` (user already has a different identity
     linked for this provider),
   - `ErrInvalidProfile` → `502` (profile has no stable ID),
   - any other error → `500`,
6. store the exchanged token on the linked account, then redirect `303` to the
   frontend profile page. No token is sent to the client.

`oauth.LinkAccount` (in `backend/oauth/account.go`) looks up an
`oauth_accounts` row by `(provider, provider_user_id)`:

- same user → tokens refreshed with `oauth.SaveToken`, success,
- other user → `ErrAccountLinked` (existing link is not modified),
- same user already has another identity for this provider →
  `ErrProviderAlreadyLinked`,
- no row → create the link with the token, relying on the unique constraints for
  concurrent callbacks.

GitHub requests the `read:user`, `repo` and `admin:repo_hook` scopes so workflow
triggers can register repository webhooks and reactions can create issues and
comments. Accounts linked before `admin:repo_hook` was requested must relink
GitHub before saving GitHub trigger workflows. The GitHub REST API base URL can
be overridden with `GITHUB_API_BASE_URL` for a GitHub Enterprise instance or
tests; it defaults to `https://api.github.com`. Repository webhooks call back to
`PUBLIC_BASE_URL` at `/providers/github/webhooks/:token`; their per-workflow
token and HMAC secret are stored in `workflow_provider_webhooks` and are never
returned by the API. Like OAuth tokens, these secrets are not encrypted at rest yet pending
`SEC-CRYPTO` (#48).

Discord requests the `identify`, `email` and `guilds` scopes for login. Linking
uses the same base scopes plus the link-only `bot` scope and
`permissions=68672`, so the Discord authorization screen combines account
linking with adding the bot to a server. Linking uses the callback
`<PUBLIC_BASE_URL>/providers/discord/callback`; external login uses
`<PUBLIC_BASE_URL>/auth/providers/discord/callback` and never requests the
`bot` scope or installs the bot. Users who are already linked (or have no
account to link) use `POST /providers/discord/install` (the Profile page's
**Add bot to server** button) to install the bot with `scope=bot` and
`permissions=68672`. The `guilds` scope is used to check that a workflow's
configured Discord channel belongs to a guild the linked user can access;
expired user tokens are refreshed with the provider OAuth configuration and
stored refresh token. Discord workflows also require `DISCORD_BOT_TOKEN` and a
bot invited to the relevant guilds with View Channel, Send Messages, Read
Message History and Add Reactions permissions. When a channel lookup fails
because the bot is missing from the guild or lacks permission, the error
includes invite guidance and the generated install URL when the Discord
provider is configured. Enable the privileged Message Content intent in the
Discord Developer Portal so message content is delivered to the Gateway.
`DISCORD_API_BASE_URL` and `DISCORD_GATEWAY_URL` are optional test/self-hosted
overrides.

### State cookie

The cookie value is `userID.state.expires.signature`, signed with HMAC-SHA256
over the provider ID and payload using `JWT_SECRET`. The cookie path includes the
path prefix of `PUBLIC_BASE_URL` (e.g. `https://example.com/api` →
`/api/providers/github`) so subpath deployments receive it on the callback.

Because the browser must send this cookie, CORS is configured with
`AllowCredentials: true` in `backend/main.go`.

## Identity fetchers

`backend/oauth/profile.go` defines what a fetcher produces:

```go
type Profile struct {
    ID       string // provider-side unique ID
    Username string
    Email    string
}

type Fetcher interface {
    Fetch(ctx context.Context, token *oauth2.Token) (Profile, error)
}
```

`backend/oauth/github.go` is the reference implementation. `GitHubFetcher.Fetch`
builds an authenticated client, calls `GET /user`, applies a timeout and a
response size limit, and maps the JSON into a `Profile`. `ID` and `Username`
must be non-empty. Pass `GITHUB_API_BASE_URL` to `oauth.NewGitHubFetcher` to use
a different API base URL.

`backend/oauth/discord.go` implements `DiscordFetcher`: it calls
`GET /users/@me` against `DISCORD_API_BASE_URL` (default
`https://discord.com/api/v10`) with a 10-second timeout and a 1 MiB response
limit. The Discord `id` must be a snowflake string and `username` must be
present. It is registered for both provider linking and external login.

## Adding a new provider

### 1. Declare it

Add an entry to `builtins()` in `backend/providers/builtin.go`.

OAuth 2.0 example:

```go
{
    ID:          "gitlab",
    Name:        "GitLab",
    Description: "Repositories, issues and merge requests.",
    Auth:        AuthOAuth2,
    OAuth2: &OAuth2Config{
        AuthURL:  "https://gitlab.com/oauth/authorize",
        TokenURL: "https://gitlab.com/oauth/token",
        Scopes:   []string{"read_user"},
    },
},
```

Always-available provider (no credentials):

```go
{
    ID:          "weather",
    Name:        "Weather",
    Description: "Public weather feeds.",
    Auth:        AuthNone,
},
```

Guidelines:

- `ID` must be unique, lower-case and URL-safe (it becomes a path segment and an
  environment variable component).
- `Name` and `Description` are user-facing.
- Only set `OAuth2` when `Auth` is `AuthOAuth2`. Add an `Install` block inside
  `OAuth2` only when the provider supports a standalone bot/application
  install flow; its scopes must be non-empty and it reuses `AuthURL`/`ClientID`.
- Link-only scopes/params belong in `LinkScopes`/`LinkAuthParams`; login-only
  params belong in `LoginAuthParams`.

### 2. Add the credentials (OAuth 2.0 only)

Credentials are read automatically from `OAUTH_<ID>_CLIENT_ID` and
`OAUTH_<ID>_CLIENT_SECRET`. For the GitLab example above:

```sh
OAUTH_GITLAB_CLIENT_ID=""
OAUTH_GITLAB_CLIENT_SECRET=""
```

Add these lines to `.env.example` (and your local `.env`). Without them the
provider still appears in `/providers` but reports `"configured": false`, and
`/providers/:provider/link` returns `503`.

### 3. Implement a fetcher (OAuth 2.0 only)

Create `backend/oauth/gitlab.go` implementing `oauth.Fetcher`:

```go
type GitLabFetcher struct {
    BaseURL string
}

func (f *GitLabFetcher) Fetch(ctx context.Context, token *oauth2.Token) (Profile, error) {
    // - reject a nil/invalid token
    // - build an oauth2 client, call the provider API
    // - map the response into Profile{ID, Username, Email}
}
```

Rules to follow, as in the GitHub fetcher:

- reject nil or invalid tokens,
- use a request timeout and an `io.LimitReader` on the response body,
- return an error on non-2xx responses,
- ensure `ID` (and preferably `Username`) is present.

### 4. Register the fetcher

Register it in `defaultFetchers` in `backend/routes/oauth.go`:

```go
func defaultFetchers(cfg config.Config) map[string]oauth.Fetcher {
    return map[string]oauth.Fetcher{
        "github": oauth.NewGitHubFetcher(cfg.Connectors.GitHubAPIBaseURL),
        "gitlab": oauth.NewGitLabFetcher(""),
    }
}
```

The key **must** match the provider `ID`. A provider without a fetcher is
rejected at the link step with `501 not implemented` (and again at the callback).
Provider base URLs come from `config.Connectors`, loaded once from environment
variables such as `GITHUB_API_BASE_URL` and `GOOGLE_API_BASE_URL`.

### 5. Configure the provider application

In the provider's developer console, register the callback URL:

```
<PUBLIC_BASE_URL>/providers/<id>/callback
```

e.g. `https://api.example.com/providers/gitlab/callback`.

### 6. Test

Follow the existing tests:

- `backend/providers/providers_test.go` for declaration and registry behaviour,
- `backend/routes/providers_test.go` for the listing endpoint,
- `backend/routes/oauth_test.go` for the link/callback flow,
- `backend/routes/user_test.go` for `/users/me/providers`,
- `backend/oauth/github_test.go` as a model for a fetcher test using `httptest`.

For a new declaration, at minimum assert it loads and reports the expected
`Configured()` value; for OAuth 2.0, assert the generated authorization URL and
the fetched profile.


## Notes and gotchas

- The built-in list is loaded **once**; restart the process after changing
  credentials or declarations.
- A provider that is declared but not configured is still listed, with
  `configured: false`; secrets are never returned by the API.
- `AuthAPIKey` is declared but unimplemented: such providers always report
  `configured: false`.
- The link flow never issues a JWT or creates a user.
- For external login/registration and OIDC identity linking, see
  [auth](./auth.md). Login identities are stored separately from delegated
  provider tokens: `user_identities` is keyed by `(issuer, subject)`, while
  `oauth_accounts` stores workflow connections and tokens for real OAuth 2.0
  workflow providers. External login auto-links GitHub/Google-style providers
  atomically, preserves existing connections and refresh tokens, and generic
  OIDC logins do not touch `oauth_accounts`.
- `DELETE /users/me/providers/:provider` unlinks the workflow connection only;
  the login identity remains and a later external login reconnects the
  provider automatically.
- OAuth tokens are stored server-side in `oauth_accounts` and are never returned
  by the API or written to logs. They are not encrypted at rest yet; do not use
  real credentials in shared databases until `SEC-CRYPTO` (#48) lands.
- Accounts linked before token persistence was added have no stored token and
  must be relinked before provider actions or reactions can use them.
- The state cookie is signed with `JWT_SECRET`; rotating that secret invalidates
  in-flight link flows.
- The state cookie path follows `PUBLIC_BASE_URL`'s path prefix so subpath
  deployments receive it on the callback; keep the `/providers/:provider/...`
  route shape.
