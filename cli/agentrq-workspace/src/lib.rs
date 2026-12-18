// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! The AgentRQ workspace client: every tool of a workspace's MCP server as a
//! command, so a person or a script can do what an agent does without
//! spending an agent's tokens on it.
//!
//! It reads the server from the `.mcp.json` an agent uses, and keeps itself at
//! the latest signed release.

pub mod args;
pub mod attachments;
pub mod cli;
pub mod commands;
pub mod config;
pub mod error;
pub mod help;
pub mod http;
pub mod mcp;
pub mod paths;
pub mod text;
pub mod update;
pub mod version;

use std::io::Write;
use std::path::Path;
use std::time::{Duration, SystemTime};

use http::{Settings, Ureq};
use update::{NO_UPDATE_ENV, Updater};

/// How long reading the release manifest may delay a command.
const MANIFEST_TIMEOUT: Duration = Duration::from_secs(3);

/// How long downloading a build may take.
const DOWNLOAD_TIMEOUT: Duration = Duration::from_secs(120);

/// An environment variable, an empty one as unset.
fn var(name: &str) -> Option<String> {
    std::env::var(name).ok().filter(|value| !value.is_empty())
}

/// Run the process: update first when one is due, then the command.
pub fn main_entry(args: &[String]) -> u8 {
    let user_agent = format!("agentrq-workspace/{}", version::VERSION);
    let exe = std::env::current_exe().ok();
    let manifests = Ureq::new(
        &user_agent,
        Settings {
            https_only: true,
            timeout: Some(MANIFEST_TIMEOUT),
            limit: 1 << 20,
        },
    );
    let builds = Ureq::new(
        &user_agent,
        Settings {
            https_only: true,
            timeout: Some(DOWNLOAD_TIMEOUT),
            limit: update::MAX_BINARY_BYTES,
        },
    );
    let updater = |exe: &Path| Updater {
        current: version::VERSION,
        key: version::RELEASE_KEY,
        platform: version::platform().map(|(os, arch)| format!("{os}/{arch}")),
        manifest_url: update::MANIFEST_URL,
        manifests: &manifests,
        downloads: &builds,
        cache_dir: paths::cache_dir(&var),
        exe: exe.to_path_buf(),
        now: SystemTime::now(),
        self_test: &update::run_version,
    };

    exe.as_deref().map(update::clean_up);
    let relaunched = exe
        .as_deref()
        .filter(|_| update::wanted(args, var(NO_UPDATE_ENV).as_deref()))
        .and_then(|exe| {
            auto_update(
                &updater(exe),
                args,
                &mut std::io::stderr(),
                &update::relaunch,
            )
        });
    let update_now = || updater(exe.as_deref().ok_or("cannot find this binary")?).check();
    relaunched.unwrap_or_else(|| run_here(args, &user_agent, &update_now))
}

/// Run the command in this process.
fn run_here(
    args: &[String],
    user_agent: &str,
    update_now: &dyn Fn() -> Result<update::Outcome, String>,
) -> u8 {
    let server = Ureq::new(user_agent, Settings::SERVER);
    let system = cli::System {
        cwd: std::env::current_dir().unwrap_or_default(),
        temp: std::env::temp_dir(),
        var: &var,
        server: &server,
        downloads: &server,
        sleep: &std::thread::sleep,
        update: update_now,
    };
    let mut io = cli::Io {
        stdin: &mut std::io::stdin().lock(),
        stdout: &mut std::io::stdout().lock(),
        stderr: &mut std::io::stderr().lock(),
    };
    cli::run(args, &system, &mut io)
}

/// Runs the command again on the binary at a path, returning its exit code.
pub type Relaunch<'a> = dyn Fn(&Path, &[String]) -> Result<u8, String> + 'a;

/// The update check before a command. Returns the exit code of the command
/// run again on a new build, or `None` to run it here.
///
/// A failure is one line on stderr and the command runs as it is; a build
/// without a release key, which never updates, says nothing at all.
pub fn auto_update(
    updater: &Updater<'_>,
    args: &[String],
    stderr: &mut dyn Write,
    relaunch: &Relaunch<'_>,
) -> Option<u8> {
    if updater.key.is_empty() || updater.platform.is_none() {
        return None;
    }
    match updater.check_if_due() {
        Ok(update::Outcome::Updated { from, to }) => {
            let _ = writeln!(stderr, "agentrq-workspace: updated {from} → {to}");
            match relaunch(&updater.exe, args) {
                Ok(code) => Some(code),
                Err(err) => {
                    let _ = writeln!(
                        stderr,
                        "agentrq-workspace: cannot start {to}, running {from}: {err}"
                    );
                    None
                }
            }
        }
        Ok(_) => None,
        Err(err) => {
            let _ = writeln!(
                stderr,
                "agentrq-workspace: update check failed, running {}: {err}",
                updater.current
            );
            None
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::http::{Request, Response, Transport};

    struct Offline;
    impl Transport for Offline {
        fn send(&self, _: &Request<'_>) -> Result<Response, String> {
            Err("offline".into())
        }
    }

    fn updater<'a>(dir: &Path, key: &'a str, platform: Option<&str>) -> Updater<'a> {
        Updater {
            current: "1.0.0",
            key,
            platform: platform.map(str::to_owned),
            manifest_url: "https://m.test/latest.json",
            manifests: &Offline,
            downloads: &Offline,
            cache_dir: Some(dir.join("cache")),
            exe: dir.join("bin"),
            now: SystemTime::now(),
            self_test: &update::run_version,
        }
    }

    /// The latest release: its manifest, and `new` for anything else.
    struct Web(Vec<u8>);
    impl Transport for Web {
        fn send(&self, request: &Request<'_>) -> Result<Response, String> {
            let body = if request.url == "https://m.test/latest.json" {
                self.0.clone()
            } else {
                b"new".to_vec()
            };
            Ok(Response {
                status: 200,
                headers: Vec::new(),
                body,
            })
        }
    }

    fn never(_: &Path, _: &[String]) -> Result<u8, String> {
        Err("not expected".into())
    }

    #[test]
    fn says_nothing_where_it_never_updates() {
        let dir = tempfile::tempdir().unwrap();
        let mut stderr = Vec::new();
        assert_eq!(
            auto_update(
                &updater(dir.path(), "", Some("linux/arm64")),
                &[],
                &mut stderr,
                &never
            ),
            None
        );
        assert_eq!(
            auto_update(&updater(dir.path(), "ab", None), &[], &mut stderr, &never),
            None
        );
        assert_eq!(stderr, b"");
    }

    #[test]
    fn a_failed_check_is_one_line_and_the_command_runs() {
        let dir = tempfile::tempdir().unwrap();
        let mut stderr = Vec::new();
        assert_eq!(
            auto_update(
                &updater(dir.path(), "ab", Some("linux/arm64")),
                &[],
                &mut stderr,
                &never
            ),
            None
        );
        assert_eq!(
            String::from_utf8(stderr).unwrap(),
            "agentrq-workspace: update check failed, running 1.0.0: cannot read the latest release: offline\n"
        );
        let mut again = Vec::new();
        assert_eq!(
            auto_update(
                &updater(dir.path(), "ab", Some("linux/arm64")),
                &[],
                &mut again,
                &never
            ),
            None
        );
        assert!(again.is_empty(), "checked once an hour");
    }

    #[test]
    fn runs_the_command_again_on_the_new_build() {
        use crate::update::manifest::tests::{keys, signed, to_json};
        let (signing, public) = keys();
        let manifest = signed(
            &signing,
            "1.1.0",
            &[("linux/arm64", "https://dl.test/bin", b"new")],
        );
        let web = Web(to_json(&manifest));
        let dir = tempfile::tempdir().unwrap();
        std::fs::write(dir.path().join("bin"), b"old").unwrap();
        let self_test = |_: &Path| Ok("1.1.0".to_owned());
        let updater = Updater {
            manifests: &web,
            downloads: &web,
            self_test: &self_test,
            ..updater(dir.path(), &public, Some("linux/arm64"))
        };
        let args = vec!["task".to_owned(), "next".to_owned()];
        let seen = std::cell::RefCell::new(Vec::new());
        let relaunch = |exe: &Path, args: &[String]| {
            seen.borrow_mut().push((exe.to_path_buf(), args.to_vec()));
            Ok(7)
        };
        let mut stderr = Vec::new();
        assert_eq!(
            auto_update(&updater, &args, &mut stderr, &relaunch),
            Some(7)
        );
        assert_eq!(
            String::from_utf8(stderr).unwrap(),
            "agentrq-workspace: updated 1.0.0 → 1.1.0\n"
        );
        assert_eq!(
            seen.borrow().as_slice(),
            [(dir.path().join("bin"), args.clone())]
        );

        // Fails to start: the command runs here, on the old code.
        std::fs::remove_dir_all(dir.path().join("cache")).unwrap();
        let mut stderr = Vec::new();
        assert_eq!(auto_update(&updater, &args, &mut stderr, &never), None);
        assert_eq!(
            String::from_utf8(stderr).unwrap(),
            "agentrq-workspace: updated 1.0.0 → 1.1.0\nagentrq-workspace: cannot start 1.1.0, running 1.0.0: not expected\n"
        );
    }

    #[test]
    fn an_up_to_date_check_says_nothing() {
        let dir = tempfile::tempdir().unwrap();
        std::fs::create_dir_all(dir.path().join("cache")).unwrap();
        let now = SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .unwrap()
            .as_secs();
        std::fs::write(
            dir.path().join("cache/update-check.json"),
            format!("{{\"checkedAt\":{now}}}"),
        )
        .unwrap();
        let mut stderr = Vec::new();
        assert_eq!(
            auto_update(
                &updater(dir.path(), "ab", Some("linux/arm64")),
                &[],
                &mut stderr,
                &never
            ),
            None
        );
        assert_eq!(stderr, b"");
    }
}
