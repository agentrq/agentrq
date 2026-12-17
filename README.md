# Screenshots: the walk of regions and consent

Two regions (us, home; eu) and a server with no regions, set up from the
self-hosting guide in Docker behind nginx.

- `before/`: on main, the desktop app and the extension at the home region's
  address with no region (app.example.test): signed in, yet no session.
- `after/`:
  - `desk-bare-home-*`, `ext-bare-home-*-popup`: the same with #1941, where a
    sign-in there finishes there;
  - `auth-callbacks-*`: the admin Auth tab's callback URLs, two in the home
    region;
  - `google-*`, `nosignin-*`: no Google button without a Google client, and a
    server with no way to sign in (#1942).
- `walk/`: the rest of the walk: setup step 2, sign-up and sign-in, the
  consent picker, Settings Profile, the enroll command and links.
