// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! A signed release manifest, in agentrqd's format, checked the way agentrqd
//! checks its own.
//!
//! Nothing is downloaded that this module has not verified: every path to an
//! artefact goes through [`Manifest::artifact_for`], which checks the
//! signature first.

use std::collections::BTreeMap;
use std::fmt::Write as _;

use ed25519_dalek::{Signature, VerifyingKey};
use serde::Deserialize;

/// One platform's build.
#[derive(Debug, Clone, Default, PartialEq, Eq, Deserialize)]
#[serde(default)]
pub struct Artifact {
    /// Where it is downloaded from, https only.
    pub url: String,
    /// Its sha256, hex: always required.
    pub sha256: String,
    /// Its size in bytes; 0 when the manifest does not say.
    pub size: i64,
}

/// A release: its version, a build per `goos/goarch`, and a signature over
/// both.
#[derive(Debug, Clone, Default, PartialEq, Eq, Deserialize)]
#[serde(default)]
pub struct Manifest {
    /// The release's version, without a `v`.
    pub version: String,
    /// The builds, keyed `goos/goarch`; `None` when the manifest has none.
    pub artifacts: Option<BTreeMap<String, Artifact>>,
    /// ed25519 over [`Manifest::signed_bytes`], hex.
    pub signature: String,
}

impl Manifest {
    /// Parse a manifest from JSON.
    pub fn parse(body: &[u8]) -> Result<Self, String> {
        serde_json::from_slice(body)
            .map_err(|err| format!("the release manifest is not valid JSON: {err}"))
    }

    /// Exactly the bytes the signature covers: what Go's `json.Marshal` makes
    /// of `{version, artifacts}`, because a Go program signs them.
    ///
    /// Rebuilt from the parsed fields rather than taken from the response, so
    /// whitespace, key order or a field a newer publisher adds cannot make
    /// what was verified differ from what is then used.
    pub fn signed_bytes(&self) -> Vec<u8> {
        let mut out = String::from("{\"version\":");
        go_string(&mut out, &self.version);
        out.push_str(",\"artifacts\":");
        match &self.artifacts {
            None => out.push_str("null"),
            Some(artifacts) => {
                out.push('{');
                for (i, (platform, artifact)) in artifacts.iter().enumerate() {
                    if i > 0 {
                        out.push(',');
                    }
                    go_string(&mut out, platform);
                    out.push_str(":{\"url\":");
                    go_string(&mut out, &artifact.url);
                    out.push_str(",\"sha256\":");
                    go_string(&mut out, &artifact.sha256);
                    if artifact.size != 0 {
                        let _ = write!(out, ",\"size\":{}", artifact.size);
                    }
                    out.push('}');
                }
                out.push('}');
            }
        }
        out.push('}');
        out.into_bytes()
    }

    /// Check the signature against `key`, the release key in hex.
    pub fn verify(&self, key: &str) -> Result<(), String> {
        if key.is_empty() {
            return Err("this build has no release key and cannot update itself".into());
        }
        let key = hex::decode(key)
            .ok()
            .and_then(|bytes| <[u8; 32]>::try_from(bytes).ok())
            .and_then(|bytes| VerifyingKey::from_bytes(&bytes).ok())
            .ok_or("the release key is not a usable ed25519 public key")?;
        if self.signature.is_empty() {
            return Err("the release manifest is not signed".into());
        }
        let bad = || "the release manifest's signature does not verify".to_owned();
        let signature = hex::decode(&self.signature)
            .ok()
            .and_then(|bytes| Signature::from_slice(&bytes).ok())
            .ok_or_else(bad)?;
        key.verify_strict(&self.signed_bytes(), &signature)
            .map_err(|_| bad())
    }

    /// The build for `platform`, once the manifest is verified: there is no
    /// way to an artefact that does not check the signature first.
    pub fn artifact_for(&self, key: &str, platform: &str) -> Result<&Artifact, String> {
        self.verify(key)?;
        if parse_version(&self.version).is_none() {
            return Err(format!("unusable version string: {:?}", self.version));
        }
        let artifact = self
            .artifacts
            .as_ref()
            .and_then(|artifacts| artifacts.get(platform))
            .ok_or_else(|| format!("the release has nothing for this platform: {platform}"))?;
        if artifact.sha256.is_empty() {
            return Err("the release names no checksum for this platform".into());
        }
        if hex::decode(&artifact.sha256).map_or(true, |sum| sum.len() != 32) {
            return Err(format!(
                "the release names no checksum for this platform: {:?} is not a sha256",
                artifact.sha256
            ));
        }
        // The checksum is what protects the file; https is required anyway,
        // because a download in the clear tells every network on the way
        // which version this machine is about to run.
        let host = artifact
            .url
            .trim()
            .strip_prefix("https://")
            .map(|rest| rest.split(['/', '?', '#']).next().unwrap_or_default());
        if host.is_none_or(str::is_empty) {
            return Err(format!(
                "a release must be fetched over https: {:?}",
                artifact.url
            ));
        }
        Ok(artifact)
    }
}

/// Write `text` as Go's `encoding/json` writes a string: `<`, `>`, `&`,
/// U+2028 and U+2029 escaped, other control characters as `\u00XX` unless
/// they have a short form.
fn go_string(out: &mut String, text: &str) {
    out.push('"');
    for c in text.chars() {
        match c {
            '"' => out.push_str("\\\""),
            '\\' => out.push_str("\\\\"),
            '\n' => out.push_str("\\n"),
            '\r' => out.push_str("\\r"),
            '\t' => out.push_str("\\t"),
            '\u{8}' => out.push_str("\\b"),
            '\u{c}' => out.push_str("\\f"),
            '<' | '>' | '&' | '\u{2028}' | '\u{2029}' | '\0'..='\u{1f}' => {
                let _ = write!(out, "\\u{:04x}", u32::from(c));
            }
            c => out.push(c),
        }
    }
    out.push('"');
}

/// A version's three numbers, when it looks like `1.2.3` or `1.2.3-rc.1`.
///
/// The pre-release part is ignored for ordering: this only answers "is there
/// something newer", where taking 1.2.3-rc1 for 1.2.3 is close enough and
/// never wrong in the dangerous direction.
pub fn parse_version(version: &str) -> Option<[u64; 3]> {
    let (base, pre) = match version.split_once('-') {
        Some((base, pre)) => (base, Some(pre)),
        None => (version, None),
    };
    if pre.is_some_and(|pre| {
        pre.is_empty() || !pre.chars().all(|c| c.is_ascii_alphanumeric() || c == '.')
    }) {
        return None;
    }
    let mut parts = base.split('.');
    let mut numbers = [0; 3];
    for number in &mut numbers {
        let part = parts
            .next()
            .filter(|part| !part.is_empty() && part.bytes().all(|b| b.is_ascii_digit()))?;
        *number = part.bytes().fold(0u64, |n, digit| {
            n.saturating_mul(10).saturating_add(u64::from(digit - b'0'))
        });
    }
    parts.next().is_none().then_some(numbers)
}

/// Whether `offered` is later than `current`. A version that cannot be read
/// is not newer: the alternative is a binary that replaces itself because it
/// could not read its own version.
pub fn newer(current: &str, offered: &str) -> bool {
    match (parse_version(current), parse_version(offered)) {
        (Some(current), Some(offered)) => offered > current,
        _ => false,
    }
}

#[cfg(test)]
pub(crate) mod tests {
    use super::*;
    use ed25519_dalek::{Signer, SigningKey};

    /// A key pair for tests: the signing key and the public key, hex.
    pub fn keys() -> (SigningKey, String) {
        let signing = SigningKey::from_bytes(&[7; 32]);
        let public = hex::encode(signing.verifying_key().as_bytes());
        (signing, public)
    }

    /// A manifest for `version` with one artefact per (platform, url, bytes),
    /// signed with `signing`.
    pub fn signed(signing: &SigningKey, version: &str, builds: &[(&str, &str, &[u8])]) -> Manifest {
        use sha2::Digest;
        let artifacts = builds
            .iter()
            .map(|(platform, url, bytes)| {
                let artifact = Artifact {
                    url: (*url).to_owned(),
                    sha256: hex::encode(sha2::Sha256::digest(bytes)),
                    size: i64::try_from(bytes.len()).unwrap_or_default(),
                };
                ((*platform).to_owned(), artifact)
            })
            .collect();
        let mut manifest = Manifest {
            version: version.into(),
            artifacts: Some(artifacts),
            signature: String::new(),
        };
        manifest.signature = hex::encode(signing.sign(&manifest.signed_bytes()).to_bytes());
        manifest
    }

    /// The manifest as the release serves it.
    pub fn to_json(manifest: &Manifest) -> Vec<u8> {
        let artifacts: serde_json::Map<String, serde_json::Value> = manifest
            .artifacts
            .iter()
            .flatten()
            .map(|(k, a)| {
                (
                    k.clone(),
                    serde_json::json!({"url": a.url, "sha256": a.sha256, "size": a.size}),
                )
            })
            .collect();
        serde_json::json!({"version": manifest.version, "artifacts": artifacts, "signature": manifest.signature})
            .to_string()
            .into_bytes()
    }

    #[test]
    fn signs_the_bytes_go_would_marshal() {
        // From `go run` (go1.27) marshalling the same struct and values.
        let manifest = Manifest {
            version: "1.2.3".into(),
            artifacts: Some(BTreeMap::from([
                (
                    "z/b".into(),
                    Artifact {
                        url: "a<b>&c\u{2028}\u{2029}\u{8}\u{c}\n\r\t\u{1}\u{1f}\"\\/é\u{7f}".into(),
                        sha256: "x".into(),
                        size: -5,
                    },
                ),
                (
                    "a/b".into(),
                    Artifact {
                        url: "u".into(),
                        sha256: "s".into(),
                        size: 0,
                    },
                ),
                (
                    "A/b".into(),
                    Artifact {
                        url: "u".into(),
                        sha256: "s".into(),
                        size: 7,
                    },
                ),
            ])),
            signature: String::new(),
        };
        let expected = "{\"version\":\"1.2.3\",\"artifacts\":{\"A/b\":{\"url\":\"u\",\"sha256\":\"s\",\"size\":7},\
                        \"a/b\":{\"url\":\"u\",\"sha256\":\"s\"},\"z/b\":{\"url\":\"a\\u003cb\\u003e\\u0026c\\u2028\\u2029\\b\\f\\n\\r\\t\\u0001\\u001f\\\"\\\\/é\u{7f}\",\
                        \"sha256\":\"x\",\"size\":-5}}}";
        assert_eq!(
            String::from_utf8(manifest.signed_bytes()).unwrap(),
            expected
        );
        let empty = Manifest {
            version: "1.2.3".into(),
            ..Manifest::default()
        };
        assert_eq!(
            empty.signed_bytes(),
            b"{\"version\":\"1.2.3\",\"artifacts\":null}"
        );
    }

    #[test]
    fn verifies_a_signed_manifest_and_hands_out_its_artifact() {
        let (signing, public) = keys();
        let manifest = signed(
            &signing,
            "1.2.3",
            &[("linux/arm64", "https://github.com/x", b"bin")],
        );
        let parsed = Manifest::parse(&to_json(&manifest)).unwrap();
        assert_eq!(parsed, manifest);
        assert_eq!(
            parsed.artifact_for(&public, "linux/arm64").unwrap().url,
            "https://github.com/x"
        );
        assert_eq!(
            parsed.artifact_for(&public, "darwin/arm64").unwrap_err(),
            "the release has nothing for this platform: darwin/arm64"
        );
    }

    #[test]
    fn refuses_whatever_does_not_verify() {
        let (signing, public) = keys();
        let manifest = signed(
            &signing,
            "1.2.3",
            &[("linux/arm64", "https://github.com/x", b"bin")],
        );
        assert_eq!(
            manifest.verify("").unwrap_err(),
            "this build has no release key and cannot update itself"
        );
        assert_eq!(
            manifest.verify("zz").unwrap_err(),
            "the release key is not a usable ed25519 public key"
        );
        assert_eq!(
            manifest.verify("abcd").unwrap_err(),
            "the release key is not a usable ed25519 public key"
        );
        let unsigned = Manifest {
            signature: String::new(),
            ..manifest.clone()
        };
        assert_eq!(
            unsigned.verify(&public).unwrap_err(),
            "the release manifest is not signed"
        );
        let garbled = Manifest {
            signature: "nothex".into(),
            ..manifest.clone()
        };
        assert_eq!(
            garbled.verify(&public).unwrap_err(),
            "the release manifest's signature does not verify"
        );
        let tampered = Manifest {
            version: "9.9.9".into(),
            ..manifest.clone()
        };
        assert_eq!(
            tampered.verify(&public).unwrap_err(),
            "the release manifest's signature does not verify"
        );
        let other = SigningKey::from_bytes(&[8; 32]);
        let foreign = signed(
            &other,
            "1.2.3",
            &[("linux/arm64", "https://github.com/x", b"bin")],
        );
        assert!(foreign.verify(&public).is_err());
        assert!(
            Manifest::parse(b"{")
                .unwrap_err()
                .starts_with("the release manifest is not valid JSON: ")
        );
    }

    #[test]
    fn refuses_a_verified_manifest_that_is_unusable() {
        let (signing, public) = keys();
        let bad_version = signed(
            &signing,
            "1.2",
            &[("linux/arm64", "https://github.com/x", b"bin")],
        );
        assert_eq!(
            bad_version
                .artifact_for(&public, "linux/arm64")
                .unwrap_err(),
            "unusable version string: \"1.2\""
        );

        let resign = |edit: &dyn Fn(&mut Artifact)| {
            let mut manifest = signed(
                &signing,
                "1.2.3",
                &[("linux/arm64", "https://github.com/x", b"bin")],
            );
            manifest
                .artifacts
                .as_mut()
                .and_then(|a| a.get_mut("linux/arm64"))
                .map(edit);
            manifest.signature = hex::encode(signing.sign(&manifest.signed_bytes()).to_bytes());
            manifest.artifact_for(&public, "linux/arm64").map(|_| ())
        };
        assert_eq!(
            resign(&|a| a.sha256.clear()).unwrap_err(),
            "the release names no checksum for this platform"
        );
        assert_eq!(
            resign(&|a| a.sha256 = "abcd".into()).unwrap_err(),
            "the release names no checksum for this platform: \"abcd\" is not a sha256"
        );
        assert_eq!(
            resign(&|a| a.url = "http://github.com/x".into()).unwrap_err(),
            "a release must be fetched over https: \"http://github.com/x\""
        );
        assert!(resign(&|a| a.url = "https:///x".into()).is_err());
        assert!(resign(&|a| a.url = " https://h ".into()).is_ok());
    }

    #[test]
    fn reads_and_orders_versions() {
        assert_eq!(parse_version("1.22.3"), Some([1, 22, 3]));
        assert_eq!(parse_version("1.2.3-rc.1"), Some([1, 2, 3]));
        for bad in [
            "",
            "1.2",
            "1.2.3.4",
            "v1.2.3",
            "1.2.3-",
            "1.2.3-r_c",
            "1..3",
            "1.2.x",
        ] {
            assert_eq!(parse_version(bad), None, "{bad}");
        }
        assert!(newer("0.9.0", "0.10.0"));
        assert!(newer("0.27.7", "1.0.0"));
        assert!(!newer("0.27.7", "0.27.7"));
        assert!(!newer("0.27.7-rc1", "0.27.7"));
        assert!(!newer("0.28.0", "0.27.9"));
        assert!(!newer("dev", "9.9.9"));
        assert!(!newer("1.0.0", "next"));
    }
}
