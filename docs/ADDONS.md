# Add-ons

An add-on is a feature that plugs into AgentRQ: its own tables, config, REST
routes, background work and screens. An admin turns it on from the admin
config page (its block's `enabled`), and the server starts it at the next
start. A server links only the add-ons it was built with.

## Writing one

The server side registers itself through the public `addon` package:

```go
package notes

import "github.com/agentrq/agentrq/backend/addon"

type Note struct {
	ID   int64 `gorm:"primaryKey"`
	Text string
}

func (Note) TableName() string { return "addon_notes_notes" }

func init() {
	addon.Register(addon.AddOn{
		Name:     "notes",
		Block:    "notes",
		Defaults: []byte("enabled: false\nmaxPerWorkspace: 100\n"),
		Models:   []any{&Note{}},
		Build: func(h addon.Host) (addon.Parts, error) {
			return addon.Parts{Routes: routes(h)}, nil
		},
	})
}
```

- `Name` is lower case letters and digits. Every table is
  `addon_<name>_<plural>`; the server refuses to start otherwise.
- `Block` is the add-on's config block, seeded from `Defaults` and listed on
  the admin config page. It may not be a block the server already reads, and
  `Defaults` may not set `enabled: true`: only an admin turns an add-on on. `Check` may refuse a config, so an admin cannot save
  one that would stop the next start.
- `Defaults` may hold `${VAR:default}` placeholders, filled in from the
  environment as in the server's own yaml. The admin config page shows every
  field in clear except one whose name contains `secret`, `password`,
  `token`, `privateKey` or `apiKey`: name a secret field that way.
- `Build` runs only when the add-on is on. `Parts` adds routes under the
  signed-in `/api/v1`, after the server's own, so a path the server already
  serves stays the server's; and work started and stopped with the server.
- `Host` gives:
  - `Config`, `DB`, `NextID` (ids unique across instances) and `Origin`, the
    web app's.
  - `Events`, the server's events under their public names (`task.created`,
    `message.created`, …; `addon.EventTypes()` lists them), each with its
    workspace, a fork's own. Read the channel without pause: an event the
    add-on is too slow to take is dropped.
  - `Snapshot`, the resource an event is about, as the REST API returns it,
    without secrets, a task's conversation or a Pano doc's markdown.
  - `Workspace`, any workspace's owner, name and fork parent.
  - `Email`, a plain text email to an account, when the server sends email.
  - `Seal` and `Open`, for a secret the add-on must read back: the key stays
    in the server.
  - `HTTPClient`, for URLs an account chose: it never reaches the server's own
    machine (loopback or its own addresses) or link-local, nor a private
    network unless allowed, and follows no redirect. Make one and reuse it.
  - `DataDir`, a folder of the add-on's own that outlives a restart.
  - `Count`, one of the add-on's `Telemetry` actions, counted as the server's
    `addon` action under `<name>.<action>`.
- `License` and `LicenseURL` name the add-on's license when it is not the
  server's: the admin config page warns of it on the add-on's block.
  `LicenseEmail`, a bare address, and `LicenseSubject` say whom to ask for
  another license, and the warning offers them as a mail link; an add-on
  that names a license must name its email too.
- A route that takes a workspace id checks it first:
  `h.CanOpenWorkspace(ctx, h.UserID(c), id)` makes the server's own check
  (owned, shared with the user's team, or a fork of either), and a route
  answers its error as not found.

The web app side is an object, `{ name, workspaceSettingsTabs }`, with each
tab `{ id, label, icon, component }`; the component is given `workspaceId`
and `isFork`. The app shows an add-on only when the server has it on.

## In this repository

Server code goes in `backend/addons/<name>`, imported from
`backend/addons/addons.go`; web app code in `frontend/addons/<name>`, listed
in `frontend/addons/index.js`.

## From another repository

Build AgentRQ with your add-on imported:

1. `backend/cmd/server/addons_external.go`, which git ignores:

   ```go
   package main

   import _ "example.com/agentrq-notes/backend"
   ```

   then `cd backend && go get example.com/agentrq-notes/backend`.

2. `frontend/addons/external.js`, also ignored:

   ```js
   import notes from '@example/agentrq-notes'
   export default [notes]
   ```

   then `npm install @example/agentrq-notes` in `frontend/`. Tailwind scans
   `frontend/addons`, not `node_modules`: a package with its own classes adds
   `@source` for itself to `frontend/src/style.css` in your build.

3. Build as usual. Each add-on's files stay under their own license, which
   the admin config page names on its block; AgentRQ's stay under AgentRQ's.
