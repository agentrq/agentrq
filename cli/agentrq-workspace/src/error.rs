// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! What can go wrong running a command, and how it reaches the person.

/// A failure that ends a command with a one-line message and exit code 1.
///
/// Neither kind prints a stack: a missing `.mcp.json` is not a crash, and
/// showing somebody a trace for one teaches them to ignore traces.
#[derive(Debug, thiserror::Error, PartialEq, Eq)]
pub enum Error {
    /// How the command was invoked or configured, or a local file it named.
    #[error("{0}")]
    Usage(String),
    /// The workspace server's refusal or failure, as HTTP or as a tool result.
    #[error("{message}")]
    Server {
        /// What the server said, with any `token` value hidden.
        message: String,
        /// The HTTP status, when the failure was one.
        status: Option<u16>,
    },
}

impl Error {
    /// A usage error.
    pub fn usage(message: impl Into<String>) -> Self {
        Self::Usage(message.into())
    }

    /// A server error. The server's URL carries its token, and a proxy's error
    /// page may quote that URL, so the token is hidden here rather than where
    /// each one is raised.
    pub fn server(message: &str, status: Option<u16>) -> Self {
        Self::Server {
            message: redact_token(message),
            status,
        }
    }

    /// Whether the server no longer knows the session: a restart, a deploy, or
    /// one idle past its time. The 404 comes before the call runs, so sending
    /// the call again is safe.
    pub fn is_lost_session(&self) -> bool {
        matches!(self, Self::Server { message, status: Some(404) } if message.to_ascii_lowercase().contains("session"))
    }
}

/// The result of anything that can fail a command.
pub type Result<T, E = Error> = std::result::Result<T, E>;

/// Hide the value of every `token` query parameter in a text, also where a page
/// quotes the URL escaped (`%3Dtoken`, `&amp;token=`).
///
/// Matches `token` followed by `=` or a percent-encoded `=` (`%3D`, `%253D`,
/// any number of `25`s), case-insensitively, and replaces what follows up to
/// `&`, `#` or whitespace.
pub fn redact_token(text: &str) -> String {
    let bytes = text.as_bytes();
    let mut out = String::with_capacity(text.len());
    let mut copied = 0;
    let mut i = 0;
    while i + 5 <= bytes.len() {
        if !bytes[i..i + 5].eq_ignore_ascii_case(b"token") {
            i += 1;
            continue;
        }
        let Some(value_at) = after_equals(bytes, i + 5) else {
            i += 1;
            continue;
        };
        let end = bytes[value_at..]
            .iter()
            .position(|b| matches!(b, b'&' | b'#') || b.is_ascii_whitespace())
            .map_or(bytes.len(), |n| value_at + n);
        if end == value_at {
            i = value_at;
            continue;
        }
        out.push_str(&text[copied..value_at]);
        out.push_str("REDACTED");
        copied = end;
        i = end;
    }
    out.push_str(&text[copied..]);
    out
}

/// Where a value starts after `=` or `%3D` (with any `25`s between) at `at`.
fn after_equals(bytes: &[u8], at: usize) -> Option<usize> {
    match bytes.get(at)? {
        b'=' => Some(at + 1),
        b'%' => {
            let mut j = at + 1;
            while bytes.get(j..j + 2).is_some_and(|pair| pair == b"25") {
                j += 2;
            }
            bytes
                .get(j..j + 2)
                .filter(|pair| pair.eq_ignore_ascii_case(b"3d"))
                .map(|_| j + 2)
        }
        _ => None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn redacts_a_plain_token_parameter() {
        assert_eq!(
            redact_token("GET https://x.test/mcp?token=abc.def&x=1 failed"),
            "GET https://x.test/mcp?token=REDACTED&x=1 failed"
        );
    }

    #[test]
    fn redacts_escaped_and_mixed_case_forms() {
        assert_eq!(
            redact_token("a%3Ftoken%3Dsecret b"),
            "a%3Ftoken%3DREDACTED b"
        );
        assert_eq!(
            redact_token("TOKEN%25253dsecret#frag"),
            "TOKEN%25253dREDACTED#frag"
        );
        assert_eq!(redact_token("&amp;Token=s3cr3t"), "&amp;Token=REDACTED");
    }

    #[test]
    fn leaves_text_without_a_token_value_alone() {
        assert_eq!(redact_token("token= nothing"), "token= nothing");
        assert_eq!(redact_token("tokens are fine"), "tokens are fine");
        assert_eq!(redact_token("token%3"), "token%3");
        assert_eq!(redact_token("token%25"), "token%25");
        assert_eq!(redact_token("tok"), "tok");
        assert_eq!(redact_token(""), "");
    }

    #[test]
    fn redacts_every_occurrence() {
        assert_eq!(
            redact_token("token=a&token=b token=c"),
            "token=REDACTED&token=REDACTED token=REDACTED"
        );
    }

    #[test]
    fn a_server_error_is_redacted_and_a_lost_session_is_recognised() {
        let err = Error::server("HTTP 404: session not found ?token=x", Some(404));
        assert_eq!(
            err.to_string(),
            "HTTP 404: session not found ?token=REDACTED"
        );
        assert!(err.is_lost_session());
        assert!(!Error::server("HTTP 404: no such tool", Some(404)).is_lost_session());
        assert!(!Error::server("Session gone", Some(500)).is_lost_session());
        assert!(!Error::usage("session").is_lost_session());
    }
}
