# The machines tool

A machine is a computer running agentrqd; it is where a workspace's agent runs.

- `createEnrolmentCode` — Mint a one-time code for enrolling a new machine with agentrqd. Shown once and expires shortly — hand it to the human right away
- `list` — List the account's machines: enabled, online, agentrqd version, how many agents each runs, and `agents`: each one's workspace and state, as in `workspace.get`
- `launchAgent` — Start a workspace's agent (`claude-code` or `acp-gateway`, with an optional `model` and, for `claude-code`, `effort` and `autocompact` — 100k to 900k, default 400k; for `acp-gateway`, `acpVersion`, the ACP version it speaks, `"1"` when left out) on a machine from `machines.list`. It connects a few seconds later and picks up its tasks. Refused while the workspace already has one, has no working directory, or the machine is off, offline or too old
- `stopAgent` — Stop the agent a workspace is running on a machine, ending what it is in the middle of: ask the human before stopping one mid-task
- `restartAgent` — Stop a workspace's running agent and start it again on the same machine, as it was started. Use it rather than `stopAgent` then `launchAgent`: it takes no new place, so the license's and an add-on's limits on how many agents run do not refuse it (a machine's session limit set below what already runs does), and whatever else would refuse the start does so before anything is stopped. Ask the human before restarting one mid-task
