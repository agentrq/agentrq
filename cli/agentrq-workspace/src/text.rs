// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! Text given inline, read from a file with `@path`, or piped in with `-`.
//!
//! Task bodies and memories are routinely longer than a shell argument wants
//! to be, so every place that takes prose takes all three.

use std::io::Read;

use crate::error::{Error, Result};

/// Resolve one text argument; `what` names it in an error.
pub fn resolve(value: Option<&str>, stdin: &mut dyn Read, what: &str) -> Result<Option<String>> {
    let Some(value) = value else {
        return Ok(None);
    };
    if value == "-" {
        let mut text = String::new();
        stdin
            .read_to_string(&mut text)
            .map_err(|err| Error::usage(format!("cannot read {what} from stdin: {err}")))?;
        return Ok(Some(text));
    }
    if let Some(path) = value.strip_prefix('@') {
        return std::fs::read_to_string(path)
            .map(Some)
            .map_err(|err| Error::usage(format!("cannot read {what} from {path}: {err}")));
    }
    Ok(Some(value.to_owned()))
}

/// Refuse a command that reads more than one input from stdin: the first
/// read would take all of it.
pub fn one_stdin(inputs: &[(&str, Option<&str>)]) -> Result<()> {
    let piped: Vec<&str> = inputs
        .iter()
        .filter(|(_, value)| *value == Some("-"))
        .map(|(name, _)| *name)
        .collect();
    if piped.len() > 1 {
        return Err(Error::usage(format!(
            "only one input can come from stdin (-): {} both ask for it",
            piped.join(" and ")
        )));
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    struct Broken;
    impl Read for Broken {
        fn read(&mut self, _: &mut [u8]) -> std::io::Result<usize> {
            Err(std::io::Error::other("closed"))
        }
    }

    #[test]
    fn reads_inline_files_and_stdin() {
        let mut stdin: &[u8] = b"piped";
        assert_eq!(resolve(None, &mut stdin, "x").unwrap(), None);
        assert_eq!(
            resolve(Some("plain"), &mut stdin, "x").unwrap().as_deref(),
            Some("plain")
        );
        assert_eq!(
            resolve(Some("-"), &mut stdin, "x").unwrap().as_deref(),
            Some("piped")
        );
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("body.md");
        std::fs::write(&path, "from file").unwrap();
        let at = format!("@{}", path.display());
        assert_eq!(
            resolve(Some(&at), &mut stdin, "x").unwrap().as_deref(),
            Some("from file")
        );
    }

    #[test]
    fn explains_what_it_could_not_read() {
        let mut stdin: &[u8] = b"";
        let err = resolve(Some("@/no/such.md"), &mut stdin, "the task body")
            .unwrap_err()
            .to_string();
        assert!(
            err.starts_with("cannot read the task body from /no/such.md: "),
            "{err}"
        );
        let err = resolve(Some("-"), &mut Broken, "the ui")
            .unwrap_err()
            .to_string();
        assert_eq!(err, "cannot read the ui from stdin: closed");
    }

    #[test]
    fn only_one_input_may_be_piped() {
        assert!(
            one_stdin(&[
                ("the text", Some("-")),
                ("--ui", Some("@c.json")),
                ("--x", None)
            ])
            .is_ok()
        );
        assert_eq!(
            one_stdin(&[("the text", Some("-")), ("--ui", Some("-"))])
                .unwrap_err()
                .to_string(),
            "only one input can come from stdin (-): the text and --ui both ask for it"
        );
    }
}
