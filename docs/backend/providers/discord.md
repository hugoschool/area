# Discord provider

Discord is an OAuth 2.0 provider used for external login, account linking,
Discord workflow triggers and reactions, and bot installation. For the shared
provider platform, see [providers/README.md](./README.md). For workflow engine
semantics, see [workflows/README.md](../workflows/README.md); generic provider
event delivery is described in
[workflows/provider-events.md](../workflows/provider-events.md).

## Configuration

```sh
OAUTH_DISCORD_CLIENT_ID=""
OAUTH_DISCORD_CLIENT_SECRET=""
DISCORD_BOT_TOKEN=""
# Optional overrides:
DISCORD_API_BASE_URL="https://discord.com/api/v10"
DISCORD_GATEWAY_URL="wss://gateway.discord.gg"
DISCORD_ACCESS_CACHE_TTL="30s"
```

`DISCORD_BOT_TOKEN` is required at runtime for Gateway events and REST actions.
The base OAuth scopes are `identify`, `email` and `guilds`: `guilds` is used to
check that a configured Discord channel belongs to a guild the linked user can
access.

## Setup and installation

Register both OAuth callback URLs in the Discord Developer Portal:

```text
<PUBLIC_BASE_URL>/providers/discord/callback      # provider account linking
<PUBLIC_BASE_URL>/auth/providers/discord/callback # external login
```

The bot must be invited to the guilds used by workflows with the `bot` scope
and these permissions:

| Permission | Value |
| --- | ---: |
| View Channel | 1024 |
| Send Messages | 2048 |
| Add Reactions | 64 |
| Read Message History | 65536 |
| **Combined** | **68672** |

Enable the privileged **Message Content** intent in the Discord Developer
Portal; without it Discord sends empty `content` fields on message events. The
bot must also be able to see each configured guild channel. When a channel
lookup fails because the bot is not in the guild or lacks permission, the
validation and reaction error includes invite guidance with the required
permissions and the generated install URL when the Discord provider is
configured (never the client secret or tokens).

Three authorization flows exist:

- **External login** (`POST`/`GET /auth/providers/discord/login`): requests the
  base `identify email guilds` scopes and uses the
  `<PUBLIC_BASE_URL>/auth/providers/discord/callback` callback. It does **not**
  request the `bot` scope and does not install the bot; logging in with Discord
  alone does not invite the bot to any server. See [auth.md](../auth.md).
- **Account linking from the Profile page** (`POST /providers/discord/link`):
  combines link + bot installation in one authorization prompt. The URL adds
  the link-only `bot` scope and `permissions=68672` to the base scopes, and uses
  the `<PUBLIC_BASE_URL>/providers/discord/callback` callback.
- **Standalone bot installation** (`POST /providers/discord/install`): available
  to signed-in users, including already-linked and unlinked users, through the
  Profile page's **Add bot to server** button. It returns:

  ```text
  https://discord.com/oauth2/authorize?client_id=<client-id>&permissions=68672&scope=bot
  ```

  The API requires a bearer token, returns `503` when credentials are missing,
  `403` when the service is disabled by an administrator, and `400` when the
  provider is unknown, not OAuth 2.0 or not installable. The
  URL never includes the client secret and does not set an OAuth state cookie.
  `GET /providers` reports `installable: true` for Discord.

## Identity fetcher

`DiscordFetcher` in `backend/oauth/discord.go` calls `GET /users/@me` against
`DISCORD_API_BASE_URL` (default `https://discord.com/api/v10`) with a 10-second
timeout and a 1 MiB response limit. The Discord `id` must be a snowflake string
and `username` must be present. It is registered for both provider linking and
external login.

## Workflow capabilities

Discord capabilities require a linked Discord account (`RequiresAccount: true`)
and a configured `discord` provider.

| Kind | Name | Publishes |
| --- | --- | --- |
| action | `message_received` | `message_id`, `channel_id`, `guild_id`, `content`, `author_id`, `author`, `timestamp`, `message` |
| action | `reaction_added` | `message_id`, `channel_id`, `guild_id`, `user_id`, `username`, `emoji`, `emoji_id`, `emoji_name`, `reaction` |
| reaction | `send_message` | `channel_id`, `message_id`, `content`, `timestamp` |
| reaction | `add_reaction` | `channel_id`, `message_id`, `emoji` |

### Capabilities and parameters

- `message_received` (action, `TriggerEvent`): requires `channel_id` (snowflake
  string). Ignores messages authored by bots, webhooks or the bot account
  itself. Publishes a normalized message with string IDs, content, author,
  timestamp and a `message` object.
- `reaction_added` (action, `TriggerEvent`): requires `channel_id`; optional
  `emoji` (Unicode or custom `name:id`) and `message_id` filters. Ignores bot
  and self reactions. Publishes normalized reaction fields and a `reaction`
  object.
- `send_message` (reaction): requires `channel_id` and non-empty `content` of at
  most 2000 characters. Sends with the bot token (`Authorization: Bot ...`) and
  publishes `channel_id`, `message_id`, `content` and `timestamp`.
- `add_reaction` (reaction): requires `channel_id`, `message_id` and `emoji`.
  Normalizes custom emoji to `name:id` and URL-encodes it in the Discord path.
  Publishes `channel_id`, `message_id` and `emoji`.

Snowflake IDs must be strings; numeric JSON values are rejected. Events are
filtered against the configured channel and optional filters before
normalization, and all IDs in published payloads are normalized strings.

## Access control, caching and tokens

- On enabled workflow save/enable/sync, the node validator resolves the
  configured channel with the bot REST API (`GET /channels/{id}`), requires a
  message-capable guild channel (text/announcement/thread; categories, voice,
  stage, forum/media and DM channels are rejected), then checks the channel's
  guild against the linked user's guilds (`GET /users/@me/guilds`) using the
  stored OAuth access token. The same check runs before dispatching matching
  Gateway events and again before every `send_message` and `add_reaction`
  execution; disabled drafts only validate parameter syntax.
- Channel metadata and guild membership results are cached for a short TTL
  (default 30 seconds, optional `DISCORD_ACCESS_CACHE_TTL` override) keyed by
  channel/user/token fingerprint, with singleflight collapsing concurrent
  checks and a bound of four concurrent remote validation calls. Singleflight
  maps are bounded by an in-flight limit and always clean entries with deferred
  cleanup and panic recovery so waiters cannot hang or leak entries. Token
  refreshes, `401`/`403` responses, and unlinking the Discord account via
  `DELETE /users/me/providers/discord` (through the generic `AccountUnlinkHook`)
  invalidate the relevant cache entries. Consequently, guild removal or token
  revocation on an otherwise valid-looking token can take up to the configured
  TTL to be observed; duplicate event keys skip provider validation entirely.
- Expired OAuth tokens are refreshed through the provider OAuth configuration
  and stored refresh token. Refresh requests explicitly use client credentials
  in the form body (`AuthStyleInParams`) and are serialized per account with a
  PostgreSQL advisory lock so concurrent refreshes do not race or overwrite a
  newer token; refreshed tokens are persisted with a detached bounded context.
  The same refresher runs during engine account resolution, so expired tokens
  work for Discord reactions too; other providers keep rejecting expired tokens.
- REST calls use disgo `rest` with the shared guarded outbound client transport
  (SSRF checks and timeouts), configurable base URL, disgo rate limiting, and a
  1 MiB response-body limit. The Gateway uses disgo `gateway` with a custom
  Gorilla WebSocket dialer backed by the same guarded dialer and escape hatch;
  Gateway frames are decoded in memory by disgo without an additional AREA frame
  cap. Bot and OAuth tokens are never written to errors, logs, runs or API
  responses; error messages are bounded and redact tokens. Gateway event bursts
  are absorbed by the bounded async writer and durable outbox with retry and
  recovery instead of an unbounded in-memory queue or synchronous workflow
  dispatch on the read loop.

## Event source

The Discord event source connects via the Gateway with `GUILDS`,
`GUILD_MESSAGES`, `GUILD_MESSAGE_REACTIONS` and `MESSAGE_CONTENT` intents and
converts typed `MESSAGE_CREATE` / `MESSAGE_REACTION_ADD` dispatches into
provider events. disgo handles identify, heartbeat, resume and reconnect; only
the replica holding the advisory lock connects. See
[workflows/provider-events.md](../workflows/provider-events.md) for leader
locks, the bounded writer, the durable outbox, leases and retries.

## Event identity and deduplication

- Message triggers use event key `discord:message:<message_id>`.
- Reaction triggers use
  `discord:reaction:<channel_id>:<message_id>:<user_id>:<emoji>:<occurrence>`,
  where `occurrence` is the Gateway session ID and sequence number. A re-added
  reaction produces a new sequence and therefore a new key, while a replayed or
  resumed delivery keeps the same session/sequence key and is deduplicated by
  `workflow_event_keys`.
- Disabling/deleting a workflow needs no external cleanup; dispatch reloads the
  workflow graph and ignores disabled/deleted rows. Unlinking the linked Discord
  account stops dispatch for its workflows because account checks fail; no stale
  subscriptions remain.

## Limitations

- Only guild channels are supported (DM channels are rejected).
- Only new messages and added reactions are consumed; edits, deletes and
  reaction removals are ignored.
- Attachments and embeds are not flattened into separate keys.
- The bot token is deployment-wide rather than per-user.
- Positive access cache entries can hide guild-membership revocation for up to
  `DISCORD_ACCESS_CACHE_TTL` (default 30s) unless a request returns `401`/`403`
  or the token refreshes.
