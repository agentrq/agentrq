// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! What this build is, stamped in when it is built.

/// The version: the release tag a release build is stamped with, else the
/// crate's own `0.0.0`, which no release is older than.
pub const VERSION: &str = match option_env!("AGENTRQ_WORKSPACE_VERSION") {
    Some(version) => version,
    None => env!("CARGO_PKG_VERSION"),
};

/// The ed25519 public key that signs release manifests, hex: the one
/// agentrqd's releases are signed with.
///
/// Empty unless a release build stamps it in, and that default is the point: a
/// build nobody gave a key to never replaces itself, because a check with
/// nothing to check against would only look like one.
pub const RELEASE_KEY: &str = match option_env!("AGENTRQ_WORKSPACE_RELEASE_KEY") {
    Some(key) => key,
    None => "",
};

/// This machine as release artefacts name it, Go style: `linux/amd64`.
pub fn platform() -> Option<(&'static str, &'static str)> {
    platform_of(std::env::consts::OS, std::env::consts::ARCH)
}

/// The Go names of a Rust `os` and `arch`, for the platforms a release builds.
pub fn platform_of(os: &str, arch: &str) -> Option<(&'static str, &'static str)> {
    let os = match os {
        "linux" => "linux",
        "macos" => "darwin",
        "windows" => "windows",
        _ => return None,
    };
    let arch = match arch {
        "x86_64" => "amd64",
        "aarch64" => "arm64",
        _ => return None,
    };
    Some((os, arch))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn names_platforms_the_way_releases_do() {
        assert_eq!(platform_of("linux", "x86_64"), Some(("linux", "amd64")));
        assert_eq!(platform_of("macos", "aarch64"), Some(("darwin", "arm64")));
        assert_eq!(platform_of("windows", "x86_64"), Some(("windows", "amd64")));
        assert_eq!(platform_of("freebsd", "x86_64"), None);
        assert_eq!(platform_of("linux", "riscv64"), None);
        assert!(platform().is_some());
        assert_ne!(VERSION, "");
    }
}
