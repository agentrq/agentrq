# Add-ons

> Read before changing `backend/addon`, `backend/addons/`, `frontend/addons/`
> or `frontend/src/addons.js`.

An **add-on** is a feature an admin turns on: its config block's `enabled`,
on `/admin/config`. Nothing is registered yet.

- **The registration API is public (`backend/addon`), never `internal/`.** Go
  refuses an import of `internal/` from another module, and an add-on may live
  in another repository. Its exported types name nothing from `internal/`;
  `Host.Core` is the one opaque door for an add-on in this repository.
- **An add-on registers itself from `init`**, so a server links exactly the
  add-ons it imports: `backend/addons` imports this repository's free ones,
  the commercial entry the commercial ones, and the untracked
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
  listed on the admin page. Refused: a block core, a service (`readElsewhere`)
  or the edition reads, which the add-on's `enabled` would write into, and
  `Defaults` that turn it on, which only an admin does.
- **The server says which are on** in `GET /auth/user`'s `addons`, and the app
  shows only those: a bundle may hold an add-on the server does not run.
- **Each add-on picks one licence for both its folders**: the dual line, or
  the commercial one. `copyright.mjs` fails a mix, and
  `TestNoAGPLFileImportsCommercialCode` fails an AGPL file importing a
  commercial package, which would link it into the open-source binary. So a
  commercial add-on is listed by the commercial edition (the frontend's
  `addOns` slot), never in the free lists. `--fix` gives a new file the line
  its add-on's other files carry.
