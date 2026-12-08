# Secrets

> Read before changing an account's secrets, the requests for one, or a hook input that names one.

- **A value leaves the server only into a hook's run.** No route, tool result,
  task message, log or telemetry event carries one; an agent learns a secret's
  name and nothing else. A request body is never logged here for that reason.
- **A secret request's link is its token, stored only as a SHA-256.** It is
  bound to the workspace's owner, single use (the `UPDATE … WHERE used_at IS
  NULL` decides between two answers) and expires with the agent's question.
  Anything else reads as not found, like an id that never existed.
- **A hook input names a secret; it never copies it.** `secret_refs` keeps the
  names in plain text so *Used by* opens nothing, and a delivery resolves them
  each time, so a rotation reaches every registration. A name that is gone
  fails the delivery with that reason rather than running the hook without it.
- **The agent's answer goes through the same `RespondToElicitation` as any
  question**, so it reaches only an agent waiting on this instance; the secret
  is saved either way, and the page says whether the agent was still waiting.
