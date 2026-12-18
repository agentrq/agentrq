// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! Which workspace server to talk to: the nearest `.mcp.json`, or the
//! environment.

use std::path::{Path, PathBuf};

use serde_json::{Map, Value};

use crate::error::{Error, Result};

/// The file AgentRQ writes into a workspace's folder.
pub const CONFIG_FILENAME: &str = ".mcp.json";

/// The name AgentRQ gives the workspace's server in the `.mcp.json` it writes.
const WORKSPACE_SERVER: &str = "agentrq-workspace";

/// A workspace server, ready to connect to.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Server {
    /// Its name in `.mcp.json`, or `env`.
    pub name: String,
    /// Its MCP endpoint, which may carry the workspace's token.
    pub url: String,
    /// Headers to send with every request, in the file's order.
    pub headers: Vec<(String, String)>,
}

/// How to find the server: what the command line and the environment say.
#[derive(Debug, Clone)]
pub struct Lookup<'a> {
    /// The working directory, where the search for `.mcp.json` starts.
    pub cwd: &'a Path,
    /// `--config`: a path to an `.mcp.json`.
    pub config_path: Option<&'a str>,
    /// `--server`: which server in it.
    pub server_name: Option<&'a str>,
    /// `AGENTRQ_WS_URL`: a URL that replaces the file altogether.
    pub env_url: Option<&'a str>,
    /// `AGENTRQ_WS_SERVER`: which server, when `--server` is not given.
    pub env_server: Option<&'a str>,
}

/// Walk up from `start` looking for a `.mcp.json`.
///
/// An agent's working directory is often below the one holding the config,
/// so stopping at the first level would refuse to work from exactly the places
/// people run it from.
pub fn find_config_file(start: &Path) -> Option<PathBuf> {
    start
        .ancestors()
        .map(|dir| dir.join(CONFIG_FILENAME))
        .find(|candidate| candidate.is_file())
}

/// Pick which server in an `.mcp.json` is the workspace.
///
/// One entry is unambiguous. With several, `agentrq-workspace` is the
/// workspace: a supervisor's folder also holds `agentrq`, the account's
/// server. Failing that, a single name containing `agentrq` is the hint, and
/// anything still ambiguous is an error that lists the names: connecting to the
/// wrong server would act on the wrong workspace.
pub fn select_server<'a>(
    servers: &'a Map<String, Value>,
    requested: Option<&str>,
) -> Result<&'a str> {
    let names: Vec<&str> = servers.keys().map(String::as_str).collect();
    if names.is_empty() {
        return Err(Error::usage(format!(
            "no servers defined in {CONFIG_FILENAME}"
        )));
    }
    if let Some(requested) = requested {
        return names
            .iter()
            .copied()
            .find(|name| *name == requested)
            .ok_or_else(|| {
                Error::usage(format!(
                    "no server named \"{requested}\" in {CONFIG_FILENAME} (have: {})",
                    names.join(", ")
                ))
            });
    }
    if let [only] = names.as_slice() {
        return Ok(only);
    }
    if let Some(workspace) = names.iter().copied().find(|name| *name == WORKSPACE_SERVER) {
        return Ok(workspace);
    }
    let agentrq: Vec<&str> = names
        .iter()
        .copied()
        .filter(|name| name.to_ascii_lowercase().contains("agentrq"))
        .collect();
    if let [only] = agentrq.as_slice() {
        return Ok(only);
    }
    Err(Error::usage(format!(
        "{CONFIG_FILENAME} defines several servers ({}); choose one with --server <name>",
        names.join(", ")
    )))
}

/// Resolve the workspace endpoint.
///
/// `AGENTRQ_WS_URL` wins outright, so the client can be pointed somewhere with
/// no config file at all. Otherwise the workspace's own `.mcp.json` gives the
/// URL and its embedded token.
pub fn resolve_server(lookup: &Lookup<'_>) -> Result<Server> {
    if let Some(url) = lookup.env_url.filter(|url| !url.is_empty()) {
        return Ok(Server {
            name: lookup.server_name.unwrap_or("env").to_owned(),
            url: url.to_owned(),
            headers: Vec::new(),
        });
    }

    let path = match lookup.config_path {
        Some(path) => crate::paths::absolute(lookup.cwd, Path::new(path)),
        None => find_config_file(lookup.cwd).ok_or_else(|| {
            Error::usage(format!(
                "no {CONFIG_FILENAME} found in {} or any parent directory.\n\
                 Run agentrq-workspace from a workspace directory, or set AGENTRQ_WS_URL.",
                crate::paths::absolute(lookup.cwd, Path::new("")).display()
            ))
        })?,
    };
    let shown = path.display();

    let raw = std::fs::read_to_string(&path)
        .map_err(|err| Error::usage(format!("cannot read {shown}: {err}")))?;
    // serde_json names the line and column, never the text around the
    // mistake, which could be the token.
    let parsed: Value = serde_json::from_str(&raw)
        .map_err(|err| Error::usage(format!("{shown} is not valid JSON: {err}")))?;

    let empty = Map::new();
    let servers = parsed
        .get("mcpServers")
        .and_then(Value::as_object)
        .unwrap_or(&empty);
    let name = select_server(servers, lookup.server_name.or(lookup.env_server))?;
    let entry = &servers[name];
    let Some(url) = entry
        .get("url")
        .and_then(Value::as_str)
        .filter(|url| !url.is_empty())
    else {
        return Err(Error::usage(format!(
            "server \"{name}\" in {shown} has no url. \
             agentrq-workspace speaks HTTP to a workspace server; stdio servers are not supported."
        )));
    };
    let headers = entry
        .get("headers")
        .and_then(Value::as_object)
        .map(|headers| {
            headers
                .iter()
                .map(|(key, value)| {
                    let value = value
                        .as_str()
                        .map_or_else(|| value.to_string(), str::to_owned);
                    (key.clone(), value)
                })
                .collect()
        })
        .unwrap_or_default();
    Ok(Server {
        name: name.to_owned(),
        url: url.to_owned(),
        headers,
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    fn servers(value: &Value) -> &Map<String, Value> {
        value.as_object().unwrap()
    }

    #[test]
    fn finds_the_nearest_config_upwards_or_none() {
        let dir = tempfile::tempdir().unwrap();
        let deep = dir.path().join("a/b");
        std::fs::create_dir_all(&deep).unwrap();
        assert_eq!(find_config_file(&deep), None);
        std::fs::write(dir.path().join(CONFIG_FILENAME), "{}").unwrap();
        assert_eq!(
            find_config_file(&deep),
            Some(dir.path().join(CONFIG_FILENAME))
        );
        // A directory by that name is not a config.
        std::fs::create_dir(deep.join(CONFIG_FILENAME)).unwrap();
        assert_eq!(
            find_config_file(&deep),
            Some(dir.path().join(CONFIG_FILENAME))
        );
    }

    #[test]
    fn selects_the_workspace_among_several_servers() {
        let one = json!({"x": {}});
        assert_eq!(select_server(servers(&one), None).unwrap(), "x");
        let supervisor = json!({"agentrq": {}, "agentrq-workspace": {}});
        assert_eq!(
            select_server(servers(&supervisor), None).unwrap(),
            "agentrq-workspace"
        );
        let hinted = json!({"github": {}, "AgentRQ-dev": {}});
        assert_eq!(
            select_server(servers(&hinted), None).unwrap(),
            "AgentRQ-dev"
        );
        assert_eq!(
            select_server(servers(&supervisor), Some("agentrq")).unwrap(),
            "agentrq"
        );
    }

    #[test]
    fn refuses_to_guess() {
        let none = json!({});
        assert_eq!(
            select_server(servers(&none), None).unwrap_err().to_string(),
            "no servers defined in .mcp.json"
        );
        let many = json!({"a": {}, "b": {}});
        assert_eq!(
            select_server(servers(&many), None).unwrap_err().to_string(),
            ".mcp.json defines several servers (a, b); choose one with --server <name>"
        );
        assert_eq!(
            select_server(servers(&many), Some("c"))
                .unwrap_err()
                .to_string(),
            "no server named \"c\" in .mcp.json (have: a, b)"
        );
    }

    fn at(cwd: &Path) -> Lookup<'_> {
        Lookup {
            cwd,
            config_path: None,
            server_name: None,
            env_url: None,
            env_server: None,
        }
    }

    fn write_config(dir: &Path, body: &str) {
        std::fs::write(dir.join(CONFIG_FILENAME), body).unwrap();
    }

    #[test]
    fn resolves_the_url_and_headers_from_the_file() {
        let dir = tempfile::tempdir().unwrap();
        write_config(
            dir.path(),
            r#"{"mcpServers":{"agentrq-workspace":{"url":"https://x.test/mcp","headers":{"Authorization":"Bearer t","X-N":3}}}}"#,
        );
        let server = resolve_server(&at(dir.path())).unwrap();
        assert_eq!(server.name, "agentrq-workspace");
        assert_eq!(server.url, "https://x.test/mcp");
        assert_eq!(
            server.headers,
            [
                ("Authorization".to_owned(), "Bearer t".to_owned()),
                ("X-N".to_owned(), "3".to_owned())
            ]
        );
    }

    #[test]
    fn the_environment_url_wins_and_names_the_server_env() {
        let lookup = Lookup {
            env_url: Some("https://env.test/mcp"),
            ..at(Path::new("/nowhere"))
        };
        let server = resolve_server(&lookup).unwrap();
        assert_eq!(
            (server.name.as_str(), server.url.as_str()),
            ("env", "https://env.test/mcp")
        );
        let named = resolve_server(&Lookup {
            server_name: Some("mine"),
            ..lookup
        })
        .unwrap();
        assert_eq!(named.name, "mine");
        assert_eq!(named.headers, []);
    }

    #[test]
    fn an_explicit_config_and_the_environment_server_name_are_honoured() {
        let dir = tempfile::tempdir().unwrap();
        std::fs::create_dir(dir.path().join("other")).unwrap();
        std::fs::write(
            dir.path().join("other/custom.json"),
            r#"{"mcpServers":{"a":{"url":"https://a.test"},"b":{"url":"https://b.test"}}}"#,
        )
        .unwrap();
        let lookup = Lookup {
            config_path: Some("other/custom.json"),
            env_server: Some("b"),
            ..at(dir.path())
        };
        let server = resolve_server(&lookup).unwrap();
        assert_eq!(server.url, "https://b.test");
        assert_eq!(server.headers, []);
        let flag_wins = resolve_server(&Lookup {
            server_name: Some("a"),
            ..lookup
        })
        .unwrap();
        assert_eq!(flag_wins.url, "https://a.test");
    }

    #[test]
    fn explains_every_way_the_file_can_be_wrong() {
        let dir = tempfile::tempdir().unwrap();
        let lookup = at(dir.path());
        let missing = resolve_server(&lookup).unwrap_err().to_string();
        assert!(missing.starts_with("no .mcp.json found in "), "{missing}");
        assert!(missing.ends_with("or set AGENTRQ_WS_URL."), "{missing}");

        let unreadable = resolve_server(&Lookup {
            config_path: Some("absent.json"),
            ..lookup.clone()
        })
        .unwrap_err()
        .to_string();
        assert!(unreadable.starts_with("cannot read "), "{unreadable}");

        write_config(
            dir.path(),
            "{\"mcpServers\": {\"x\": {\"url\": \"https://x?token=secret\"},}",
        );
        let bad = resolve_server(&lookup).unwrap_err().to_string();
        assert!(bad.contains("is not valid JSON: "), "{bad}");
        assert!(!bad.contains("secret"), "{bad}");

        write_config(dir.path(), r#"{"mcpServers":{"x":{"command":"npx"}}}"#);
        let stdio = resolve_server(&lookup).unwrap_err().to_string();
        assert!(stdio.starts_with("server \"x\" in "), "{stdio}");
        assert!(
            stdio.ends_with("stdio servers are not supported."),
            "{stdio}"
        );

        write_config(dir.path(), r#"{"other": 1}"#);
        assert_eq!(
            resolve_server(&lookup).unwrap_err().to_string(),
            "no servers defined in .mcp.json"
        );
    }
}
