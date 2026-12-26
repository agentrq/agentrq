# Built-in hooks

An AgentRQ hook turns a request from an outside service, such as a failed CI run on GitHub, into the account's events. It is a WebAssembly program the server runs in a sandbox: no files, no network, no environment, 32 MiB of memory and 250 ms of CPU time per request.

- `generic/` checks a shared token in a header and passes the body through as the event's payload.
- `github/` checks `X-Hub-Signature-256` and writes `ci.failed`, `ci.succeeded`, `pr.opened`, `pr.review_requested`, `pr.labeled`, `issue.opened`, `release.published`, `push` and `dependabot.alert` events.
- `jira/` takes a Jira Cloud admin webhook (it checks `X-Hub-Signature`) or an Automation rule's Send web request (it checks `Authorization: Bearer`), and writes `jira.issue.sent`, `jira.issue.created`, `jira.issue.updated`, `jira.issue.deleted`, `jira.comment.created` and `jira.comment.updated` events. Each registration names the Jira account ids it takes, as assignees and as who acted, and those it ignores, and may narrow by project, label, changed field and comment keyword, and name the Jira site its issue links point to.
- `linear/` takes a Linear webhook (it checks `Linear-Signature`) and writes `linear.issue.created`, `linear.issue.updated`, `linear.issue.deleted`, `linear.comment.created` and `linear.comment.updated` events. Each registration names the Linear user ids it takes, as assignees and as who acted, and those it ignores, and may narrow by team, label, changed field and comment keyword.
- `sentry/` takes a Sentry integration's webhooks (it checks `Sentry-Hook-Signature`) and writes `issue.created`, `issue.unresolved`, `issue.assigned`, `issue.resolved`, `issue.archived`, `error.created`, `alert.triggered`, `metric_alert.critical`, `metric_alert.warning`, `metric_alert.resolved` and `comment.created` events, optionally only for the project slugs it lists.
- `sdk/` is the contract for hooks written in Go.

`make wasm-hooks` builds them into `wasm-hooks/dist/`. Each release also ships them as `agentrq-hook-<name>_<version>.wasm`, for the root user to register.

## Writing one

A hook is a WASI preview1 command, in any language that targets `wasip1`.

- Run with `manifest`, it prints its manifest as JSON: name, version, inputs and events. It must declare at least one required secret input, and check it.
- Run with `handle`, it reads `{registrationId, request, inputs, now}` on stdin and prints `{accept, reason, events}`. Each event has a `name` the manifest declares, and optionally a `dedupKey` (at most 255 bytes; make it from the signed body, with `sdk.DedupKey`, not from a header the signature does not cover), a `subject` (one line of at most 76 characters that a trigger's title takes through `{{EVENT_SUBJECT}}`; `sdk.Subject` makes one), a `payload` (a string, or any JSON value) and a `faq`.

In Go:

```go
func main() {
	sdk.Main(manifest, func(in sdk.In) sdk.Result {
		if !sdk.Equal(in.String("token"), in.Request.Header("X-Token")) {
			return sdk.Reject("wrong token")
		}
		return sdk.Accept(sdk.Out{Name: "deploy.done", Payload: string(in.Request.Body)})
	})
}
```

Build it with `GOOS=wasip1 GOARCH=wasm go build -o hook.wasm .`.

Licensed under the Apache License 2.0; see `LICENSE`.
