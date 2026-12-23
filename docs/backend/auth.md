# Authentication

AREA supports local username/password authentication and external identity
providers. External login is intentionally separate from provider account
linking:

- **Authentication (OIDC / OAuth login)** answers *who the user is*. The
  backend creates or resolves a local user and returns the application JWT.
- **Provider authorisation (OAuth 2.0 linking)** answers *what AREA may do on
  the user's behalf*. Access and refresh tokens are stored in `oauth_accounts`
  and used by workflows.

A successful external login also creates or refreshes the matching provider
link in `oauth_accounts`, so a new account created through GitHub or Google
starts with that provider linked. For the built-in OAuth 2.0 providers the
exchanged delegated token is stored on that link; generic OIDC identity tokens
are validated and discarded, and its provider link carries no delegated token.
No token is ever returned by the API.

## Supported providers

External login works with the built-in OAuth 2.0 providers that have a profile
fetcher (GitHub and Google) and with one generic OpenID Connect provider.

### GitHub and Google

The existing provider settings are reused:

```sh
OAUTH_GITHUB_CLIENT_ID=""
OAUTH_GITHUB_CLIENT_SECRET=""
OAUTH_GOOGLE_CLIENT_ID=""
OAUTH_GOOGLE_CLIENT_SECRET=""
```

Register the login callback URL in each provider's developer console:

```
<PUBLIC_BASE_URL>/auth/providers/github/callback
<PUBLIC_BASE_URL>/auth/providers/google/callback
```

GitHub does not implement OIDC; its OAuth 2.0 user API is used to establish the
GitHub identity (numeric user id). Google uses its OpenID Connect userinfo
endpoint (`sub`).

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
account linking keeps its separate `/providers/:provider/callback` route.

## HTTP API

| Route                                          | Auth         | Purpose                                               |
| ---------------------------------------------- | ------------ | ----------------------------------------------------- |
| `GET /auth/providers`                          | none         | List configured login providers                       |
| `GET /auth/providers/:provider/login`          | none         | Start login and redirect to the provider              |
| `POST /auth/providers/:provider/login`         | none         | Return `{ "url": ... }` and set the state cookie       |
| `POST /auth/providers/:provider/link`          | bearer       | Link an external identity to the current local user   |
| `GET /auth/providers/:provider/callback`       | state cookie | Complete the external login callback                  |
| `POST /auth/exchange`                          | none         | Exchange a one-time login code for `{ "token": ... }` |

Login/registration starts with the Authorization Code flow (PKCE S256 where the
provider supports it). State, nonce and PKCE verifier are stored in an
HMAC-signed HttpOnly cookie scoped to the callback path, valid for 10 minutes.
The callback stores a random single-use code (only its SHA-256 hash is kept in
`login_codes`, valid for one minute) and redirects to
`<FRONTEND_URL>/auth/callback?code=...`. The frontend exchanges that code at
`POST /auth/exchange` and receives the application JWT. A code can be consumed
only once, including across replicas.

Errors are JSON and use `400` for invalid state/code, `409` for identity link
conflicts, `502` for provider failures and `503` when a provider is not
configured. Tokens and codes are never logged.

## Identity resolution and linking

External identities are stored in `user_identities`, keyed by
`(provider, subject)`, with a unique `(user_id, provider)` constraint. The
first successful login creates a local user automatically. Usernames are
derived from the provider profile and made unique on collision; generated
accounts have no usable password hash, so they can only sign in through their
identity provider. The same login creates or updates the `oauth_accounts` row
for the provider, storing delegated tokens when an OAuth 2.0 token was
returned (GitHub/Google) and leaving token columns empty for generic OIDC.

An existing local account is **never** linked automatically by email or
username. To link an external identity to a local user, the user must be
authenticated and use `POST /auth/providers/:provider/link` (the state cookie
binds the link intent to that user). Conflicts return `409`:

- the identity is already linked to another user;
- the user already has a different identity for that provider.

Unlinking an external identity is not part of this flow yet; local users and
their linked identities are deleted together by the database cascade.
