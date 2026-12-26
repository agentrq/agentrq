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
  v0.28.2, `AGENTRQ_AUTH_WORKSPACE_TOKEN_KEY`). A server that never had either
  set uses the value `secretsEncryptionKey` has in
  `backend/cmd/server/_config/base.yaml`.

## One server

1. In `.env`, set the new key and the old one, and remove
   `AGENTRQ_AUTH_WORKSPACE_TOKEN_KEY` if it is there:

   ```sh
   AGENTRQ_SECRETS_ENCRYPTION_KEY=<new key>
   AGENTRQ_SECRETS_ENCRYPTION_OTHER_KEY=<old key>
   ```

2. Restart: `docker compose up -d`. (With `docker run`, create the container
   again with the two variables.)
3. Encrypt everything again. The server keeps running:

   ```sh
   docker exec agentrq /agentrq rekey
   ```

4. When it says that nothing is left under the other key, remove
   `AGENTRQ_SECRETS_ENCRYPTION_OTHER_KEY` and restart once more.

## Several instances, or a standby

No instance may write with a key another one can't read, so give them all the
new key first:

1. On every instance and standby, keep the old key as
   `AGENTRQ_SECRETS_ENCRYPTION_KEY`, add the new one as
   `AGENTRQ_SECRETS_ENCRYPTION_OTHER_KEY`, and restart them all.
2. Then follow the four steps above on every one of them: swap the two values,
   restart, run `rekey` **once**, on any instance, and remove the old key from
   each.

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

## Going back

The stored format does not change. After `rekey`, an earlier release runs with
the new key as `AGENTRQ_SECRETS_ENCRYPTION_KEY`. It knows only one key, so
with both set and before `rekey`, finish the change first. To undo it, swap the
two keys and run `rekey` again. It does not go back to the built-in key or to a
guide's example: it never encrypts with those.

## Backups

A backup opens only with the key it was made under: keep the old key for as
long as you keep those backups. To restore one, set that key as
`AGENTRQ_SECRETS_ENCRYPTION_OTHER_KEY`, start the server and run `rekey`.

A new key protects the copies of the database made from now on, not one that
someone already has. If that may be the case, also replace the secrets the
server stores, [the sign-in secrets](SETUP_PRODUCTION.md#replace-a-secret)
first.
