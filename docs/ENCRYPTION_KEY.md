# Change the encryption key

`AGENTRQ_SECRETS_ENCRYPTION_KEY` encrypts what the server stores and must read
back: its settings and their earlier versions, the admin sign-in provider's
client secret, Slack and GitLab tokens, hook inputs and webhook signing
secrets. Do not just replace it: the server could no longer read any of them.

To change it, give the server both keys for a while, in that one variable with
a comma between them, and run `rekey`, which encrypts everything again with the
new one. The server writes with the first key and reads with either.

Each key is exactly 32 bytes long, with nothing but the comma between them: no
space, and no quotes around each. The server refuses to start on anything else.

## Before you start

- Back up the database, and keep the old key with that backup.
- Make the new key: `openssl rand -hex 16` (32 characters).
- Find the old key: the value of `AGENTRQ_SECRETS_ENCRYPTION_KEY`. If the
  server never had one set, see the
  [release notes of v0.31.0](https://github.com/agentrq/agentrq/releases/tag/v0.31.0).

## One server

1. In `.env`, put the new key first and the old one after a comma:

   ```sh
   AGENTRQ_SECRETS_ENCRYPTION_KEY=<new key>,<old key>
   ```

2. Restart: `docker compose up -d`. (With `docker run`, create the container
   again with the new value.)
3. Encrypt everything again. The server keeps running. On SQLite its writes
   wait meanwhile, and fail after 5 seconds: this takes a second or two, but
   pick a quiet moment for a large database.

   ```sh
   docker exec agentrq /agentrq rekey
   ```

   Without Docker, run it with the server's own environment, from the folder
   the server runs in.

4. When it says that nothing is left under the old key, remove the old key and
   the comma, and restart once more:

   ```sh
   AGENTRQ_SECRETS_ENCRYPTION_KEY=<new key>
   ```

5. Check that the new key alone opens everything: this must show 0 under
   **Neither key**, or only what you left with `--skip-unreadable`. Until it
   does, put the comma and the old key back and keep them.

   ```sh
   docker exec agentrq /agentrq rekey --check
   ```

## Several instances, or a standby

No instance may write with a key another one can't read, so let them all read
the new key first. Finish each step on every instance and standby before the
next:

1. Set `<old key>,<new key>` and restart them all. They still write with the
   old key.
2. Set `<new key>,<old key>` and restart them all.
3. Only when all of them have restarted, run `rekey` **once**, on any instance.
4. Set `<new key>` alone, restart them all, and check as in step 5 above.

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
| The server does not start and says `must be one key of exactly 32 bytes` | The value is neither one key of 32 bytes nor two with only a comma between them. Look for a space, or a key cut short |
| The server does not start and says `cannot decrypt it with auth.secretsEncryptionKey` | What is stored was encrypted with another key. If the key was changed by mistake, put the earlier value back, or empty it if there was none. After restoring a backup from before a change of the key, see [Backups](#backups). While changing the key, check both keys, and that they reach the container |
| The server does not start and says that `what this server has stored was encrypted with a key of its own` | Its key no longer reaches it. Set the key it has run with; with that key lost, set a new one and connect Slack and GitLab again |
| `Nothing was under the old key` | It was done before, or the two keys are the wrong way round: the new one comes first |
| `neither key opens the server's own settings` | One of the keys is wrong, or the command reads another database than the server |
| `neither key opens some values` | Nothing was changed. Those named were written with a third key, or are damaged, and the server can't read them now either. `--skip-unreadable` leaves them and changes the rest |
| Values were written under the other key while it ran | An instance still writes with the old key: put the new key first on all of them, then run `rekey` again |
| It names an add-on | Nothing was changed. Run it with the release that has the add-on, or upgrade. If you are on the newest one, leave both keys set, with which the server runs as usual, and report the table and column it names |

## Going back

To undo the change, swap the two keys and run `rekey` again. It encrypts only
with a key of your own, never with an example.

## Backups

A backup opens only with the key it was made under: keep the old key for as
long as you keep those backups. To restore one made before a change of the key,
set `<new key>,<the backup's key>` on every instance and standby. Start, run
`rekey` once, then remove the comma and the backup's key everywhere, restart,
and check as in step 5 of [One server](#one-server).

A new key protects the copies of the database made from now on, not one that
someone already has. If that may be the case, also replace the secrets the
server stores, [the sign-in secrets](SETUP_PRODUCTION.md#replace-a-secret)
first.
