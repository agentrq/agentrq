# The admins, and their sign-in

> Read before changing `/auth/admin`, `/admin/v1/admins`, `/admin/v1/oidc` or
> what an admin may do.

- **Two roles.** The superadmin (`sys_superadmin`) signs in with the root access
  token, has the id 1 (`00000000001`) and no row. An admin (`sys_admin`) is a row
  of `_app_admins` and signs in with OIDC. The role is worked out from the id, never stored.
- **Only the superadmin adds or deletes admins, or changes the provider**
  (`superAdminOnly`). The provider counts because whoever picks it can sign in
  as any email on the list; that is also why it has a table of its own rather
  than a block of `/admin/config`, which every admin may save.
- **Signing in at the provider is not enough**: the email it has verified must
  be an active row's. Entra ID sends no `email_verified`, so it is refused;
  trusting it anyway would let a tenant user take an admin's address. Emails are ASCII and in lower case, as some letters
  outside ASCII turn into ASCII ones in lower case and would match another's.
- **An admin is looked up at every request**, so deleting one ends its open
  sessions. Never trust the token alone. The same lookup matches `sign_in_id`,
  new whenever the provider is turned on or off or replaced: a session ends
  with the provider that opened it.
- **A stored client secret is never kept for another issuer or client ID**, or
  the old provider's would be sent to the new one.
- **No root token, no admin sign-in at all**: it signs the sessions. One this
  repository ever showed counts as none (`security.UsableRootToken`), or anyone
  could sign an admin's cookie. `api.New` drops it, so check for an empty
  `h.rootToken`; a new example value goes in that list, or better, is not made.
- **Root sign-in (`rootLogin`) takes the same token, so it has the admin
  sign-in's limit on tries**, on a count of its own: with one count, signing in
  as root would lock the admin pages for ten minutes. Counts are in memory, one
  per instance. Only root sign-in gives the right token's try back. Both
  count an IPv6 client by its /64, and refuse another site's post before
  counting it (`fromAnotherSite`), or its page locks its visitor out. Never
  go by the Host alone: a proxy may change it, and an admin would be refused.
- **A row is never removed.** Deleting one sets `deleted_at`, once, and makes
  the email `<base62 id>@deleted`, which keeps no part of the address (GDPR,
  CCPA) and frees it; the audit log's ids keep naming a row.
- **The provider takes effect at once**, on every instance: it is read from
  the database at each sign-in, not at start as the users' providers are.
