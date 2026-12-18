// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! Paths, resolved the way agentrq-ws printed them.

use std::path::{Component, Path, PathBuf};

/// `path` made absolute against `cwd` and normalised lexically: `.` dropped,
/// `..` taking off the segment before it, as Node's `path.resolve` does. The
/// file system is not consulted, so a path that does not exist yet resolves.
pub fn absolute(cwd: &Path, path: &Path) -> PathBuf {
    let joined = cwd.join(path);
    let mut out = PathBuf::new();
    for component in joined.components() {
        match component {
            Component::CurDir => {}
            Component::ParentDir => {
                out.pop();
            }
            other => out.push(other),
        }
    }
    out
}

/// Where this client keeps what it caches: the update check's state.
///
/// `XDG_CACHE_HOME`, then `~/Library/Caches` on macOS, `%LOCALAPPDATA%` on
/// Windows and `~/.cache` elsewhere. `None` when the environment names no home
/// at all, and then nothing is cached.
pub fn cache_dir(env: &dyn Fn(&str) -> Option<String>) -> Option<PathBuf> {
    let set = |name: &str| {
        env(name)
            .filter(|value| !value.is_empty())
            .map(PathBuf::from)
    };
    let base = set("XDG_CACHE_HOME").or_else(|| platform_cache(&set))?;
    Some(base.join("agentrq-workspace"))
}

#[cfg(target_os = "macos")]
fn platform_cache(set: &dyn Fn(&str) -> Option<PathBuf>) -> Option<PathBuf> {
    set("HOME").map(|home| home.join("Library/Caches"))
}

#[cfg(windows)]
fn platform_cache(set: &dyn Fn(&str) -> Option<PathBuf>) -> Option<PathBuf> {
    set("LOCALAPPDATA")
}

#[cfg(not(any(target_os = "macos", windows)))]
fn platform_cache(set: &dyn Fn(&str) -> Option<PathBuf>) -> Option<PathBuf> {
    set("HOME").map(|home| home.join(".cache"))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn resolves_like_node_path_resolve() {
        let cwd = Path::new("/work/space");
        assert_eq!(
            absolute(cwd, Path::new("out/./a.txt")),
            Path::new("/work/space/out/a.txt")
        );
        assert_eq!(absolute(cwd, Path::new("../x")), Path::new("/work/x"));
        assert_eq!(absolute(cwd, Path::new("/abs/../y")), Path::new("/y"));
        assert_eq!(absolute(cwd, Path::new("")), Path::new("/work/space"));
        assert_eq!(absolute(Path::new("."), Path::new("a")), Path::new("a"));
    }

    #[test]
    fn caches_under_xdg_then_the_platform_default() {
        let xdg = |name: &str| (name == "XDG_CACHE_HOME").then(|| "/xdg".to_owned());
        assert_eq!(
            cache_dir(&xdg),
            Some(PathBuf::from("/xdg/agentrq-workspace"))
        );
        let nothing = |_: &str| None;
        assert_eq!(cache_dir(&nothing), None);
        let empty = |_: &str| Some(String::new());
        assert_eq!(cache_dir(&empty), None);
        let home = |name: &str| matches!(name, "HOME" | "LOCALAPPDATA").then(|| "/h".to_owned());
        let dir = cache_dir(&home).unwrap();
        assert!(dir.starts_with("/h"), "{}", dir.display());
        assert!(dir.ends_with("agentrq-workspace"), "{}", dir.display());
    }
}
