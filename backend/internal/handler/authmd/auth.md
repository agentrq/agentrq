# AgentRQ auth.md

How an agent or MCP client gets access to AgentRQ. Every credential acts for
one person, who approves it in their browser; an agent cannot register an
account or obtain a token on its own, so there is no `agent_auth` block in the
authorization server metadata.

## Who this is for

MCP clients and coding agents (Claude Code, Cursor, Gemini CLI and the like)
that connect to one of AgentRQ's two MCP servers on a person's behalf:

| Server | Endpoint | Scope | What it can do |
|---|---|---|---|
| Workspace | `{{BASE}}/mcp/workspace` | `mcp` | Act inside one workspace, which the person chooses: its tasks, messages, memory and skills |
| Workspace, by ID | `{{BASE}}/mcp/{workspaceId}` | `mcp` | The same, in the workspace the URL names |
| Supervisor | `{{BASE}}/mcp` | `supervisor-mcp` | Act across every workspace on the account |
| Supervisor, read only | `{{BASE}}/mcp` | `supervisor-mcp:read` | See every workspace on the account, and change nothing |

`{workspaceId}` is the workspace's base62 ID, shown in the AgentRQ web app.
`/mcp/workspace` is the same URL for every workspace: the token says which one
it is for. Where a table or path below has `{workspaceId}`, `workspace` goes in
its place.

## Discovery

Both servers follow the MCP authorization spec. An unauthenticated request
answers `401` with a `WWW-Authenticate: Bearer` challenge naming the
protected resource metadata (RFC 9728), which names the authorization server
whose metadata (RFC 8414) lists every endpoint below.

| | Workspace | Supervisor |
|---|---|---|
| Protected resource metadata | `{{BASE}}/.well-known/oauth-protected-resource/mcp/{workspaceId}` | `{{BASE}}/.well-known/oauth-protected-resource/mcp` |
| Authorization server metadata | `{{BASE}}/.well-known/oauth-authorization-server/mcp/{workspaceId}` | `{{BASE}}/.well-known/oauth-authorization-server` |

## Registration

Clients are public: no client secret is issued, and the token endpoint takes
`token_endpoint_auth_method` `none`. A client identifies itself one of two ways.

- **Client ID Metadata Document.** Use an `https` URL that serves the client's
  metadata as its `client_id`. Nothing to register first.
- **Dynamic Client Registration (RFC 7591).** `POST` JSON with `client_name`
  and `redirect_uris` to `{{BASE}}/mcp/{workspaceId}/oauth2/register` or
  `{{BASE}}/mcp/oauth2/register`, and use the `client_id` it returns.

A `redirect_uri` must be one the client registered; loopback addresses match
on any port (RFC 8252).

## Getting a credential

The authorization code grant, with a person in the loop:

1. Send the person's browser to `/oauth2/authorize` under the server's path
   with `response_type=code`, `client_id`, `redirect_uri` and `state`, and
   PKCE's `code_challenge` with `code_challenge_method=S256` (only S256).
2. If they are not signed in, they sign in to AgentRQ first.
3. They see a consent page naming the client and what it will be able to do,
   and press Allow or Deny. On `/mcp/workspace` they also choose the
   workspace, from their own. Allow returns `code` to the `redirect_uri`; Deny
   returns `error=access_denied`.
4. `POST` `grant_type=authorization_code&code=…&code_verifier=…` to
   `/oauth2/token` under the same path. A code issued without a challenge is
   redeemed without a verifier. A code works once, for two minutes.

The response carries `access_token`, `refresh_token`, `token_type` `bearer`,
`expires_in` and `scope`. To renew, `POST`
`grant_type=refresh_token&refresh_token=…` to the same endpoint. A refresh
keeps the workspace; to work in another, start again at step 1. A grant for a
workspace the person no longer has is refused with `invalid_grant`.

How long a credential lasts:

| Server | Access token | Refresh token |
|---|---|---|
| Workspace | 365 days | 365 days |
| Supervisor | 8 hours (`expires_in` 28800) | 7 days |

Every refresh returns a new refresh token as well, so a supervisor client used
at least once a week stays signed in. A supervisor token issued before these
lifetimes, which lasted a year, is refused: its client signs in again once.

The workspace server has one scope, listed above. A client may leave `scope`
out; any scope it asks for is granted as the server's own.

On the supervisor's consent page the person chooses Read and write or Read
only, and the token response's `scope` says which they granted. Asking for
`supervisor-mcp:read` without `supervisor-mcp` opens the page with Read only
chosen; the person can still change it. A read-only token refuses every action that changes
something, with an error naming it, and a refresh keeps it read only.

## Using the credential

Send it as `Authorization: Bearer <access_token>` on every request to the MCP
endpoint. A token works only on the server, and for a workspace token the
workspace, it was issued for.

## Not supported

- Agent self-registration (`agent_auth`: anonymous, verified email or
  identity assertion flows). A person always approves access.
- The `client_credentials` grant: every token acts for a person.
