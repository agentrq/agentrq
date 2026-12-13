# Add-ons

> Read before changing `backend/addon`, `backend/addons/`, `frontend/addons/`
> or `frontend/src/addons.js`.

An **add-on** is a feature an admin turns on: its config block's `enabled`,
on `/admin/config`. Nothing is registered yet.

- **The registration API is public (`backend/addon`), never `internal/`.** Go
  refuses an import of `internal/` from another module, and an add-on may live
  in another repository. Its exported types name nothing from `internal/`.
- **An add-on registers itself from `init`**, so a server links exactly the
  add-ons it imports: `backend/addons` imports this repository's, and the
  untracked
  `backend/cmd/server/addons_external.go` another repository's. The frontend
  mirrors it: `frontend/addons/index.js`, and the untracked
  `frontend/addons/external.js`, found by `import.meta.glob` so its absence is
  no error and no vite alias is needed (the desktop build has none).
- **Its tables are migrated whether it is on or not**, so turning it on needs
  no migration, and are named `addon_<name>_<plural>`: `Register` refuses any
  other, at start.
- **Build runs only when it is on**, at start: the config is read once, so
  turning one on or off takes a restart, like any other block. **Start runs
  last in `New`**: an earlier failure would leave its work running unstopped.
- **Its routes are added after every core route.** Fiber matches in order, so
  an add-on's path or `Use` registered earlier takes a core route over.
- **Its block is seeded from its `Defaults` under the config**
  (`config.Defaults`), so yaml and the stored row still win, and the block is
  listed on the admin page. Refused: a block core or a service
  (`serviceBlocks`) reads, which the add-on's `enabled` would write into, and
  `Defaults` that turn it on, which only an admin does.
- **`checkAddOns` runs at start as well as on every save.** A stored config
  was never checked against an add-on linked after it was saved.
- **Build the server package, never `main.go` alone** (`go build ./cmd/server`):
  the files beside it register the add-ons.
- **An add-on's route checks a workspace id with `Host.CanOpenWorkspace`**,
  core's own check. The signed-in middleware says only who the user is.
- **The server says which are on** in `GET /auth/user`'s `addons`, and the app
  shows only those: a bundle may hold an add-on the server does not run.
- **`Host.Events` is the CRUD bus under public names, never the bus itself.**
  `addOnEvents` maps actions to `addon.EventTypes()`, and a test fails when
  the two differ; a name, once listed, keeps its meaning, since an add-on may
  store it. The bus's reader never queries: the Pano lookup runs after the
  buffer, or a slow database drops other readers' events.
- **An add-on's telemetry is one `addon` action**, its label from the
  add-on's `Telemetry` list, primed at start; another counts as `unknown`.
- **`LicenseURL` must be https**: the admin page puts it in an `href`. So
  does a `mailto:` of `LicenseEmail` and `LicenseSubject`, which is why the
  email must be a bare address and the subject one line.
