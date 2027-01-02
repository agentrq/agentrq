#!/bin/sh
# Copyright 2027 Contextual, Inc. https://agentrq.com
# This notice may not be modified or removed.
# SPDX-License-Identifier: Apache-2.0
#
# AgentRQ desktop installer and updater.
#
#   curl -fsSL https://agentrq.com/install.sh | sh
#
# The same command installs and updates: it resolves the newest release of the
# AgentRQ app (agentrq/agentrq-desktop), downloads the artifact matching this
# machine, verifies it against the SHA-256 GitHub records for it, and swaps it
# into place.
#
# It also clears the quarantine attribute on macOS, which is what makes
# Gatekeeper complain on first launch of a build that is not notarized -- so an
# install done this way never shows the "developer cannot be verified" dialog.
#
# Constraints worth knowing before editing:
#
#   * POSIX sh only. Piped into `sh` this runs under dash on most Linux
#     systems, so bashisms ([[ ]], arrays, local, ${var,,}) are out.
#   * Nothing may read stdin. With `curl ... | sh` the script *is* stdin, so a
#     `read` would consume the rest of the script as its input. Every choice is
#     therefore a flag or an environment variable, never a prompt. Heredocs are
#     fine -- those are parsed with the script rather than read at runtime.
#   * ASCII only. macOS ships bash 3.2 as /bin/sh, and it folds the leading
#     byte of a UTF-8 character into a preceding variable name: "$filename..."
#     with a real ellipsis dies as `filename\xef: unbound variable` under
#     `set -u`. dash is unaffected, so this breaks on exactly the platform the
#     script exists to serve.
#
# Flags (pipe them through as: curl -fsSL ... | sh -s -- --quit)
#
#   --version <tag>   install a specific release, e.g. v0.19.4
#   --dir <path>      install location (default /Applications, ~/.local/bin)
#   --quit            on macOS, quit a running AgentRQ instead of refusing
#   --force           reinstall even when the current version already matches
#   --tauri           accepted and ignored: the app's own updater still passes it
#   --help
#
# Equivalent environment variables: AGENTRQ_VERSION, AGENTRQ_INSTALL_DIR,
# AGENTRQ_QUIT, AGENTRQ_FORCE. GITHUB_TOKEN, if set, is used for the API call --
# only useful on a shared IP that has exhausted the unauthenticated rate limit.

set -eu

REPO="agentrq/agentrq-desktop"
API="https://api.github.com/repos/$REPO/releases"
RELEASES_PAGE="https://github.com/$REPO/releases"
RAW="https://raw.githubusercontent.com/$REPO"

APP_PRODUCT="AgentRQ"
APP_BUNDLE="AgentRQ.app"
BUNDLE_ID="com.agentrq.desktop.tauri"
# The app's name until it was renamed AgentRQ. A copy under it is this app,
# and is replaced by the new install.
OLD_BUNDLE="AgentRQ Tauri.app"
BIN_NAME="agentrq-tauri"
DESKTOP_FILE="agentrq-tauri.desktop"
MARKER_FILE=".agentrq-tauri-version"
WM_CLASS="agentrq-tauri"
UPDATE_CMD="curl -fsSL https://agentrq.com/install.sh | sh"

VERSION="${AGENTRQ_VERSION:-}"
INSTALL_DIR="${AGENTRQ_INSTALL_DIR:-}"
QUIT="${AGENTRQ_QUIT:-}"
FORCE="${AGENTRQ_FORCE:-}"

# Set once a disk image is attached, so the exit trap can detach it.
MOUNTPOINT=""
TMPDIR_=""

say() { printf '%s\n' "$*"; }
note() { printf '  %s\n' "$*"; }
die() {
	printf 'error: %s\n' "$*" >&2
	exit 1
}

usage() {
	cat <<'EOF'
AgentRQ desktop installer and updater.

Usage: install.sh [--version <tag>] [--dir <path>] [--quit] [--force]

  curl -fsSL https://agentrq.com/install.sh | sh
  curl -fsSL https://agentrq.com/install.sh | sh -s -- --quit

  --version <tag>   install a specific release, e.g. v0.19.4
  --dir <path>      install location (default /Applications, ~/.local/bin)
  --quit            on macOS, quit a running AgentRQ instead of refusing
  --force           reinstall even when the current version already matches
EOF
}

cleanup() {
	# Detach first: the mountpoint lives inside the temp directory, and macOS
	# will not let it be removed while an image is still attached to it.
	if [ -n "$MOUNTPOINT" ]; then
		hdiutil detach "$MOUNTPOINT" -quiet >/dev/null 2>&1 || true
	fi
	if [ -n "$TMPDIR_" ]; then
		rm -rf "$TMPDIR_"
	fi
}
trap cleanup EXIT INT TERM

while [ $# -gt 0 ]; do
	case "$1" in
	--version)
		[ $# -ge 2 ] || die "--version needs a tag, e.g. --version v0.19.4"
		VERSION="$2"
		shift 2
		;;
	--dir)
		[ $# -ge 2 ] || die "--dir needs a path"
		INSTALL_DIR="$2"
		shift 2
		;;
	--quit)
		QUIT=1
		shift
		;;
	--force)
		FORCE=1
		shift
		;;
	--tauri)
		shift
		;;
	-h | --help)
		usage
		exit 0
		;;
	*) die "unknown option: $1 (try --help)" ;;
	esac
done

command -v curl >/dev/null 2>&1 || die "curl is required"

# One argument, quoted for a command line the person can paste.
quoted() { printf "'%s'" "$(printf '%s' "$1" | sed "s/'/'\\\\''/g")"; }

if [ -n "$INSTALL_DIR" ]; then
	# Absolute, since the launcher entry and the commands printed at the end
	# are used from other folders.
	case "$INSTALL_DIR" in
	/*) ;;
	*) INSTALL_DIR="$PWD/$INSTALL_DIR" ;;
	esac
	UPDATE_CMD="$UPDATE_CMD -s -- --dir $(quoted "$INSTALL_DIR")"
fi

# ---------------------------------------------------------------- the machine

os="$(uname -s)"
arch="$(uname -m)"

case "$os" in
Darwin) platform="mac" ;;
Linux) platform="linux" ;;
MINGW* | MSYS* | CYGWIN* | Windows_NT)
	# Windows has install.ps1.
	die "this script is for macOS and Linux. On Windows, run in PowerShell: irm https://agentrq.com/install.ps1 | iex"
	;;
*)
	die "unsupported system: $os. Download an installer from $RELEASES_PAGE"
	;;
esac

case "$arch" in
arm64 | aarch64) arch="arm64" ;;
x86_64 | amd64 | x64) arch="x64" ;;
*) die "unsupported architecture: $arch. See $RELEASES_PAGE" ;;
esac

case "$platform-$arch" in
mac-arm64) machine="Apple Silicon" ;;
mac-x64) machine="Intel Mac" ;;
linux-arm64) machine="Linux ARM64" ;;
*) machine="Linux x64" ;;
esac

# --------------------------------------------------------------- the release

if [ -n "$VERSION" ]; then
	case "$VERSION" in
	v*) api_url="$API/tags/$VERSION" ;;
	*) api_url="$API/tags/v$VERSION" ;;
	esac
else
	api_url="$API/latest"
fi

auth=""
if [ -n "${GITHUB_TOKEN:-}" ]; then
	auth="Authorization: Bearer $GITHUB_TOKEN"
fi

say "Looking up the latest AgentRQ release..."
if [ -n "$auth" ]; then
	release="$(curl -fsSL -H 'Accept: application/vnd.github+json' -H "$auth" "$api_url" </dev/null)" ||
		die "could not fetch $api_url -- no such release, or GitHub is unreachable"
else
	release="$(curl -fsSL -H 'Accept: application/vnd.github+json' "$api_url" </dev/null)" ||
		die "could not fetch $api_url -- no such release, or GitHub is unreachable"
fi

# grep -o rather than a JSON parser: jq is not installable from here, and this
# only has to survive GitHub's own formatting, pretty-printed or compact.
json_field() {
	printf '%s' "$release" | grep -o "\"$1\": *\"[^\"]*\"" | head -n 1 |
		sed 's/^[^:]*: *"//; s/"$//'
}

tag="$(json_field tag_name)"
[ -n "$tag" ] || die "no published release found at $api_url"
version="${tag#v}"

assets="$(printf '%s' "$release" |
	grep -o '"browser_download_url": *"[^"]*"' |
	sed 's/^[^:]*: *"//; s/"$//' || true)"
# Assets are named AgentRQ-<version>-<arm64|x64>.<ext>, and up to v1.2.0
# AgentRQ-Tauri-<version>-...; Tauri's own defaults (aarch64, x86_64, amd64)
# are matched too. Releases after v1.2.0 may carry both, for the sake of older
# apps' updates, and the plain name comes first. Up to v1.2.0 the plain name can
# be the discontinued Electron app, so there any Tauri name rules it out.
tauri_assets="$(printf '%s\n' "$assets" | grep -i '/AgentRQ[-.]Tauri[-_][^/]*$' || true)"
plain_assets="$(printf '%s\n' "$assets" | grep -i '/AgentRQ-[0-9][^/]*$' || true)"
case "$version" in
0.* | 1.[01].* | 1.2.0 | 1.2.0-*) assets="${tauri_assets:-$plain_assets}" ;;
*) assets="$(printf '%s\n%s\n' "$plain_assets" "$tauri_assets" | grep . || true)" ;;
esac
[ -n "$assets" ] || die "release $tag has no downloadable assets"

if [ "$arch" = "arm64" ]; then
	arch_names="-e arm64 -e aarch64"
else
	arch_names="-e x64 -e x86_64 -e amd64"
fi

if [ "$platform" = "mac" ]; then
	# shellcheck disable=SC2086 # arch_names is a list of grep arguments
	asset="$(printf '%s\n' "$assets" | grep -i '\.dmg$' | grep -i $arch_names | head -n 1 || true)"
	[ -n "$asset" ] || die "release $tag has no macOS $arch disk image"
else
	# AppImage over deb: no root needed, and it works on any distribution.
	# shellcheck disable=SC2086
	asset="$(printf '%s\n' "$assets" | grep -i '\.AppImage$' | grep -i $arch_names | head -n 1 || true)"
	[ -n "$asset" ] || die "release $tag has no Linux $arch AppImage"
fi

filename="${asset##*/}"

# The builds are not always signed, so the checksum is the only integrity
# signal between the release and the disk. GitHub records each asset's SHA-256
# as "sha256:<hex>", which install.ps1 checks too. Best effort by design -- a
# missing digest or a machine without a tool to compute one warns rather than
# blocks.
#
# One JSON member per line. An asset lists "content_type", then "digest", then
# "browser_download_url", so resetting at "content_type" keeps one asset's
# digest from being read as the next one's.
expected="$(printf '%s' "$release" | tr ',{}' '\n\n\n' | awk -v want="$asset" '
	/"content_type":/ { digest = "" }
	/"digest": *"sha256:/ { digest = $0; sub(/.*"sha256:/, "", digest); sub(/".*/, "", digest) }
	/"browser_download_url":/ {
		url = $0; sub(/^[^:]*: *"/, "", url); sub(/".*/, "", url)
		if (url == want) { print tolower(digest); exit }
	}
' || true)"

# Prints nothing when the machine has no tool for it.
sha256_of() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | awk '{ print $1 }'
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | awk '{ print $1 }'
	elif command -v openssl >/dev/null 2>&1; then
		openssl dgst -sha256 "$1" | awk '{ print $NF }'
	fi
}

# ------------------------------------------------------- already up to date?

if [ -z "$FORCE" ]; then
	installed=""
	if [ "$platform" = "mac" ]; then
		probe="${INSTALL_DIR:-/Applications}/$APP_BUNDLE"
		# A copy elsewhere says nothing about the folder asked for.
		[ -n "$INSTALL_DIR" ] || [ -d "$probe" ] || probe="$HOME/Applications/$APP_BUNDLE"
		# AgentRQ.app may be the discontinued Electron app, which shares
		# version numbers with this one: only this app's bundle id counts.
		if [ -d "$probe" ] && [ "$(defaults read "$probe/Contents/Info" \
			CFBundleIdentifier 2>/dev/null || true)" = "$BUNDLE_ID" ]; then
			installed="$(defaults read "$probe/Contents/Info" \
				CFBundleShortVersionString 2>/dev/null || true)"
		fi
	else
		# The marker alone is not proof: the app's own updater replaces the
		# AppImage and leaves the marker, which would skip going back to the
		# version it names.
		bindir="${INSTALL_DIR:-$HOME/.local/bin}"
		target="$bindir/$BIN_NAME"
		if [ -f "$target" ] && [ -x "$target" ] && [ -n "$expected" ] &&
			[ "$(cat "$bindir/$MARKER_FILE" 2>/dev/null || true)" = "$version" ] &&
			[ "$(sha256_of "$target")" = "$expected" ]; then
			installed="$version"
		fi
	fi

	if [ -n "$installed" ] && [ "$installed" = "$version" ]; then
		say "$APP_PRODUCT $version is already installed. Nothing to do."
		note "Reinstall anyway with --force."
		exit 0
	fi
fi

# Replacing the bundle under a running app leaves it in a state where the
# window still works but every later launch is broken, which is a confusing
# thing to discover hours afterwards.
# Either bundle: the old one is removed below.
app_running() {
	pgrep -f "/$APP_BUNDLE/Contents/MacOS/" >/dev/null 2>&1 ||
		pgrep -f "/$OLD_BUNDLE/Contents/MacOS/" >/dev/null 2>&1
}
refuse_running() {
	die "$APP_PRODUCT is running. Quit it and run this again, or pass --quit to have the installer close it."
}
# Before the download, so nobody waits for one that is then refused.
if [ "$platform" = "mac" ] && [ -z "$QUIT" ] && app_running; then
	refuse_running
fi

# ----------------------------------------------------------------- download

TMPDIR_="$(mktemp -d "${TMPDIR:-/tmp}/agentrq.XXXXXX")"
download="$TMPDIR_/$filename"

say "Downloading $APP_PRODUCT $version for $machine..."
curl -fL --progress-bar -o "$download" "$asset" </dev/null ||
	die "download failed: $asset"

actual="$(sha256_of "$download")"
if [ -z "$expected" ]; then
	note "GitHub lists no checksum for this download; skipping verification."
elif [ -z "$actual" ]; then
	note "No SHA-256 tool found; skipping checksum verification."
elif [ "$actual" != "$expected" ]; then
	die "checksum mismatch for $filename -- the download is corrupt or has been tampered with. Nothing was installed."
else
	note "Checksum verified."
fi

# ------------------------------------------------------------------ install

if [ "$platform" = "mac" ]; then
	dest_dir="$INSTALL_DIR"
	if [ -z "$dest_dir" ]; then
		# A managed Mac can have a read-only /Applications; a per-user install
		# is the working fallback rather than a failure.
		if [ -w /Applications ]; then
			dest_dir="/Applications"
		else
			dest_dir="$HOME/Applications"
		fi
	fi
	mkdir -p "$dest_dir"
	[ -w "$dest_dir" ] || die "$dest_dir is not writable. Pass --dir <path> to install elsewhere."

	app="$dest_dir/$APP_BUNDLE"

	# Again: it may have been opened during the download.
	if app_running; then
		[ -n "$QUIT" ] || refuse_running
		say "Quitting $APP_PRODUCT..."
		# By id for this app under either name; by name for an Electron
		# AgentRQ.app this install replaces.
		osascript -e "quit app id \"$BUNDLE_ID\"" >/dev/null 2>&1 || true
		osascript -e "quit app \"$APP_PRODUCT\"" >/dev/null 2>&1 || true
		waited=0
		while app_running; do
			[ "$waited" -lt 15 ] || die "$APP_PRODUCT did not quit. Close it manually and run this again."
			sleep 1
			waited=$((waited + 1))
		done
	fi

	say "Installing to $app..."
	MOUNTPOINT="$TMPDIR_/mnt"
	mkdir -p "$MOUNTPOINT"
	# hdiutil attach now prints a deprecation warning pointing at the "image"
	# verb diskutil gained in macOS 15, and names the replacement flags in the
	# warning text itself. Probed rather than gated on a macOS version: an
	# "Unrecognized verb" is how diskutil reports that this system predates
	# it, which is a fact rather than a guess about which OS shipped it.
	if diskutil image </dev/null 2>&1 | grep -qi 'unrecognized verb'; then
		hdiutil attach -nobrowse -readonly -noautoopen -mountpoint "$MOUNTPOINT" \
			"$download" >/dev/null </dev/null || die "could not open $filename"
	else
		diskutil image attach --mountOptions nobrowse --readOnly --mountPoint "$MOUNTPOINT" \
			"$download" >/dev/null </dev/null || die "could not open $filename"
	fi

	src_app="$(find "$MOUNTPOINT" -maxdepth 1 -name '*.app' 2>/dev/null | head -n 1 || true)"
	[ -n "$src_app" ] || die "no application found inside $filename"

	# Stage the copy, then swap. The existing install is only removed once the
	# new one is complete on the same volume, so an interrupted copy or a full
	# disk cannot leave the machine with no AgentRQ at all.
	staging="$dest_dir/.$APP_BUNDLE.incoming.$$"
	rm -rf "$staging"
	cp -R "$src_app" "$staging" || die "could not copy the application into $dest_dir"

	# The reason this script is nicer than downloading the dmg by hand: without
	# clearing quarantine, an unsigned build trips Gatekeeper, and on macOS 15
	# and later there is no right-click bypass left -- the user has to go
	# digging in System Settings.
	xattr -dr com.apple.quarantine "$staging" 2>/dev/null || true

	rm -rf "$app"
	mv "$staging" "$app"
	if [ -d "$dest_dir/$OLD_BUNDLE" ]; then
		rm -rf "$dest_dir/$OLD_BUNDLE"
		note "Removed $dest_dir/$OLD_BUNDLE, the same app under its old name."
	fi

	hdiutil detach "$MOUNTPOINT" -quiet >/dev/null 2>&1 || true
	MOUNTPOINT=""

	say ""
	say "$APP_PRODUCT $version installed to $app"
	if [ -n "$INSTALL_DIR" ]; then
		# By name, macOS may open a copy in another folder.
		note "Launch it with: open $(quoted "$app")"
	else
		note "Launch it with: open -a $APP_PRODUCT"
	fi
else
	bindir="${INSTALL_DIR:-$HOME/.local/bin}"
	mkdir -p "$bindir"
	[ -w "$bindir" ] || die "$bindir is not writable. Pass --dir <path> to install elsewhere."

	target="$bindir/$BIN_NAME"
	staging="$target.incoming.$$"

	say "Installing to $target..."
	cp "$download" "$staging"
	chmod 755 "$staging"
	mv "$staging" "$target"
	printf '%s\n' "$version" >"$bindir/$MARKER_FILE"

	# Without a file behind `Icon=...` below, the launcher, dock and
	# alt-tab switcher all show a generic placeholder. The AppImage does carry
	# the icon, but digging it out means `--appimage-extract`, which unpacks
	# the whole ~150MB squashfs and executes the binary we just downloaded --
	# far too much machinery for a decorative asset. These are the PNGs the
	# app packages, taken from its repository at this exact tag.
	#
	# Entirely best effort: an icon that will not download is a cosmetic loss,
	# never a reason to fail an install that has already succeeded.
	icons_dir="$HOME/.local/share/icons/hicolor"
	icon_ok=""
	# Each entry is <size>=<file>.
	for icon in 512x512=icon.png 256x256=128x128@2x.png; do
		size="${icon%%=*}"
		src_icon="${icon#*=}"
		icon_file="$icons_dir/$size/apps/$BIN_NAME.png"
		# Releases before v1.2.0 keep the icons in the second folder.
		if mkdir -p "$icons_dir/$size/apps" 2>/dev/null &&
			{ curl -fsL -o "$icon_file" "$RAW/$tag/src/native/bundle/icons/$src_icon" </dev/null ||
				curl -fsL -o "$icon_file" "$RAW/$tag/src/tauri/src-tauri/icons/$src_icon" </dev/null; }; then
			icon_ok=1
		else
			rm -f "$icon_file"
		fi
	done
	if [ -n "$icon_ok" ]; then
		# Some desktops read the cache rather than the directory; others have
		# no such tool. Either way this must not be fatal.
		gtk-update-icon-cache -f -t "$icons_dir" >/dev/null 2>&1 || true
	else
		note "Could not fetch the application icon; the launcher will show a generic one."
	fi

	# A launcher entry, and with it the custom scheme handler, which a package
	# install registers but a bare AppImage does not.
	apps_dir="$HOME/.local/share/applications"
	mkdir -p "$apps_dir"
	cat >"$apps_dir/$DESKTOP_FILE" <<EOF
[Desktop Entry]
Type=Application
Name=$APP_PRODUCT
Comment=Task orchestration for coding agents
Exec=$target %u
Icon=$BIN_NAME
Terminal=false
Categories=Development;
MimeType=x-scheme-handler/agentrq;x-scheme-handler/agentrq-tauri;
StartupWMClass=$WM_CLASS
EOF
	update-desktop-database "$apps_dir" >/dev/null 2>&1 || true

	say ""
	say "$APP_PRODUCT $version installed to $target"

	case ":$PATH:" in
	*":$bindir:"*) note "Launch it with: $BIN_NAME" ;;
	*)
		note "$bindir is not on your PATH. Add this to your shell profile:"
		note "  export PATH=\"$bindir:\$PATH\""
		;;
	esac
fi

say ""
say "Update later by running the same command:"
say "  $UPDATE_CMD"
