// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clustermembers

// membersLockKey is the advisory lock the publisher holds, "agentrqm" in
// ASCII. Like the migration lock's, it must never change.
const membersLockKey int64 = 0x6167656e7472716d

// MigrationLockKey is the server's migration lock, "agentrq" in ASCII,
// which the tables are created under: two instances creating one table at
// once can fail. It is written into sqlMembersSchemaLock, whose text is
// constant; app's tests pin it to the lock its migrations take.
const MigrationLockKey int64 = 0x6167656e747271

// The membership statements. Constant text; every value is a parameter.
const (
	sqlMembersInstancesTable = `CREATE UNLOGGED TABLE IF NOT EXISTS cluster_instances (
	instance_id text PRIMARY KEY,
	upstream_addr text NOT NULL,
	internal_addr text NOT NULL,
	started_at timestamptz NOT NULL,
	last_seen timestamptz NOT NULL,
	draining boolean NOT NULL DEFAULT false
)`
	// Logged, unlike the beats: a crash must never number a list again.
	sqlMembersListsTable = `CREATE TABLE IF NOT EXISTS cluster_member_lists (
	epoch bigint PRIMARY KEY,
	members jsonb NOT NULL,
	effective_at timestamptz NOT NULL,
	published_at timestamptz NOT NULL
)`
	// The lock's session needs idle_session_timeout, from Postgres 14.
	sqlMembersServerVersion = `SELECT current_setting('server_version_num')::int`
	// The migration lock, MigrationLockKey, for the transaction.
	sqlMembersSchemaLock = `SELECT pg_advisory_xact_lock(27416758083416689)`
	// $5 is true on this process's first beat, which restarts started_at.
	// The row is taken only when it is this instance's own (the same
	// addresses) or stale ($6, the live window): a beat under the id of
	// another live instance changes no row, in one atomic statement.
	sqlMembersBeat = `INSERT INTO cluster_instances (instance_id, upstream_addr, internal_addr, started_at, last_seen, draining)
VALUES ($1, $2, $3, now(), now(), $4)
ON CONFLICT (instance_id) DO UPDATE SET
	upstream_addr = EXCLUDED.upstream_addr,
	internal_addr = EXCLUDED.internal_addr,
	started_at = CASE WHEN $5::boolean THEN EXCLUDED.started_at ELSE cluster_instances.started_at END,
	last_seen = EXCLUDED.last_seen,
	draining = EXCLUDED.draining
WHERE (cluster_instances.upstream_addr = EXCLUDED.upstream_addr AND cluster_instances.internal_addr = EXCLUDED.internal_addr)
	OR cluster_instances.last_seen < now() - make_interval(secs => $6)
RETURNING started_at, last_seen`
	sqlMembersView = `WITH clock AS (SELECT now() AS t),
cur AS (SELECT l.epoch, l.members, l.effective_at FROM cluster_member_lists l, clock WHERE l.effective_at <= clock.t ORDER BY l.epoch DESC LIMIT 1),
nxt AS (SELECT l.epoch, l.members, l.effective_at FROM cluster_member_lists l, clock WHERE l.effective_at > clock.t ORDER BY l.epoch LIMIT 1)
SELECT clock.t, cur.epoch, cur.members, cur.effective_at, nxt.epoch, nxt.members, nxt.effective_at
FROM clock LEFT JOIN cur ON true LEFT JOIN nxt ON true`
	// The lock, and only with it the timeouts that end its session, and so
	// the lock, once the holder goes quiet: idle, idle in a transaction, or
	// not acknowledging what the server sends. A session that does not get
	// the lock is left as it was, and goes back to the pool.
	sqlMembersTryLock = `SELECT CASE WHEN pg_try_advisory_lock($1) THEN
	set_config('idle_session_timeout', $2, false) IS NOT NULL AND
	set_config('idle_in_transaction_session_timeout', $2, false) IS NOT NULL AND
	set_config('tcp_user_timeout', $2, false) IS NOT NULL
ELSE false END`
	sqlMembersNewest = `SELECT members, effective_at > now() FROM cluster_member_lists ORDER BY epoch DESC LIMIT 1`
	sqlMembersLive   = `SELECT instance_id, upstream_addr, internal_addr FROM cluster_instances
WHERE NOT draining AND last_seen >= now() - make_interval(secs => $1) ORDER BY instance_id`
	// Every instance that beat within the live window ($1), draining or
	// not, and the database's clock: one row even when none did.
	sqlMembersInstances = `SELECT now(), COALESCE(jsonb_agg(jsonb_build_object(
	'id', instance_id, 'upstreamAddr', upstream_addr, 'startedAt', started_at, 'lastSeen', last_seen, 'draining', draining
) ORDER BY instance_id), '[]'::jsonb)
FROM cluster_instances WHERE last_seen >= now() - make_interval(secs => $1)`
	sqlMembersPublish = `INSERT INTO cluster_member_lists (epoch, members, effective_at, published_at)
SELECT COALESCE(max(epoch), 0) + 1, $1::jsonb, now() + make_interval(secs => $2), now() FROM cluster_member_lists
RETURNING epoch, effective_at`
	sqlMembersDeleteStale = `DELETE FROM cluster_instances WHERE last_seen < now() - make_interval(secs => $1)`
	sqlMembersDeleteOld   = `DELETE FROM cluster_member_lists
WHERE epoch < (SELECT max(epoch) FROM cluster_member_lists WHERE effective_at <= now())`
)
