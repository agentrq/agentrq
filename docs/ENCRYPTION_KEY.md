# Change the encryption key

`AGENTRQ_SECRETS_ENCRYPTION_KEY` encrypts what the server stores and must read
back: its settings and their earlier versions, the admin sign-in provider's
client secret, Slack and GitLab tokens, hook inputs and webhook signing
secrets. Do not just replace it: the server could no longer read any of them.

To change it, give the server both keys for a while and run `rekey`, which
encrypts everything again with the new one.

- `AGENTRQ_SECRETS_ENCRYPTION_KEY` is the key the server writes with.
- `AGENTRQ_SECRETS_ENCRYPTION_OTHER_KEY` is only read with. It is set only
  while the key changes, and is never stored in the database.

## Before you start

- Upgrade **every** instance and standby to a release that has `rekey`.
- Back up the database, and keep the old key with that backup.
- Make the new key: `openssl rand -hex 16` (32 characters).
- Find the old key: the value of `AGENTRQ_SECRETS_ENCRYPTION_KEY` (up to
  v0.28.2, `AGENTRQ_AUTH_WORKSPACE_TOKEN_KEY`). If the server never had one
  set, see the [release notes of v0.31.0](https://github.com/agentrq/agentrq/releases/tag/v0.31.0).
- With Docker Compose, check that your `docker-compose.yml` hands both keys to
  the server. One from an earlier release does not: under `environment`, add
  whichever of these two lines it lacks:

  ```yaml
  AGENTRQ_SECRETS_ENCRYPTION_KEY: ${AGENTRQ_SECRETS_ENCRYPTION_KEY:-}
  AGENTRQ_SECRETS_ENCRYPTION_OTHER_KEY: ${AGENTRQ_SECRETS_ENCRYPTION_OTHER_KEY:-}
  ```

## One server

1. In `.env`, set the new key and the old one, and remove
   `AGENTRQ_AUTH_WORKSPACE_TOKEN_KEY` if it is there:

   ```sh
   AGENTRQ_SECRETS_ENCRYPTION_KEY=<new key>
   AGENTRQ_SECRETS_ENCRYPTION_OTHER_KEY=<old key>
   ```

2. Restart: `docker compose up -d`. (With `docker run`, create the container
   again with the two variables.)
3. Encrypt everything again. The server keeps running. On SQLite its writes
   wait meanwhile, and fail after 5 seconds: this takes a second or two, but
   pick a quiet moment for a large database.

   ```sh
   docker exec agentrq /agentrq rekey
   ```

   Without Docker, run it with the server's own environment, from the folder
   the server runs in.

4. When it says that nothing is left under the other key, remove
   `AGENTRQ_SECRETS_ENCRYPTION_OTHER_KEY` and restart once more.
5. Check that the new key alone opens everything: this must show 0 under
   **Neither key**, or only what you left with `--skip-unreadable`. Until it
   does, put the other key back and keep it.

   ```sh
   docker exec agentrq /agentrq rekey --check
   ```

## Several instances, or a standby

No instance may write with a key another one can't read, so give them all the
new key first:

1. On every instance and standby, keep the old key as
   `AGENTRQ_SECRETS_ENCRYPTION_KEY`, add the new one as
   `AGENTRQ_SECRETS_ENCRYPTION_OTHER_KEY`, remove
   `AGENTRQ_AUTH_WORKSPACE_TOKEN_KEY` if it is there, and restart them all.
2. On every one of them, swap the two values and restart.
3. Only when all of them have restarted, run `rekey` **once**, on any instance.
4. Remove the old key from each, restart them, and check as in step 5 above.

A standby's database gets the change by replication, and it already has both
keys if it takes over.

## The command

```sh
/agentrq rekey                     # encrypt again with the new key
/agentrq rekey --check             # only count, write nothing
/agentrq rekey --skip-unreadable   # leave values neither key opens
```

It reads the database settings and both keys from the environment, as the
server does. It prints how many values each table has, never a value.

- It changes everything in **one transaction**. Stopped at any moment, it
  leaves every value as it was or every value changed. Both keys are set, so
  the server reads either; run it again.
- A value that neither key opens stops it, and nothing is changed. Give it the
  key that value was written with, or leave it as it is with
  `--skip-unreadable`.
- With add-ons, run it with the server that has them. It refuses to leave an
  add-on's values behind.

## If something goes wrong

Nothing is lost while you have both keys: never delete one before the check in
step 5.

| What you see | What to do |
|---|---|
| `rekey` was stopped, or its output is lost | Run it again. It changed everything or nothing |
| The server does not start and says `cannot decrypt it with auth.secretsEncryptionKey` | What is stored was encrypted with another key. If `AGENTRQ_SECRETS_ENCRYPTION_KEY` was changed by mistake, put the earlier value back, or empty it if there was none. After restoring a backup from before a change of the key, see [Backups](#backups). While changing the key, check both values, and that both reach the container (see [Before you start](#before-you-start)); to run as before, set the old key as `AGENTRQ_SECRETS_ENCRYPTION_KEY` and the new one as `AGENTRQ_SECRETS_ENCRYPTION_OTHER_KEY` |
| The server does not start and says `32 bytes, not` and a number | The key is not 32 characters long |
| The server does not start and says that `what this server has stored was encrypted with a key of its own` | Its key no longer reaches it. Set the key it has run with; with that key lost, set a new one and connect Slack and GitLab again |
| `an env var is set to different values under its new and old names` | Remove `AGENTRQ_AUTH_WORKSPACE_TOKEN_KEY` |
| `Nothing was under the other key` | It was done before, or the two keys are the wrong way round: the new one belongs in `AGENTRQ_SECRETS_ENCRYPTION_KEY` |
| `neither key opens the server's own settings` | One of the keys is wrong, or the command reads another database than the server |
| `neither key opens some values` | Nothing was changed. Those named were written with a third key, or are damaged, and the server can't read them now either. `--skip-unreadable` leaves them and changes the rest |
| Values were written under the other key while it ran | An instance still writes with the old key: finish swapping the keys on all of them, then run `rekey` again |
| It names an add-on | Nothing was changed. Run it with the release that has the add-on, or upgrade. If you are on the newest one, leave both keys set, with which the server runs as usual, and report the table and column it names |

## Going back

The stored format does not change. After `rekey`, an earlier release runs with
the new key as `AGENTRQ_SECRETS_ENCRYPTION_KEY`. It knows only one key, so
with both set and before `rekey`, finish the change first. To undo it, swap the
two keys and run `rekey` again. It encrypts only with a key of your own, never
with an example.

## Backups

A backup opens only with the key it was made under: keep the old key for as
long as you keep those backups. To restore one made before a change of the key,
keep the new key as `AGENTRQ_SECRETS_ENCRYPTION_KEY` and set the backup's key as
`AGENTRQ_SECRETS_ENCRYPTION_OTHER_KEY`, on every instance and standby. Remove
`AGENTRQ_AUTH_WORKSPACE_TOKEN_KEY` if it is there, and with Docker Compose check
that both keys reach the server (see [Before you start](#before-you-start)).
Start, run `rekey` once, then remove the backup's key everywhere, restart, and
check as in step 5 of [One server](#one-server).

A new key protects the copies of the database made from now on, not one that
someone already has. If that may be the case, also replace the secrets the
server stores, [the sign-in secrets](SETUP_PRODUCTION.md#replace-a-secret)
first.
