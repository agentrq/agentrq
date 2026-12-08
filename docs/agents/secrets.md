# Secrets

> Read before changing an account's secrets, the requests for one, or a hook input that names one.

- **A value leaves the server only into a hook's run.** No route, tool result,
  task message, log or telemetry event carries one; an agent learns a secret's
  name and nothing else. A request body is never logged here for that reason.
- **A value is sealed with its owner and name as AES-GCM additional data**,
  so a sealed value copied to another row does not open.
- **A secret request's link is its token; the table keeps only its SHA-256.**
  The link itself sits in the task's message, seen by whoever sees the task,
  so the binding to the workspace's owner is what guards it: never relax it.
  Single use: the claim and the save are one transaction. It expires with the
  agent's question, and anything else reads as not found.
- **A hook input names a secret; it never copies it.** `secret_refs` keeps the
  names in plain text so *Used by* opens nothing, and a delivery resolves them
  each time, so a rotation reaches every registration. A name that is gone
  fails the delivery with that reason rather than running the hook without it.
- **Only the secure page accepts a secret's question**
  (`RespondToSecretElicitation`, which sends the question's own name). From
  the task it can be declined or cancelled, with no content; otherwise the
  agent could hear "accept" with no secret saved. It reaches only an agent
  waiting on this instance; the secret is saved either way.
