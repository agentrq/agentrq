# AgentRQ Desktop

AgentRQ has a native desktop app for macOS, Windows and Linux. It has the same
workspaces, tasks and settings as the web app, and adds what a browser tab cannot
do: notifications that arrive while the window is in the background, a menu-bar
item, links that open the app at the right place, and updates from inside the app.

It is a **client**. Your AgentRQ server keeps running wherever you run it —
localhost, a machine on your network, or a hosted instance — and the app
connects to it.

Since v1.2.0 it is written in Rust and draws its own interface with
[GPUI](https://gpui.rs). Only attachment previews and the
[side panel](#what-the-desktop-adds) browser show web content, in the webview your
operating system already has. Coming from an earlier version? See
[Upgrading from a version before 1.2.0](#upgrading-from-a-version-before-120).

It is built in [agentrq/agentrq-desktop](https://github.com/agentrq/agentrq-desktop).

---

## Installing

### macOS and Linux: one command

```sh
curl -fsSL https://agentrq.com/install.sh | sh
```

That is also how you update — run the same command again and it replaces the
app in place. It installs the latest release of
[agentrq/agentrq-desktop](https://github.com/agentrq/agentrq-desktop/releases/latest):
it works out which build matches your machine, checks the download against the
SHA-256 GitHub records for it, and installs **AgentRQ** to `/Applications`
(or `~/Applications` if that is locked down) on macOS, or
`~/.local/bin/agentrq-tauri` plus a launcher entry on Linux. The command keeps
its old name, and so does the link scheme, so that what you set up with them
goes on working.

On macOS it does one more thing worth knowing about: it clears the quarantine
flag, so the ["developer cannot be verified" dialog](#the-first-launch-security-warning)
never appears. Installing this way skips that problem entirely.

Options go after a `--`:

| Option | Effect |
|---|---|
| `--quit` | Quit a running AgentRQ instead of refusing to overwrite it |
| `--version v0.19.4` | Install a specific release rather than the newest |
| `--dir <path>` | Install somewhere other than the default |
| `--force` | Reinstall even if that version is already installed |

```sh
curl -fsSL https://agentrq.com/install.sh | sh -s -- --quit
```

### Windows: one command

In PowerShell:

```powershell
irm https://agentrq.com/install.ps1 | iex
```

Run it again to update. It picks the setup program from the latest
release of agentrq/agentrq-desktop, checks it against the SHA-256 GitHub records
for it, and runs it silently. It installs for your user only, so it needs no
administrator rights.

Piped into `iex` it cannot take flags, so its options are environment
variables, set first:

| Variable | Effect |
|---|---|
| `$env:AGENTRQ_QUIT = '1'` | Close a running AgentRQ instead of refusing to install over it |
| `$env:AGENTRQ_VERSION = 'v0.19.4'` | Install a specific release rather than the newest |
| `$env:AGENTRQ_FORCE = '1'` | Reinstall even if that version is already installed |

```powershell
$env:AGENTRQ_QUIT = '1'; irm https://agentrq.com/install.ps1 | iex
```

### Downloading by hand

Take the build for your machine from the
[latest release](https://github.com/agentrq/agentrq-desktop/releases/latest) of
agentrq/agentrq-desktop.

| Platform | File ending in | Notes |
|---|---|---|
| macOS (Apple silicon) | `-arm64.dmg` | |
| macOS (Intel) | `-x64.dmg` | |
| Windows | `-x64.exe` | x64; Windows on Arm runs it under emulation |
| Linux (AppImage) | `-x64.AppImage` or `-arm64.AppImage` | `chmod +x` then run; needs FUSE 2 (`libfuse2t64` on Ubuntu 24.04 and later, `libfuse2` before) |
| Linux (Debian/Ubuntu) | `-x64.deb` or `-arm64.deb` | `sudo apt install ./<file>.deb` |

On Linux the app needs Vulkan or OpenGL, and an X11 display: on Wayland, that is
XWayland.

### The first-launch security warning

The macOS build is not notarized by Apple and the Windows one is not signed, and
your operating system will say so on a **hand-downloaded** build. (The install
command above avoids this on macOS.) It is worth knowing exactly what the
warning means rather than clicking through blind:

- **macOS**: "AgentRQ cannot be opened because the developer cannot be
  verified." On macOS 14 and earlier, right-click the app → **Open** →
  **Open**. On macOS 15 and later Apple removed that shortcut: try to open the
  app, then go to **System Settings → Privacy & Security**, find the message
  about AgentRQ near the bottom, and click **Open Anyway**. Once, either way.
- **Windows**: SmartScreen shows "Windows protected your PC." **More info** →
  **Run anyway**.
- **Linux**: no warning.

Updates are unaffected: the app checks each one against its own signing key,
not the operating system's. See [Auto-update](#auto-update).

---

## Connecting to a server

On first launch the app asks for your AgentRQ server URL, defaulting to the
hosted instance at `https://app.agentrq.com`. If you run your own server, put
its address in instead -- `http://localhost:3000` for one on this machine.
On a server with [regions](SETUP_PRODUCTION.md#regions-optional), use the
address of the region your account is in, such as `https://eu.app.example.com`;
the home region also signs you in at the address with no region, such as
`https://app.example.com`. The sign-in page shows the region; **Change** moves
the app to another region's address.

The address is checked before it is saved, so a typo is caught immediately
instead of turning into a mysterious failure to sign in later. Then you sign in
the way you would in a browser: root token, Google, or GitHub. Google and GitHub
open in the side panel.

To point at a different server afterwards, use **Switch Server** in the
application menu (macOS: `AgentRQ` menu; Windows and Linux: `File`).
**Log Out** clears the session without forgetting the server.

The app keeps its servers, sessions and local settings in its data directory:

| Platform | Location |
|---|---|
| macOS | `~/Library/Application Support/agentrq-native/` |
| Windows | `%LOCALAPPDATA%\agentrq-native\` |
| Linux | `~/.local/share/agentrq-native/` |

---

## What the desktop adds

**Notifications.** Native notifications when an agent creates a task, changes a
task's status, or replies. Clicking one opens the app at that task. The unread
count appears on the Dock icon on macOS, and a dot on the tray icon everywhere.
Mute them per workspace in **Workspace Settings → Notifications → Desktop
Alerts**. That choice stays on this computer.

Notifications only fire for things *agents* do — you are not told about your own
clicks.

**Tray / menu-bar item.** Unread count, your most recently active workspaces, and
a shortcut to create a task.

**Global shortcut.** `Cmd/Ctrl+Shift+N` creates a task from anywhere, even when
the app is not focused.

**Deep links.** `agentrq://` URLs open the app at a specific place:

```
agentrq://workspaces/<workspaceId>
agentrq://workspaces/<workspaceId>/tasks/<taskId>
agentrq://events
agentrq://workflows
```

Useful in a Slack message, a calendar invite, or a script. Older links, which start
with `agentrq-tauri://`, keep working.

**Links to AgentRQ.** A full link to a page of your own server, such as a task,
a Pano doc or a project, opens that page in the app.

**Web links.** Any other web link in a task or a message — a URL an agent put there —
opens in the side panel, next to the task it came from. Hold `Cmd` (macOS) or
`Ctrl` while clicking to open it in your own browser instead, where your
extensions, bookmarks and signed-in tabs already are; the links the app itself
draws, like the docs, always go there.

**Side panel.** A browser beside the app, on the right of the window, so a page
can sit next to the task it belongs to. Open and close it with
`Cmd/Ctrl+\` (**View → Side Panel**), the panel button in a task's header, or — on
macOS — the one in the title bar. It has back, forward, reload, an address field, **Open in
browser** and **Expand**, which gives it the whole window beside the sidebar
until you collapse it again. `Cmd/Ctrl+F` finds text in its page: `Enter` and
`Shift+Enter` step through the matches, `Esc` closes the find bar.

Opened, it takes all the room except a phone's width for the page beside it,
and a task there is shown the way it is on a phone. Drag the panel's left edge
to share the window differently; double-click the edge to go back.

When a page in the panel asks to use your camera or microphone — and, except on
macOS, your location, notifications or the like — a bar under its toolbar names
the site and asks: **Allow** or **Block**. Your answer is remembered for that site, so it does not
ask again; the shield button in the toolbar lists every site's answers and
removes any of them, after which that site asks again. Unanswered, a question is
a Block after a minute, or as soon as you leave the page. Anything newer than
this list is blocked without asking.

The panel keeps its own cookies, one set per profile, separate from the app's:
a site you sign in to there never sees your AgentRQ session. Its width, whether
it is open or expanded, the last page it showed and every site's permissions are
remembered on this computer only — nothing about the panel is sent to the server
or synced to another machine. Removing a profile clears its panel's cookies too.

**Local file links.** A `file:///…` link in a task or a message is clickable
here: it shows the file in Finder or your file manager. AgentRQ never opens or
runs a file because a message linked to it.

In the browser the same link cannot be opened at all — no web page may reach
your filesystem — so clicking it copies the path to your clipboard instead.

**Copying a link.** Every link in a task or a message has a small copy button
beside it, in both the desktop app and the browser. It puts the link's target on
your clipboard: the plain filesystem path for a local file, the URL for anything
else.

**Window state.** Position and size are remembered between launches — and
checked against the displays you currently have, so the window never reopens on
a monitor you have unplugged.

**Theme.** Follows your AgentRQ theme setting. Set to follow the system, it
changes with your operating system.

**Printing.** **File → Print…** prints the visible window as one image. On macOS
it opens the system's print panel; on Windows and Linux it asks, then prints to
your default printer. On Linux this needs the `lp` command, from `cups-client`.

---

## Auto-update

The app checks for updates when it starts and every fifteen minutes after that.
When there is one, a banner offers it: **Update now** downloads it, checks its
signature, installs it and restarts the app. Nothing is downloaded before you
choose that. Close the banner with the ✕ and it does not ask about that version
again until you restart the app.

**Check for Updates…** in the application menu (Windows and Linux: **File**) asks
immediately and tells you what it found. A background check that finds nothing
stays silent.

The `.deb` package does not update itself: install the newer `.deb` the same way.
Running the [install command](#installing) again updates every other install too.

---

## Upgrading from a version before 1.2.0

The app was rewritten for 1.2.0. Quit every running copy first. Installing it,
or taking the update your app offers, replaces the old app and brings over your
profiles with their servers, and the window's size and position. It does **not**
bring over the rest of what was kept on your computer, so once, after the upgrade:

- **Sign in again in each profile.**
- **Set your local preferences again**: muted workspaces and what you allowed
  sites in the side panel.
- **Send or copy unfinished drafts before you upgrade.** They stay behind.

Your tasks, workspaces and account settings are on the server and come back when
you sign in.

**Extensions are no longer supported in the app.** What one set up on your server
stays there and keeps running; see
[Troubleshooting](#troubleshooting).

The old version's data stays where it was, in a folder named
`com.agentrq.desktop.tauri` under `~/Library/Application Support/`, `%APPDATA%\` or
`~/.local/share/`. Going back to an older version with `--version` uses it again,
but that version updates itself to the newest one when you quit it.

---

## Troubleshooting

**"Could not reach the server" on the connection screen.**
The server is not answering at that address. Check it is running and that the
port is right — the default is 3000. If the server is on another machine,
confirm nothing is filtering the port between you and it. If you are running the
server behind a reverse proxy on a sub-path, include the path
(`https://example.com/agentrq`).

**"That URL is not an AgentRQ server."**
Something answered, but it was not AgentRQ. Usually a proxy, a login portal, or
the wrong port on the right host.

**A self-signed HTTPS certificate.**
The app rejects certificates it cannot verify, exactly as a browser does. Either
add the certificate to your system trust store — the app uses it — or connect
over plain `http://` on a network you trust. There is deliberately no "ignore
certificate errors" switch: it would silently apply to every future connection.

**Notifications do not appear.**
Check the operating system first — macOS **System Settings → Notifications →
AgentRQ**, Windows **Settings → System → Notifications**. Then check the
workspace is not muted under **Workspace Settings → Notifications**. Remember
that only agent activity notifies.

**`agentrq://` links do nothing.**
They need version 1.3.0 or later. The app registers the scheme when it first
runs, so launch it once. On Linux you may need `update-desktop-database`. If
another application has claimed the scheme, the operating system will prefer that
one.

**Dictation does not work.**
It needs microphone permission — macOS asks the first time; grant it under
**System Settings → Privacy & Security → Microphone** if you dismissed it. The
first time, the app asks before it downloads the speech model (148 MB), so that
needs a connection and a moment. Your voice stays on this computer. Choose the
language under **Workspace Settings → Input**.

**The app does not start on Linux.**
It needs a graphics driver with Vulkan or OpenGL, and an X11 display or XWayland.
An AppImage also needs FUSE 2.

**The window opened somewhere I cannot see it.**
It should not — saved positions are checked against your current displays. If it
happens, quit the app, delete `agentrq-window.json` from the data directory
above, and relaunch.

**A task an extension set up still runs.**
The app no longer has extensions. What one set up on your server stays there and
keeps running: a scheduled task, or an event's trigger. Uninstall your
extensions before you update from a version that has them, or delete the task in
its workspace and the trigger on the **Events** page afterwards.

**The app closed unexpectedly.**
The next start says so and offers **Open log folder** and **Report an issue**. The
log is `logs/panic.log` in the data directory.

**Starting over.**
Quit the app and delete its data directory. That clears your profiles and their
servers, the sessions, drafts, mute settings and window position. If a folder of
[an older version](#upgrading-from-a-version-before-120) is still there, the app
reads its profiles again; delete that one too. It does not touch anything on your
server.

---

## Known differences from a browser

These are about pages in the side panel:

- On macOS a page can ask only for the camera and the microphone. Location,
  notifications and screen sharing are refused.
- On macOS 13 and earlier, the panel keeps no cookies after you quit the app.
- `Cmd/Ctrl`-clicking a link opens it in your own browser, not in a new window.

### Coming from the Electron app

Releases up to v0.19.25 also shipped an Electron app, called **AgentRQ** too. It is
no longer built and gets no more updates, and nothing is brought over from it:
connect and sign in once. On macOS the install command replaces it; on Windows and
Linux remove it the way you remove any other app.

---

## Building it yourself

The app is built and released from
[agentrq/agentrq-desktop](https://github.com/agentrq/agentrq-desktop), which has
the instructions. It has the version of the AgentRQ release it goes with. Its
screens are its own, in Rust: a change to the web app's reaches the desktop app
once it is made there too.
