# The AgentRQ cluster protocol

**Protocol version: 1**

This is the contract between AgentRQ instances and a cluster proxy, the
reverse proxy that lets several instances serve one deployment. It sends
every request of an account to the one instance that holds that account. The
proxy is a separate program. It shares no code with AgentRQ: it implements
this document and runs the golden vectors below.

This document covers what goes over the wire and nothing else. How a proxy
picks an account's instance, stores its ring or holds requests is its own
business. With cluster mode off, none of this exists: an instance serves no
internal route and reads no cluster header.

Words used here:

- **instance**: one AgentRQ server process, named by `AGENTRQ_INSTANCE_ID`.
- **proxy**: one replica of the cluster proxy.
- **owner**: the instance the proxy sends an account's requests to.

## 1. The account key

The **account key** is the account's (the user's) int64 id, written in decimal:
no sign, no leading zeros, no padding, for example `7301234567890123456`. A
key is always greater than 0. Wherever this protocol names an account, in a
header, a path or a vector, it uses this spelling.

Credentials spell the account differently, in monoflake **base62**: the
alphabet `0-9A-Za-z` in that order, most significant digit first. AgentRQ
writes it zero-padded to 11 characters (`8hLjMy0Qexc` is
`7301234567890123456`). A reader accepts 1 to 11 characters. A string with
any other character, longer than 11 characters, over `2^63-1`, or decoding
to 0 names no account.

## 2. Reading the account from a request

The proxy reads the account **without verifying anything**. It holds no
signing key. A forged or expired credential still names an account, so it
goes to that account's owner, which refuses it exactly as it does today. All
a forger can choose is which instance refuses them.

### 2.1 Entries

A request is classified by its host and path, in this order. The host is
compared in lower case, without its port. `<domain>` is the deployment's
`app.domain`.

| # | Entry | Matches |
|---|---|---|
| 1 | `supervisor-mcp`, by host | host `mcp.<domain>`, **any path** |
| 2 | `daemon`: agentrqd connect | path `/api/v1/daemon/connect` |
| 3 | `terminal`: terminal viewer socket | path `/api/v1/sessions/{id}/terminal` |
| 4 | `browser`: Chrome extension socket | path `/api/v1/browser/connect` |
| 5 | `acp`: native ACP socket | path `/api/acp/v1`, the workspace MCP hosts included |
| 6 | `workspace-mcp`, by host | host `{id}.mcp.<domain>` (the workspace id in base36) and path `/` |
| 7 | `workspace-mcp`, by path | path `/mcp/{id}` (the workspace id in base62) |
| 8 | `supervisor-mcp`, by path | path `/mcp` |
| 9 | `app`: REST, the event streams, the app, everything else | any other request |

`{id}` is one non-empty path segment. Matching is exact: `/mcp/{id}/oauth2/token`
and `/mcp/oauth2/token` are `app`, not MCP entries.

Rule 1 comes first because the instance serves the supervisor MCP at every
path of `mcp.<domain>`, `/mcp/{id}` and `/api/acp/v1` included. The few
paths it serves otherwise there (OAuth, `.well-known`) are stateless, so
routing them by a credential is harmless.

### 2.2 Sources, in order

| Entry | Sources, first to last |
|---|---|
| `daemon` | header `X-AgentRQ-User-Id` |
| `terminal` | query `ticket`, then cookie `at` |
| `browser` | query `ticket` |
| `acp` | header `Authorization` |
| `workspace-mcp` | query `token`, then header `Authorization` |
| `supervisor-mcp` | query `token`, then header `Authorization`, then cookie `at` |
| `app` | cookie `at` |

Each list is the order in which the instance itself picks the credential it
authenticates with. Reading the same one means the proxy routes by the
credential that will be checked.

- **The first source present decides.** A source is present when its value
  is not empty. If that value names no account, the request names none: the
  proxy does **not** go on to the next source. The instance does not either.
- `Authorization` is a source only when it starts with exactly `Bearer `
  (case-sensitive, one space). The token is the rest of the value. Any other
  scheme counts as absent.
- A query parameter is its first value after URL decoding, among the pairs
  that decode: a pair holding `;` or an invalid `%` escape, in its name or
  its value, is skipped, and `+` is a space.
- A cookie is the first valid cookie of that name in the `Cookie` headers.
  A value is valid when, after one pair of surrounding double quotes is
  removed, every byte is between `0x20` and `0x7E` and none is `"`, `;` or
  `\`. An invalid one is skipped.
- Skipping matches the instance, which reads past a malformed pair or cookie
  to the next one. Reading the first raw value instead would let a client
  have its request served away from its account's owner.

### 2.3 What each source holds

| Source | Holds | Account |
|---|---|---|
| `X-AgentRQ-User-Id` | base62 account id | decoded as in section 1 |
| `ticket`, `token`, bearer, `at` | a JWT | its `sub` claim, decoded as in section 1 |

The agentrqd bearer is an opaque machine token, not a JWT, and is never read.
The instance refuses a connect whose `X-AgentRQ-User-Id` contradicts that
token, but accepts one without the header. Every agentrqd with a socket
sends the header. **A `daemon` request that names no account is refused by
the proxy** with `401` and never forwarded: on an instance that does not own
the account, the machine would register where its owner cannot find it.

To read a JWT: split it on `.` into exactly three parts, decode the second
as unpadded base64url, parse it as a JSON object, and take `sub` if it is a
string. Any failure at any step means the credential names no account. The
signature, `exp`, `nbf`, `aud` and the algorithm are **ignored**.

Which credentials appear where:

| Credential | Minted by | Seen at |
|---|---|---|
| Access token, cookie `at` | `CreateToken` | `app`, `terminal`, `supervisor-mcp` |
| Terminal ticket | `CreateTerminalTicket` | `terminal` |
| Browser ticket | `CreateBrowserTicket` | `browser` |
| Workspace MCP token | `CreateMCPToken` (also through OAuth) | `workspace-mcp`, `acp` |
| Supervisor token, read-only token and launch token | `CreateSupervisorToken`, `CreateSupervisorLaunchToken` | `supervisor-mcp` |

**Never read:** the `Mcp-Session-Id` (a workspace MCP request without a token
is refused before its session id is looked at), the refresh cookie `rt`, and
request bodies.

### 2.4 Requests that name no account

These include login, OAuth (`/mcp/{id}/oauth2/*`, `/mcp/oauth2/*`,
`mcp.<domain>/oauth2/*`, the `.well-known` documents), `/storage/`,
`/pub/stats`, hooks (`/api/v1/hooks/in/{id}`), Slack (`/slack/*`), static
files, `/api/v1/auth/refresh`, and any request without a credential. They may
go to **any** instance: each one is either stateless or refused there. The
one exception is `daemon`, which the proxy refuses (section 2.3).

### 2.5 The golden vectors

[`backend/internal/service/auth/testdata/cluster_vectors.json`](../backend/internal/service/auth/testdata/cluster_vectors.json)
holds one vector per case above. Each gives the entry (its kind, method,
host and path), the request and the expected account key, or `null`, with
the source it came from. The request has `headers`, `cookies` (sent as
`name=value` after any `Cookie` header in `headers`) and `query` (one pair
per name), or `rawQuery`, the query exactly as sent. Its credentials are
real: AgentRQ's token service mints them with fixed test keys under a fixed
clock, and a test checks that the instance accepts each live one. The same
test runs the rules of this section over every vector.

Without `-update` that test fails when the minted file differs by one byte.
So a change to any token's format fails AgentRQ's CI before a proxy sees it.
To regenerate it after a change that is meant:

```bash
cd backend && go test ./internal/service/auth -run ClusterVectors -update
```

If the change alters what a proxy reads, it also bumps the protocol
(section 6).

## 3. Requests the proxy routes

On every request it routes, the proxy:

1. **removes** every client-sent `X-AgentRQ-Account`,
   `X-AgentRQ-From-Instance` and `X-AgentRQ-Cluster-*` header;
2. **stamps** `X-AgentRQ-Account: <key>` when the request names an account
   (section 2), and sends no such header when it does not;
3. **sets** `X-Real-IP` and `X-Forwarded-For` to the TCP peer's address and
   `X-Forwarded-Proto` to the scheme the client used (`https` at a TLS edge),
   replacing any the client sent. Both address headers are overwritten,
   because an instance may be configured to read either one
   (`network.clientIpHeader`), and the client must not write it.

Every other header passes through untouched, agentrqd's own
`X-AgentRQ-User-Id` and the `Host` header included. The workspace MCP builds
its OAuth issuer from the host, and the host check reads it.

An instance believes these headers only from a peer listed in
`AGENTRQ_TRUSTED_PROXIES`, and reads the client address from `X-Real-IP`,
its default client-address header, or from `X-Forwarded-For` if so
configured. It records the accounts the proxy routes
to it, by the stamped `X-AgentRQ-Account` from a trusted peer only, and drops
an account from that set when it releases it (section 5.1). It forwards
events only for accounts **not** in that set. An event for an owned account
with no local subscriber has no subscriber anywhere, so it is dropped rather
than sent back through the proxy.

## 4. Internal calls

Internal calls go from a proxy to an instance and from an instance to a
proxy, on a private internal listener, never on the public port. Each call
carries:

| Header | Value |
|---|---|
| `X-AgentRQ-Cluster-Protocol` | `1` |
| `X-AgentRQ-From-Instance` | the sender's `AGENTRQ_INSTANCE_ID`, or `proxy:<replica id>` from a proxy |
| `X-AgentRQ-Account` | the account key, on a call about one account; absent otherwise |
| `X-AgentRQ-Cluster-Time` | the send time, in Unix seconds, decimal |
| `X-AgentRQ-Cluster-Signature` | `v1=` followed by the lowercase hex HMAC-SHA256 of the canonical string, keyed by the secret |

### 4.1 The canonical string

Seven lines joined by LF (`\n`), with **no** trailing LF:

```
agentrq-cluster-v1
<METHOD>
<request-target>
<X-AgentRQ-Cluster-Time>
<X-AgentRQ-Account, or empty when absent>
<X-AgentRQ-From-Instance>
<lowercase hex SHA-256 of the body>
```

- `METHOD` is the request method as sent, for example `POST`.
- `request-target` is the path, plus `?` and the raw query when there is
  one, exactly as sent, with no normalising or re-encoding.
- The body hash covers the exact body bytes. With no body it is the hash of
  the empty string,
  `e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`.

### 4.2 Verifying

In this order:

1. A protocol the receiver does not know, or no protocol header, is answered
   `400` with the body `{"error":"cluster_protocol_unsupported"}`.
2. The time must be within 60 seconds of the receiver's clock, either way.
3. The signature is compared in constant time, against the current secret
   and then the previous one.
4. Any other failure (missing headers, a bad time, a bad signature) is
   answered `401` with no detail.

Each refusal is counted in a metric, by its reason.

There is no nonce: a call captured on the internal network can be replayed
until its time is more than 60 seconds old. The internal listener is private,
and every endpoint must tolerate receiving the same call twice.

### 4.3 Secrets

`AGENTRQ_CLUSTER_SECRET`, at least 32 bytes, signs and verifies.
`AGENTRQ_CLUSTER_SECRET_PREVIOUS`, if set, also verifies. Instances and
proxies read the same two variables. To rotate with no refused call, roll out
each step to every instance and proxy before the next one:

1. the old secret as `AGENTRQ_CLUSTER_SECRET`, the new one as `_PREVIOUS`:
   everyone verifies both and signs with the old one;
2. the new secret as `AGENTRQ_CLUSTER_SECRET`, the old one as `_PREVIOUS`:
   everyone signs with the new one;
3. `_PREVIOUS` removed.

### 4.4 Signature vectors

[`backend/internal/service/clusterauth/testdata/hmac_vectors.json`](../backend/internal/service/clusterauth/testdata/hmac_vectors.json)
pins the canonical string and the signature of each case, including the
accepted and refused ones. Its test sits next to the code that signs and
verifies, in `backend/internal/service/clusterauth`.

## 5. Endpoints

Each endpoint below takes the headers of section 4. Its request and answer
bodies are pinned by the change that builds it, and added here before that
change merges.

### 5.1 On the instance

- **`POST /internal/v1/accounts/{id}/release`**: `{id}` is the account key,
  the same as the call's `X-AgentRQ-Account`. The proxy calls it on an
  account's old owner when the account moves, before it closes the account's
  connections. The instance ends the account's native ACP links as it does at
  shutdown, so no task is left blocked, and removes the account's MCP
  workspace servers. It then drops the account from its owned set. The call
  is idempotent, and several proxies may make it.
- **`POST /internal/v1/deliver`**: an event for an account this instance
  owns, sent on by another instance through the proxy. The instance publishes
  it locally and **never forwards it again**.

### 5.2 On the proxy

- **`POST /internal/v1/route?path=<owner-side path>`**: an instance sends an
  internal call for an account it may not own. The proxy forwards it to that
  account's owner. This is how events reach the owner's
  `/internal/v1/deliver`, and how an instance hands on a request whose account
  it found only in its database (Slack).
  - `X-AgentRQ-Account` is required: it names the account whose owner is
    wanted.
  - `path` is the request-target to call at the owner, its own query
    included, URL-escaped as one query value, for example
    `/internal/v1/route?path=%2Finternal%2Fv1%2Fdeliver`. It is part of the
    signed request-target (section 4.1) like any other query.
  - The body passes through as-is.
  - The proxy verifies the call, then makes a new one to the owner: `POST`
    at the decoded `path`, the same body and `X-AgentRQ-Account`, signed
    afresh with `X-AgentRQ-From-Instance: proxy:<replica id>`. The owner's
    status and body are the answer.
- **`GET /internal/v1/ring`**: the proxy's current view of the ring, for
  operators and checks.

## 6. Versions

The version is `X-AgentRQ-Cluster-Protocol` on internal calls and the
`protocol` field of both vector files. It is bumped by any change that
an implementation of the previous version would get wrong: how the account is
read (section 2), the headers the proxy stamps or drops (section 3), the
canonical string or the verification rules (section 4), or an endpoint's
meaning.

A bump ships in one AgentRQ change that updates this document, both vector
files and the instance together. A receiver refuses a version it does not
know (section 4.2), and the sender logs and counts the refusal. So a bump
rolls out receivers first: once every instance and proxy accepts both
versions, the senders switch to the new one, and only then is the old one
dropped.

A proxy copies both vector files from a tagged AgentRQ release (or a commit)
and records which one. Its extractor and signer must pass every vector of
that copy.
