// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! Running a build: once to test it, and again in place of this one.

use std::io::Read as _;
use std::path::Path;
use std::process::{Command, Stdio};
use std::time::{Duration, Instant};

use super::NO_UPDATE_ENV;

/// How long a new build has to print its version.
const SELF_TEST_TIMEOUT: Duration = Duration::from_secs(10);

/// Mark a file executable: `0755` where that means something.
pub fn make_executable(path: &Path) -> Result<(), String> {
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        std::fs::set_permissions(path, std::fs::Permissions::from_mode(0o755))
            .map_err(|err| format!("cannot make {} executable: {err}", path.display()))?;
    }
    #[cfg(not(unix))]
    let _ = path;
    Ok(())
}

/// Run `binary --version`, with updates off, and return what it printed.
pub fn run_version(binary: &Path) -> Result<String, String> {
    run_version_within(binary, SELF_TEST_TIMEOUT)
}

fn run_version_within(binary: &Path, timeout: Duration) -> Result<String, String> {
    let mut child = Command::new(binary)
        .arg("--version")
        .env(NO_UPDATE_ENV, "1")
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .map_err(|err| err.to_string())?;
    let deadline = Instant::now() + timeout;
    let status = loop {
        // A failed wait is waited out like a slow build: until the deadline.
        if let Ok(Some(status)) = child.try_wait() {
            break status;
        }
        if Instant::now() >= deadline {
            let _ = child.kill();
            let _ = child.wait();
            return Err(format!(
                "it did not answer within {} seconds",
                timeout.as_secs()
            ));
        }
        std::thread::sleep(Duration::from_millis(20));
    };
    let mut printed = String::new();
    let _ = child
        .stdout
        .take()
        .map(|mut stdout| stdout.read_to_string(&mut printed));
    if !status.success() {
        return Err(format!("it exited with {status}"));
    }
    Ok(printed)
}

/// Run the command again on the binary now at `exe`, with updates off, and
/// return its exit code. On Unix the process becomes the new binary, so this
/// returns only if that fails.
pub fn relaunch(exe: &Path, args: &[String]) -> Result<u8, String> {
    let mut command = Command::new(exe);
    command.args(args).env(NO_UPDATE_ENV, "1");
    #[cfg(unix)]
    {
        use std::os::unix::process::CommandExt;
        let err = command.exec();
        Err(err.to_string())
    }
    #[cfg(not(unix))]
    {
        let status = command.status().map_err(|err| err.to_string())?;
        Ok(status
            .code()
            .and_then(|code| u8::try_from(code).ok())
            .unwrap_or(1))
    }
}

#[cfg(test)]
#[cfg(unix)]
mod tests {
    use super::*;

    fn script(dir: &Path, name: &str, body: &str) -> std::path::PathBuf {
        let path = dir.join(name);
        std::fs::write(&path, format!("#!/bin/sh\n{body}\n")).unwrap();
        make_executable(&path).unwrap();
        path
    }

    #[test]
    fn runs_a_build_to_read_its_version() {
        let dir = tempfile::tempdir().unwrap();
        let ok = script(
            dir.path(),
            "ok",
            "[ \"$1\" = --version ] && [ \"$AGENTRQ_WORKSPACE_NO_UPDATE\" = 1 ] && echo 1.2.3",
        );
        assert_eq!(run_version(&ok).unwrap(), "1.2.3\n");
        let fails = script(dir.path(), "fails", "exit 3");
        assert_eq!(
            run_version(&fails).unwrap_err(),
            "it exited with exit status: 3"
        );
        let slow = script(dir.path(), "slow", "exec sleep 5");
        assert_eq!(
            run_version_within(&slow, Duration::from_millis(100)).unwrap_err(),
            "it did not answer within 0 seconds"
        );
        assert!(run_version(&dir.path().join("missing")).is_err());
    }

    #[test]
    fn reports_what_it_cannot_make_executable_or_relaunch() {
        let dir = tempfile::tempdir().unwrap();
        let missing = dir.path().join("missing");
        assert!(
            make_executable(&missing)
                .unwrap_err()
                .starts_with("cannot make ")
        );
        assert!(relaunch(&missing, &[]).is_err());
    }
}
