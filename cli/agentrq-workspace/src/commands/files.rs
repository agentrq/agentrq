// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! Downloading a task's attachment to disk: the path is printed, the base64
//! never is.

use serde_json::{Value, json};

use super::{Command, Ctx, Outcome, object};
use crate::args::Opt;
use crate::attachments::{decode_base64, resolve_output_path, write_file};
use crate::error::{Error, Result};
use crate::http::{Method, Request};

pub(super) const COMMANDS: &[Command] = &[Command {
    path: &["attachment", "get"],
    summary: "Download an attachment to a file (no base64, ever)",
    usage: "agentrq-workspace attachment get <attachmentId> --task <taskId> [--out DIR|FILE]",
    options: &[
        Opt::value("task", "The task holding the attachment (required)").short('t'),
        Opt::value(
            "out",
            "Destination directory or file (default: OS temp dir)",
        )
        .short('o'),
    ],
    run: attachment_get,
}];

fn attachment_get(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let attachment_id = ctx.required(0, "attachmentId")?;
    let task_id = ctx
        .value("task")
        .filter(|task| !task.is_empty())
        .ok_or_else(|| Error::usage("--task <taskId> is required to locate the attachment"))?
        .to_owned();
    let payload = object(json!({ "attachmentId": attachment_id, "taskId": task_id }));
    let answer = ctx.client.call_action(
        "task",
        "getAttachment",
        payload.clone(),
        Some(("getAttachment", payload)),
    )?;
    let attachment: Value = serde_json::from_str(&answer.text).map_err(|_| {
        Error::usage(format!(
            "unexpected answer for attachment {attachment_id}: {}",
            answer.text
        ))
    })?;
    // A link is the default; an attachment saved before links answers with
    // its content as base64. The file arrives either way.
    let content = match attachment
        .get("url")
        .and_then(Value::as_str)
        .filter(|url| !url.is_empty())
    {
        Some(url) => download(ctx, url)?,
        None => decode_base64(
            attachment
                .get("data")
                .and_then(Value::as_str)
                .unwrap_or_default(),
        ),
    };
    if content.is_empty() {
        return Err(Error::usage(format!(
            "attachment {attachment_id} is empty or was not found on task {task_id}"
        )));
    }
    let name = attachment
        .get("filename")
        .and_then(Value::as_str)
        .filter(|name| !name.is_empty())
        .unwrap_or(&attachment_id);
    let path = resolve_output_path(name, ctx.value("out"), ctx.cwd, ctx.temp);
    let bytes = write_file(&path, &content)?;
    let shown = path.display().to_string();
    Ok(Outcome {
        data: Some(json!({ "path": shown, "bytes": bytes })),
        text: shown,
        ..Outcome::default()
    })
}

/// Fetch a public link's bytes.
pub(super) fn download(ctx: &Ctx<'_>, url: &str) -> Result<Vec<u8>> {
    let response = ctx
        .downloads
        .send(&Request {
            method: Method::Get,
            url,
            headers: &[],
            body: None,
        })
        .map_err(|err| Error::usage(format!("cannot download {url}: {err}")))?;
    if !response.is_success() {
        return Err(Error::usage(format!(
            "cannot download {url}: HTTP {}",
            response.status
        )));
    }
    Ok(response.body)
}

#[cfg(test)]
mod tests {
    use super::super::testing::*;
    use serde_json::json;

    fn answer(server: &crate::mcp::fake::FakeServer, text: &str) {
        server.reply_json(200, &json!({"jsonrpc": "2.0", "id": 4, "result": {"content": [{"type": "text", "text": text}]}}));
    }

    #[test]
    fn downloads_a_linked_attachment_under_its_own_name() {
        let dir = tempfile::tempdir().unwrap();
        let server = fake();
        answer(
            &server,
            r#"{"filename": "report.pdf", "mimeType": "application/pdf", "url": "https://s.test/a"}"#,
        );
        let downloads = FakeDownloads {
            files: vec![("https://s.test/a".into(), 200, b"%PDF".to_vec())],
            ..FakeDownloads::default()
        };
        let outcome = run_with(
            &server,
            &downloads,
            dir.path(),
            "",
            &["attachment", "get", "att1", "--task", "t1", "--out", "out/"],
        )
        .unwrap();
        let expected = dir.path().join("out").join("report.pdf");
        assert_eq!(outcome.text, expected.display().to_string());
        assert_eq!(
            outcome.data.unwrap(),
            json!({"path": expected.display().to_string(), "bytes": 4})
        );
        assert_eq!(std::fs::read(&expected).unwrap(), b"%PDF");
        assert_eq!(
            only_call(&server).1,
            json!({"action": "getAttachment", "payload": {"attachmentId": "att1", "taskId": "t1"}})
        );
    }

    #[test]
    fn writes_base64_content_named_by_its_id_into_the_temp_dir() {
        let dir = tempfile::tempdir().unwrap();
        let server = legacy_server();
        answer(&server, r#"{"data": "aGk="}"#);
        let outcome = run_with(
            &server,
            &FakeDownloads::default(),
            dir.path(),
            "",
            &["attachment", "get", "att2", "-t", "t1"],
        )
        .unwrap();
        assert_eq!(outcome.text, dir.path().join("att2").display().to_string());
        assert_eq!(
            only_call(&server),
            (
                "getAttachment".into(),
                json!({"attachmentId": "att2", "taskId": "t1"})
            )
        );
    }

    #[test]
    fn explains_every_way_a_download_fails() {
        let dir = tempfile::tempdir().unwrap();
        let run_get = |text: &str, downloads: &FakeDownloads| {
            let server = fake();
            answer(&server, text);
            run_with(
                &server,
                downloads,
                dir.path(),
                "",
                &["attachment", "get", "a1", "--task", "t1"],
            )
            .unwrap_err()
            .to_string()
        };
        let none = FakeDownloads::default();
        assert_eq!(
            run_get("not json", &none),
            "unexpected answer for attachment a1: not json"
        );
        assert_eq!(
            run_get(r#"{"data": ""}"#, &none),
            "attachment a1 is empty or was not found on task t1"
        );
        assert_eq!(
            run_get(r#"{"url": "https://s.test/x"}"#, &none),
            "cannot download https://s.test/x: connection refused"
        );
        let gone = FakeDownloads {
            files: vec![("https://s.test/x".into(), 404, Vec::new())],
            ..FakeDownloads::default()
        };
        assert_eq!(
            run_get(r#"{"url": "https://s.test/x"}"#, &gone),
            "cannot download https://s.test/x: HTTP 404"
        );
        let server = fake();
        assert_eq!(
            run(&server, &["attachment", "get", "a1"])
                .unwrap_err()
                .to_string(),
            "--task <taskId> is required to locate the attachment"
        );
        assert_eq!(
            run(&server, &["attachment", "get"])
                .unwrap_err()
                .to_string(),
            "missing required argument <attachmentId>"
        );
    }
}
