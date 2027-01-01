// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package acpv1

import "time"

// Every bound on one native connection. The durations and the per-session
// bounds are variables so that tests can shrink them; a connection copies them
// when it is created, so a shrink never races an older one.
const (
	maxFrameBytes     = 16 << 20 // one ACP message; larger closes with 1009
	maxConnsPerWS     = 4        // live connections per workspace on this instance
	maxConnsPerUser   = 16       // live connections per user on this instance
	updateQueueCap    = 4096     // notifications waiting to be applied, in order
	outboundQueueCap  = 1024     // frames waiting for the socket writer
	replayMaxFrames   = 1024     // unacknowledged frames kept for a resume
	replayMaxBytes    = 8 << 20  // the same, by size
	maxPendingCalls   = 256      // our requests waiting for an answer
	maxServedRequests = 64       // the agent's requests we are still answering
	ackEveryFrames    = 64       // acknowledge after this many frames at most

	// A recorded call's activity is streamed at most once a toolActivityEvery,
	// unless its content grew toolActivityGrowth bytes or toolActivityUpdates
	// updates came since; its end is streamed at once.
	toolActivityGrowth  = 256
	toolActivityUpdates = 10
	maxToolOutputBytes  = 16 << 10 // a call's output, as streamed
	maxToolDiffBytes    = 64 << 10 // a call's diff, as streamed
	maxToolLocations    = 50
)

// quickCarryOns is how many times a cut turn is handed back at once, before
// carryOnWaits apply.
const quickCarryOns = 5

// carryOnWaits are the times left between a cut turn's carry-ons after its
// quick ones, the last for every one after it, so a task that keeps cutting
// the agent off does not loop.
var carryOnWaits = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour}

// carryOnLook is how often a connection looks again at the turns still marked
// cut: a carry-on may have been refused by a database error, or a message
// that was to go on with the task may have ended with no turn.
var carryOnLook = time.Minute

var (
	closedLook            = 2 * time.Second  // how often a turn held for a closed account looks again
	askAfter              = 3 * time.Second  // what the person has queued goes before the question after an outage
	ackEvery              = time.Second      // acknowledge at least this often
	pingEvery             = 25 * time.Second // keeps proxies from closing an idle socket
	pongWait              = 60 * time.Second // a socket silent this long is dead
	writeWait             = 10 * time.Second // one frame's write deadline
	graceWindow           = 120 * time.Second
	initializeTimeout     = 60 * time.Second // then the bridge is asked to restart the agent
	idleSessionWait       = 5 * time.Minute
	callTimeout           = 60 * time.Second       // our requests other than session/prompt
	cancelSettleWait      = 5 * time.Second        // a cancelled turn's answer
	defaultPermissionWait = 30 * time.Minute       // unless the bridge's X-AgentRQ-Permission-Timeout says otherwise
	draftEvery            = 150 * time.Millisecond // one session's draft, at most this often
	toolActivityEvery     = 500 * time.Millisecond // see toolActivityGrowth
	releaseWait           = 10 * time.Second       // a released account's links' teardown
	turnOfferWait         = 5 * time.Second        // the bridge's word on its agent's running turn
	readWait              = 250 * time.Millisecond // before the first new try of a read that failed
	readMost              = 10 * time.Minute       // how long such a read is tried
	carryOnUnread         = 5 * time.Second        // carryOnLook, when the turns could not be read

	maxSessions      = 32        // ACP sessions per connection before LRU eviction
	maxReplyBytes    = 1 << 20   // one turn's answer, cut with a marker past it
	maxThoughtBytes  = 256 << 10 // one block of reasoning
	maxToolCallsKept = 512       // per session, unfinished calls only
	maxEarlyUpdates  = 256       // updates held for a session not yet registered
)
