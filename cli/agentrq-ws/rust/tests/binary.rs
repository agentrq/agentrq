// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! The built binary, end to end: real argv, real streams, real HTTP to a
//! workspace server on localhost that speaks just enough MCP.

#![allow(clippy::unwrap_used, reason = "a panic is the failure report")]

use std::io::Write;
use std::path::Path;
use std::process::{Command, Output, Stdio};
use std::sync::{Arc, Mutex};
use std::thread;

use serde_json::{Value, json};

const BIN: &str = env!("CARGO_BIN_EXE_agentrq-ws");

/// A workspace server on a free port: every tool takes an action and a
/// payload, and a call answers with its own arguments as text.
struct Workspace {
    url: String,
    calls: Arc<Mutex<Vec<Value>>>,
}

impl Workspace {
    fn start() -> Self {
        let server = tiny_http::Server::http("127.0.0.1:0").unwrap();
        let url = format!(
            "http://{}/mcp?token=secret",
            server.server_addr().to_ip().unwrap()
        );
        let calls = Arc::new(Mutex::new(Vec::new()));
        let seen = Arc::clone(&calls);
        thread::spawn(move || {
            for mut request in server.incoming_requests() {
                let mut body = String::new();
                let _ = request.as_reader().read_to_string(&mut body);
                let message: Value = serde_json::from_str(&body).unwrap_or(Value::Null);
                let id = message.get("id").cloned().unwrap_or(Value::Null);
                let header =
                    |name: &str, value: &str| tiny_http::Header::from_bytes(name, value).unwrap();
                let answer = |result: Value| {
                    tiny_http::Response::from_string(
                        json!({"jsonrpc": "2.0", "id": id, "result": result}).to_string(),
                    )
                    .with_header(header("content-type", "application/json"))
                };
                let response = match (request.method(), message["method"].as_str()) {
                    (tiny_http::Method::Delete, _) => tiny_http::Response::from_string(""),
                    (_, Some("initialize")) => answer(json!({"protocolVersion": "2025-06-18"}))
                        .with_header(header("mcp-session-id", "s1")),
                    (_, Some("notifications/initialized")) => {
                        tiny_http::Response::from_string("").with_status_code(202)
                    }
                    (_, Some("tools/list")) => {
                        let tools = ["task", "workspace", "memory"].map(|name| {
                            json!({
                                "name": name,
                                "description": format!("The {name} tool."),
                                "inputSchema": {"type": "object", "properties": {"action": {}, "payload": {}}}
                            })
                        });
                        answer(json!({ "tools": tools }))
                    }
                    (_, Some("tools/call")) => {
                        let arguments = message["params"]["arguments"].clone();
                        seen.lock().unwrap().push(
                            json!({"name": message["params"]["name"], "arguments": arguments}),
                        );
                        if arguments["payload"]["taskId"] == "missing" {
                            answer(
                                json!({"isError": true, "content": [{"type": "text", "text": "no such task"}]}),
                            )
                        } else {
                            answer(
                                json!({"content": [{"type": "text", "text": arguments.to_string()}]}),
                            )
                        }
                    }
                    _ => tiny_http::Response::from_string("not found").with_status_code(404),
                };
                let _ = request.respond(response);
            }
        });
        Self { url, calls }
    }

    fn calls(&self) -> Vec<Value> {
        self.calls.lock().unwrap().clone()
    }
}

fn command(cwd: &Path) -> Command {
    let mut command = Command::new(BIN);
    command
        .current_dir(cwd)
        .env_remove("AGENTRQ_WS_URL")
        .env_remove("AGENTRQ_WS_SERVER")
        .env("XDG_CACHE_HOME", cwd.join("cache"))
        .stdin(Stdio::null());
    command
}

fn run(cwd: &Path, url: Option<&str>, stdin: &str, args: &[&str]) -> Output {
    let mut command = command(cwd);
    if let Some(url) = url {
        command.env("AGENTRQ_WS_URL", url);
    }
    let mut child = command
        .args(args)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .unwrap();
    child
        .stdin
        .take()
        .unwrap()
        .write_all(stdin.as_bytes())
        .unwrap();
    child.wait_with_output().unwrap()
}

fn text(bytes: &[u8]) -> String {
    String::from_utf8_lossy(bytes).into_owned()
}

#[test]
fn prints_its_version_and_help() {
    let dir = tempfile::tempdir().unwrap();
    let version = run(dir.path(), None, "", &["--version"]);
    assert!(version.status.success());
    assert_eq!(
        text(&version.stdout),
        format!("{}\n", env!("CARGO_PKG_VERSION"))
    );
    let help = run(dir.path(), None, "", &[]);
    assert!(text(&help.stdout).starts_with("agentrq-ws 0.0.0 — AgentRQ workspace client"));
}

#[test]
fn runs_commands_against_a_workspace_server() {
    let dir = tempfile::tempdir().unwrap();
    let workspace = Workspace::start();
    let url = Some(workspace.url.as_str());

    let out = run(dir.path(), url, "", &["workspace"]);
    assert_eq!(text(&out.stderr), "");
    assert_eq!(text(&out.stdout), "{\"action\":\"get\",\"payload\":{}}\n");

    let out = run(
        dir.path(),
        url,
        "the full note",
        &["memory", "save", "notes.md", "--content", "-", "--json"],
    );
    assert!(out.status.success(), "{}", text(&out.stderr));
    assert!(text(&out.stdout).starts_with("{\n  \"content\": ["));

    let failed = run(dir.path(), url, "", &["task", "get", "missing"]);
    assert_eq!(failed.status.code(), Some(1));
    assert_eq!(text(&failed.stderr), "agentrq-ws: no such task\n");

    assert_eq!(
        workspace.calls(),
        [
            json!({"name": "workspace", "arguments": {"action": "get", "payload": {}}}),
            json!({"name": "memory", "arguments": {"action": "save", "payload": {"name": "notes.md", "content": "the full note"}}}),
            json!({"name": "task", "arguments": {"action": "get", "payload": {"taskId": "missing"}}}),
        ]
    );
}

#[test]
fn reads_the_server_from_the_nearest_mcp_json() {
    let dir = tempfile::tempdir().unwrap();
    let workspace = Workspace::start();
    let config =
        json!({"mcpServers": {"agentrq-workspace": {"type": "http", "url": workspace.url}}});
    std::fs::write(dir.path().join(".mcp.json"), config.to_string()).unwrap();
    std::fs::create_dir(dir.path().join("deeper")).unwrap();
    let out = run(
        &dir.path().join("deeper"),
        None,
        "",
        &["task", "status", "t1", "ongoing"],
    );
    assert!(out.status.success(), "{}", text(&out.stderr));
    assert_eq!(
        workspace.calls()[0]["arguments"]["payload"],
        json!({"taskId": "t1", "status": "ongoing"})
    );
}

#[test]
fn a_server_it_cannot_reach_is_one_line_with_the_token_hidden() {
    let dir = tempfile::tempdir().unwrap();
    let out = run(
        dir.path(),
        Some("http://127.0.0.1:9/mcp?token=secret"),
        "",
        &["workspace"],
    );
    assert_eq!(out.status.code(), Some(1));
    let stderr = text(&out.stderr);
    assert!(
        stderr.starts_with(
            "agentrq-ws: cannot reach the workspace server at http://127.0.0.1:9/mcp?token=REDACTED"
        ),
        "{stderr}"
    );
    assert!(!stderr.contains("secret"));
    assert_eq!(stderr.lines().count(), 1);
}

#[test]
fn a_build_without_a_release_key_never_updates() {
    let dir = tempfile::tempdir().unwrap();
    let out = run(dir.path(), None, "", &["update"]);
    assert_eq!(out.status.code(), Some(1));
    assert_eq!(
        text(&out.stderr),
        "agentrq-ws: cannot update: this build has no release key and cannot update itself\n"
    );
    // Nor does it check before a command, or say anything about it.
    let missing = run(dir.path(), None, "", &["workspace"]);
    assert!(text(&missing.stderr).starts_with("agentrq-ws: no .mcp.json found in "));
    assert!(!dir.path().join("cache").exists());
}

#[test]
fn output_into_a_closed_pipe_is_not_an_error() {
    let dir = tempfile::tempdir().unwrap();
    let mut child = command(dir.path())
        .arg("help")
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .unwrap();
    drop(child.stdout.take());
    let out = child.wait_with_output().unwrap();
    assert_eq!(text(&out.stderr), "");
    assert!(out.status.success());
}
