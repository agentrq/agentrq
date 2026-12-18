// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! Keeping this binary at the latest release.
//!
//! At most once an hour, before a command, it reads the latest release's
//! signed manifest and, when that names a newer version, downloads the build
//! for this platform, checks it, runs it once, and moves it over itself. The
//! command then runs on the new binary.
//!
//! Every failure leaves the binary as it was and the command still runs: an
//! update is never a reason for a command to fail.

pub mod manifest;
mod process;

use std::fs::File;
use std::io::Write as _;
use std::path::{Path, PathBuf};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};

pub use process::{relaunch, run_version};

use crate::http::{Method, Request, Transport};
use manifest::{Manifest, newer};

/// The latest release's manifest.
pub const MANIFEST_URL: &str =
    "https://github.com/agentrq/agentrq/releases/latest/download/agentrq-workspace.json";

/// How long a check is good for.
pub const TTL: Duration = Duration::from_secs(60 * 60);

/// Set (to anything but `0`) to never update: the re-run after an update sets
/// it, so one command never updates twice.
pub const NO_UPDATE_ENV: &str = "AGENTRQ_WORKSPACE_NO_UPDATE";

/// The file in the cache directory that remembers the last check.
const STATE_FILE: &str = "update-check.json";

/// The biggest build accepted.
pub const MAX_BINARY_BYTES: u64 = 256 << 20;

/// What the last check found.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct State {
    /// When, in seconds since the epoch.
    pub checked_at: u64,
    /// The latest version it saw; empty before one was read.
    #[serde(default)]
    pub latest: String,
}

/// What a check did.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Outcome {
    /// Checked within the last hour: nothing asked.
    Fresh,
    /// The latest release is not newer.
    UpToDate {
        /// The latest release's version.
        latest: String,
    },
    /// Replaced by the latest release.
    Updated {
        /// The version that ran.
        from: String,
        /// The version now in place.
        to: String,
    },
}

/// Everything an update touches, passed in so it can be run against fakes.
pub struct Updater<'a> {
    /// The running version.
    pub current: &'a str,
    /// The release key, hex; empty means this build never updates.
    pub key: &'a str,
    /// This machine, `goos/goarch`.
    pub platform: Option<String>,
    /// Where the manifest is.
    pub manifest_url: &'a str,
    /// How the manifest is read: with a short timeout, so a slow network
    /// delays a command by seconds at most.
    pub manifests: &'a dyn Transport,
    /// How the build is downloaded.
    pub downloads: &'a dyn Transport,
    /// Where the last check is remembered.
    pub cache_dir: Option<PathBuf>,
    /// The binary to replace.
    pub exe: PathBuf,
    /// The time now.
    pub now: SystemTime,
    /// Runs a binary with `--version` and returns what it printed.
    pub self_test: &'a dyn Fn(&Path) -> Result<String, String>,
}

impl Updater<'_> {
    fn state_path(&self) -> Option<PathBuf> {
        self.cache_dir.as_ref().map(|dir| dir.join(STATE_FILE))
    }

    fn now_secs(&self) -> u64 {
        self.now
            .duration_since(UNIX_EPOCH)
            .map_or(0, |since| since.as_secs())
    }

    /// The last check, if one was remembered.
    pub fn state(&self) -> Option<State> {
        let raw = std::fs::read(self.state_path()?).ok()?;
        serde_json::from_slice(&raw).ok()
    }

    /// Remember a check. Failing to is not an error: the next command just
    /// checks again.
    fn remember(&self, latest: &str) {
        let Some(path) = self.state_path() else {
            return;
        };
        let state = State {
            checked_at: self.now_secs(),
            latest: latest.to_owned(),
        };
        let _ = path
            .parent()
            .map_or(Ok(()), std::fs::create_dir_all)
            .and_then(|()| std::fs::write(&path, serde_json::to_vec(&state).unwrap_or_default()));
    }

    /// Whether the last check is younger than [`TTL`]. A check from the
    /// future, after the clock moved back, is not.
    fn is_fresh(&self) -> bool {
        self.state().is_some_and(|state| {
            self.now_secs()
                .checked_sub(state.checked_at)
                .is_some_and(|age| age < TTL.as_secs())
        })
    }

    /// Before a command: check, unless one was made within the hour.
    pub fn check_if_due(&self) -> Result<Outcome, String> {
        if self.is_fresh() {
            return Ok(Outcome::Fresh);
        }
        self.check()
    }

    /// Check now, and update when the latest release is newer.
    pub fn check(&self) -> Result<Outcome, String> {
        if self.key.is_empty() {
            return Err("this build has no release key and cannot update itself".into());
        }
        let platform = self
            .platform
            .as_deref()
            .ok_or("there are no releases for this platform")?;
        // Remembered before asking, so a network that fails fails once an
        // hour rather than on every command.
        let previous = self.state().map(|state| state.latest).unwrap_or_default();
        self.remember(&previous);
        let manifest = self.fetch_manifest()?;
        let artifact = manifest.artifact_for(self.key, platform)?;
        self.remember(&manifest.version);
        if !newer(self.current, &manifest.version) {
            return Ok(Outcome::UpToDate {
                latest: manifest.version.clone(),
            });
        }
        self.install(&manifest.version, artifact)?;
        Ok(Outcome::Updated {
            from: self.current.to_owned(),
            to: manifest.version.clone(),
        })
    }

    fn fetch_manifest(&self) -> Result<Manifest, String> {
        let url = self.manifest_url;
        let response = self
            .manifests
            .send(&Request {
                method: Method::Get,
                url,
                headers: &[],
                body: None,
            })
            .map_err(|err| format!("cannot read the latest release: {err}"))?;
        if !response.is_success() {
            return Err(format!(
                "cannot read the latest release: HTTP {}",
                response.status
            ));
        }
        Manifest::parse(&response.body)
    }

    /// Download, check, test and swap in `artifact`.
    fn install(&self, version: &str, artifact: &manifest::Artifact) -> Result<(), String> {
        let staged = staged_path(&self.exe, version);
        // The file is made before the download, so a directory this cannot
        // write to fails before a byte is fetched.
        let file = File::create(&staged)
            .map_err(|err| format!("cannot write next to {}: {err}", self.exe.display()))?;
        let done = self
            .download(artifact)
            .and_then(|bytes| write_all(file, &bytes, &staged))
            .and_then(|()| process::make_executable(&staged))
            .and_then(|()| self.test_build(&staged, version))
            .and_then(|()| swap(&staged, &self.exe));
        if done.is_err() {
            let _ = std::fs::remove_file(&staged);
        }
        done
    }

    fn download(&self, artifact: &manifest::Artifact) -> Result<Vec<u8>, String> {
        let url = artifact.url.trim();
        let response = self
            .downloads
            .send(&Request {
                method: Method::Get,
                url,
                headers: &[],
                body: None,
            })
            .map_err(|err| format!("cannot download {url}: {err}"))?;
        if !response.is_success() {
            return Err(format!("cannot download {url}: HTTP {}", response.status));
        }
        let body = response.body;
        if artifact.size > 0 && u64::try_from(artifact.size).ok() != u64::try_from(body.len()).ok()
        {
            return Err(format!(
                "the downloaded file is not the one the release names: {} bytes, not {}",
                body.len(),
                artifact.size
            ));
        }
        if !hex::encode(Sha256::digest(&body)).eq_ignore_ascii_case(&artifact.sha256) {
            return Err(
                "the downloaded file is not the one the release names: its sha256 differs".into(),
            );
        }
        Ok(body)
    }

    /// Run the new build once before it replaces this one: a build that
    /// cannot start on this machine must never be swapped in.
    fn test_build(&self, staged: &Path, version: &str) -> Result<(), String> {
        let printed = (self.self_test)(staged)
            .map_err(|err| format!("the new build does not run here: {err}"))?;
        if printed.trim() != version {
            return Err(format!(
                "the new build does not run here: it says it is {:?}, not {version}",
                printed.trim()
            ));
        }
        Ok(())
    }
}

/// Write `bytes` to `file`, the staged build at `path`, and close it.
fn write_all(mut file: File, bytes: &[u8], path: &Path) -> Result<(), String> {
    file.write_all(bytes)
        .map_err(|err| format!("cannot write {}: {err}", path.display()))
}

/// Where a download waits, next to the binary so the swap is a rename on one
/// file system. Hidden, and named for the process, so two commands updating
/// at once never write the same file.
pub fn staged_path(exe: &Path, version: &str) -> PathBuf {
    exe.with_file_name(format!(
        ".{}.{version}.{}.tmp",
        file_name(exe),
        std::process::id()
    ))
}

/// Where Windows' running binary is moved to make room for its replacement.
pub fn retired_path(exe: &Path) -> PathBuf {
    exe.with_file_name(format!(".{}.old", file_name(exe)))
}

fn file_name(exe: &Path) -> String {
    exe.file_name().map_or_else(
        || "agentrq-workspace".to_owned(),
        |name| name.to_string_lossy().into_owned(),
    )
}

/// Move `staged` over `exe`.
///
/// A rename on one file system is atomic: whoever starts the binary meanwhile
/// gets the old one or the new one, never half of one. Windows will not
/// replace a running binary, but will rename it, so there the old one steps
/// aside first and is removed on a later run.
pub fn swap(staged: &Path, exe: &Path) -> Result<(), String> {
    let cannot = |err: std::io::Error| format!("cannot replace {}: {err}", exe.display());
    #[cfg(windows)]
    {
        let retired = retired_path(exe);
        let _ = std::fs::remove_file(&retired);
        std::fs::rename(exe, &retired).map_err(cannot)?;
        return std::fs::rename(staged, exe).map_err(|err| {
            let _ = std::fs::rename(&retired, exe);
            cannot(err)
        });
    }
    #[cfg(not(windows))]
    std::fs::rename(staged, exe).map_err(cannot)
}

/// Remove what an earlier update left behind on Windows.
pub fn clean_up(exe: &Path) {
    let _ = std::fs::remove_file(retired_path(exe));
}

/// Whether a command line is one an update check runs before: not help, not
/// the version, not `update` itself, which checks on its own.
pub fn wanted(args: &[String], no_update: Option<&str>) -> bool {
    if no_update.is_some_and(|value| !value.is_empty() && value != "0") {
        return false;
    }
    let Some(first) = args.first() else {
        return false;
    };
    let quiet = [
        "help",
        "version",
        "update",
        "--help",
        "-h",
        "--version",
        "-V",
    ];
    !quiet.contains(&first.as_str()) && !args.iter().any(|arg| arg == "--help" || arg == "-h")
}

#[cfg(test)]
mod tests {
    use super::manifest::tests::{keys, signed, to_json};
    use super::*;
    use crate::http::Response;
    use std::cell::RefCell;

    const BUILD: &[u8] = b"new build";

    /// Answers each URL from a list, counting requests.
    #[derive(Default)]
    struct Web {
        pages: Vec<(String, Result<Response, String>)>,
        asked: RefCell<Vec<String>>,
    }

    impl Transport for Web {
        fn send(&self, request: &Request<'_>) -> Result<Response, String> {
            self.asked.borrow_mut().push(request.url.to_owned());
            self.pages
                .iter()
                .find(|(url, _)| url == request.url)
                .map_or_else(|| Err("offline".to_owned()), |(_, page)| page.clone())
        }
    }

    #[expect(
        clippy::unnecessary_wraps,
        reason = "a page is what a transport returns"
    )]
    fn ok(body: &[u8]) -> Result<Response, String> {
        Ok(Response {
            status: 200,
            headers: Vec::new(),
            body: body.to_vec(),
        })
    }

    struct Rig {
        dir: tempfile::TempDir,
        public: String,
        web: Web,
    }

    impl Rig {
        fn new(version: &str, build: &[u8]) -> Self {
            let (signing, public) = keys();
            let manifest = signed(
                &signing,
                version,
                &[("linux/arm64", "https://dl.test/bin", BUILD)],
            );
            let web = Web {
                pages: vec![
                    ("https://m.test/latest.json".into(), ok(&to_json(&manifest))),
                    ("https://dl.test/bin".into(), ok(build)),
                ],
                ..Web::default()
            };
            let dir = tempfile::tempdir().unwrap();
            std::fs::write(dir.path().join("agentrq-workspace"), b"old build").unwrap();
            Self { dir, public, web }
        }

        fn exe(&self) -> PathBuf {
            self.dir.path().join("agentrq-workspace")
        }

        fn updater<'a>(
            &'a self,
            self_test: &'a dyn Fn(&Path) -> Result<String, String>,
        ) -> Updater<'a> {
            Updater {
                current: "1.0.0",
                key: &self.public,
                platform: Some("linux/arm64".into()),
                manifest_url: "https://m.test/latest.json",
                manifests: &self.web,
                downloads: &self.web,
                cache_dir: Some(self.dir.path().join("cache")),
                exe: self.exe(),
                now: UNIX_EPOCH + Duration::from_secs(1_000_000),
                self_test,
            }
        }

        fn leftovers(&self) -> Vec<String> {
            std::fs::read_dir(self.dir.path())
                .unwrap()
                .filter_map(|e| e.ok().map(|e| e.file_name().to_string_lossy().into_owned()))
                .filter(|name| Path::new(name).extension() == Some("tmp".as_ref()))
                .collect()
        }
    }

    fn says(version: &'static str) -> impl Fn(&Path) -> Result<String, String> {
        move |_| Ok(format!("{version}\n"))
    }

    #[test]
    fn replaces_itself_with_a_newer_verified_build() {
        let rig = Rig::new("1.1.0", BUILD);
        let self_test = says("1.1.0");
        let updater = rig.updater(&self_test);
        assert_eq!(
            updater.check_if_due().unwrap(),
            Outcome::Updated {
                from: "1.0.0".into(),
                to: "1.1.0".into()
            }
        );
        assert_eq!(std::fs::read(rig.exe()).unwrap(), BUILD);
        assert_eq!(
            updater.state().unwrap(),
            State {
                checked_at: 1_000_000,
                latest: "1.1.0".into()
            }
        );
        assert_eq!(rig.leftovers(), [] as [String; 0]);
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            assert_eq!(
                std::fs::metadata(rig.exe()).unwrap().permissions().mode() & 0o777,
                0o755
            );
        }
        // Within the hour nothing is asked again.
        rig.web.asked.borrow_mut().clear();
        assert_eq!(updater.check_if_due().unwrap(), Outcome::Fresh);
        assert!(rig.web.asked.borrow().is_empty());
    }

    #[test]
    fn checks_again_after_the_hour_or_when_the_clock_went_back() {
        let rig = Rig::new("1.0.0", BUILD);
        let self_test = says("1.0.0");
        let mut updater = rig.updater(&self_test);
        assert_eq!(
            updater.check_if_due().unwrap(),
            Outcome::UpToDate {
                latest: "1.0.0".into()
            }
        );
        updater.now += Duration::from_secs(TTL.as_secs() - 1);
        assert_eq!(updater.check_if_due().unwrap(), Outcome::Fresh);
        updater.now += Duration::from_secs(1);
        assert_eq!(
            updater.check_if_due().unwrap(),
            Outcome::UpToDate {
                latest: "1.0.0".into()
            }
        );
        updater.now = UNIX_EPOCH;
        assert_eq!(
            updater.check_if_due().unwrap(),
            Outcome::UpToDate {
                latest: "1.0.0".into()
            }
        );
        assert_eq!(std::fs::read(rig.exe()).unwrap(), b"old build");
    }

    #[test]
    fn a_failed_check_is_remembered_so_it_is_not_retried_every_command() {
        let mut rig = Rig::new("1.1.0", BUILD);
        rig.web.pages.clear();
        let self_test = says("1.1.0");
        let updater = rig.updater(&self_test);
        assert_eq!(
            updater.check_if_due().unwrap_err(),
            "cannot read the latest release: offline"
        );
        assert_eq!(updater.check_if_due().unwrap(), Outcome::Fresh);
        assert_eq!(rig.web.asked.borrow().len(), 1);
    }

    #[test]
    fn never_updates_without_a_key_or_a_platform() {
        let rig = Rig::new("1.1.0", BUILD);
        let self_test = says("1.1.0");
        let mut updater = rig.updater(&self_test);
        updater.key = "";
        assert_eq!(
            updater.check().unwrap_err(),
            "this build has no release key and cannot update itself"
        );
        updater.key = &rig.public;
        updater.platform = None;
        assert_eq!(
            updater.check().unwrap_err(),
            "there are no releases for this platform"
        );
        assert!(rig.web.asked.borrow().is_empty());
    }

    #[test]
    fn refuses_a_manifest_it_cannot_read_or_trust() {
        let mut rig = Rig::new("1.1.0", BUILD);
        rig.web.pages[0].1 = Ok(Response {
            status: 404,
            ..Response::default()
        });
        let self_test = says("1.1.0");
        assert_eq!(
            rig.updater(&self_test).check().unwrap_err(),
            "cannot read the latest release: HTTP 404"
        );
        rig.web.pages[0].1 = ok(b"<html>");
        assert!(
            rig.updater(&self_test)
                .check()
                .unwrap_err()
                .starts_with("the release manifest is not valid JSON")
        );
        let other = ed25519_dalek::SigningKey::from_bytes(&[9; 32]);
        let forged = signed(
            &other,
            "1.1.0",
            &[("linux/arm64", "https://dl.test/bin", BUILD)],
        );
        rig.web.pages[0].1 = ok(&to_json(&forged));
        assert_eq!(
            rig.updater(&self_test).check().unwrap_err(),
            "the release manifest's signature does not verify"
        );
        assert_eq!(std::fs::read(rig.exe()).unwrap(), b"old build");
    }

    #[test]
    fn refuses_a_download_that_is_not_the_build_the_release_names() {
        let rig = Rig::new("1.1.0", b"tampered");
        let self_test = says("1.1.0");
        let err = rig.updater(&self_test).check().unwrap_err();
        assert_eq!(
            err,
            "the downloaded file is not the one the release names: 8 bytes, not 9"
        );
        assert_eq!(std::fs::read(rig.exe()).unwrap(), b"old build");
        assert_eq!(rig.leftovers(), [] as [String; 0]);

        let same_size = Rig::new("1.1.0", b"new buil!");
        assert_eq!(
            same_size.updater(&self_test).check().unwrap_err(),
            "the downloaded file is not the one the release names: its sha256 differs"
        );
        let mut gone = Rig::new("1.1.0", BUILD);
        gone.web.pages[1].1 = Ok(Response {
            status: 403,
            ..Response::default()
        });
        assert_eq!(
            gone.updater(&self_test).check().unwrap_err(),
            "cannot download https://dl.test/bin: HTTP 403"
        );
        gone.web.pages.pop();
        assert_eq!(
            gone.updater(&self_test).check().unwrap_err(),
            "cannot download https://dl.test/bin: offline"
        );
        assert_eq!(gone.leftovers(), [] as [String; 0]);
    }

    #[test]
    fn never_swaps_in_a_build_that_does_not_run() {
        let rig = Rig::new("1.1.0", BUILD);
        let wrong = says("1.0.9");
        assert_eq!(
            rig.updater(&wrong).check().unwrap_err(),
            "the new build does not run here: it says it is \"1.0.9\", not 1.1.0"
        );
        let broken = |_: &Path| Err("exec format error".to_owned());
        assert_eq!(
            rig.updater(&broken).check().unwrap_err(),
            "the new build does not run here: exec format error"
        );
        assert_eq!(std::fs::read(rig.exe()).unwrap(), b"old build");
        assert_eq!(rig.leftovers(), [] as [String; 0]);
    }

    #[test]
    fn fails_before_downloading_where_it_cannot_write() {
        let rig = Rig::new("1.1.0", BUILD);
        let self_test = says("1.1.0");
        let mut updater = rig.updater(&self_test);
        updater.exe = rig.dir.path().join("missing-dir/agentrq-workspace");
        assert!(
            updater
                .check()
                .unwrap_err()
                .starts_with("cannot write next to ")
        );
        assert!(
            !rig.web
                .asked
                .borrow()
                .iter()
                .any(|url| url == "https://dl.test/bin")
        );
    }

    #[test]
    fn works_without_a_cache_directory() {
        let rig = Rig::new("1.0.0", BUILD);
        let self_test = says("1.0.0");
        let mut updater = rig.updater(&self_test);
        updater.cache_dir = None;
        assert_eq!(
            updater.check_if_due().unwrap(),
            Outcome::UpToDate {
                latest: "1.0.0".into()
            }
        );
        assert_eq!(updater.state(), None);
        // A cache path that is a file cannot be written: still no error.
        updater.cache_dir = Some(rig.exe());
        assert_eq!(
            updater.check_if_due().unwrap(),
            Outcome::UpToDate {
                latest: "1.0.0".into()
            }
        );
    }

    #[test]
    fn a_build_it_cannot_write_is_named() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("staged");
        std::fs::write(&path, b"").unwrap();
        let read_only = File::open(&path).unwrap();
        let err = write_all(read_only, b"x", &path).unwrap_err();
        assert!(
            err.starts_with(&format!("cannot write {}: ", path.display())),
            "{err}"
        );
    }

    #[test]
    fn swap_reports_what_it_could_not_replace() {
        let dir = tempfile::tempdir().unwrap();
        let exe = dir.path().join("bin");
        let err = swap(&dir.path().join("missing"), &exe).unwrap_err();
        assert!(
            err.starts_with(&format!("cannot replace {}: ", exe.display())),
            "{err}"
        );
        std::fs::write(retired_path(&exe), b"x").unwrap();
        clean_up(&exe);
        assert!(!retired_path(&exe).exists());
    }

    #[test]
    fn names_staged_and_retired_files_beside_the_binary() {
        let exe = Path::new("/opt/bin/agentrq-workspace");
        let staged = staged_path(exe, "1.2.3");
        assert_eq!(staged.parent(), exe.parent());
        assert_eq!(
            staged.file_name().unwrap().to_string_lossy(),
            format!(".agentrq-workspace.1.2.3.{}.tmp", std::process::id())
        );
        assert_eq!(
            retired_path(exe),
            Path::new("/opt/bin/.agentrq-workspace.old")
        );
        assert_eq!(
            retired_path(Path::new("/")),
            Path::new("/.agentrq-workspace.old")
        );
    }

    #[test]
    fn checks_only_before_commands() {
        let argv = |words: &[&str]| words.iter().map(|w| (*w).to_owned()).collect::<Vec<_>>();
        assert!(wanted(&argv(&["task", "next"]), None));
        assert!(wanted(&argv(&["task", "next"]), Some("0")));
        assert!(wanted(&argv(&["task", "next"]), Some("")));
        assert!(!wanted(&argv(&["task", "next"]), Some("1")));
        assert!(!wanted(&argv(&[]), None));
        for quiet in [
            "help",
            "version",
            "update",
            "--help",
            "-h",
            "--version",
            "-V",
        ] {
            assert!(!wanted(&argv(&[quiet]), None), "{quiet}");
        }
        assert!(!wanted(&argv(&["task", "get", "--help"]), None));
    }
}
