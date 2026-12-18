// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! The workspace, its tasks, and replies to them.

use serde_json::{Value, json};

use super::{Command, Ctx, Outcome, object, whole_flag};
use crate::args::Opt;
use crate::attachments::{Attachment, batch_attachments, json_len, read_attachment};
use crate::error::{Error, Result};
use crate::text::one_stdin;

/// Statuses the workspace accepts, mirrored from the backend's
/// `isValidTaskStatus`.
pub const TASK_STATUSES: &[&str] = &[
    "notstarted",
    "ongoing",
    "completed",
    "rejected",
    "cron",
    "blocked",
];

const CONVERSATION: Opt = Opt::flag("conversation", "Include the task's chat history").short('c');
const ATTACH: Opt = Opt::value("attach", "File to attach (repeatable)").many();

pub(super) const COMMANDS: &[Command] = &[
    Command {
        path: &["workspace"],
        summary: "Show the workspace title and mission",
        usage: "agentrq-workspace workspace",
        options: &[],
        run: |ctx| ctx.act("workspace", "get", json!({}), "getWorkspace"),
    },
    Command {
        path: &["task", "get"],
        summary: "Fetch a task by id, optionally with its conversation",
        usage: "agentrq-workspace task get <taskId> [--conversation] [--cursor N] [--limit N]",
        options: &[
            CONVERSATION,
            Opt::value("cursor", "Message pagination offset (default 0)"),
            Opt::value("limit", "Maximum messages to return (default 5)"),
        ],
        run: task_get,
    },
    Command {
        path: &["task", "next"],
        summary: "Take the next not-started task (dequeues the work queue)",
        usage: "agentrq-workspace task next [--conversation]",
        options: &[CONVERSATION],
        // Its own verb rather than a bare `task get`: this call takes work off
        // the queue, and a command that silently claims work is a bad surprise.
        run: |ctx| {
            let payload =
                json!({ "includeConversation": ctx.args.flag("conversation").then_some(true) });
            ctx.act("task", "get", payload, "getTask")
        },
    },
    Command {
        path: &["task", "create"],
        summary: "Create a task",
        usage: "agentrq-workspace task create <title> [--body TEXT|@file|-] [--clear-context] [--attach PATH]...",
        options: &[
            Opt::value("body", "Task details (@file or - for stdin)").short('b'),
            Opt::value("assignee", "'human' or 'agent' (default agent)"),
            Opt::value("cron", "5-field cron schedule, e.g. '30 * * * *'"),
            Opt::value("event", "Event id to publish when the task completes"),
            Opt::flag(
                "clear-context",
                "Send /clear to the agent before it picks this task up",
            ),
            ATTACH,
        ],
        run: task_create,
    },
    Command {
        path: &["task", "status"],
        summary: "Update a task status",
        usage: "agentrq-workspace task status <taskId> <notstarted|ongoing|completed|rejected|cron|blocked>",
        options: &[],
        run: task_status,
    },
    Command {
        path: &["task", "body"],
        summary: "Replace a not started task's body, its description",
        usage: "agentrq-workspace task body <taskId> <text|@file|->",
        options: &[],
        run: task_body,
    },
    Command {
        path: &["reply"],
        summary: "Send a message to a task, optionally with files attached and an A2UI card",
        usage: "agentrq-workspace reply <taskId> <text|@file|-> [--attach PATH]... [--ui JSON|@file|-]",
        options: &[
            ATTACH,
            Opt::value(
                "ui",
                "A2UI v1.0 messages as a JSON array (@file supported): a card shown with the text as its fallback; \
                 its media name attached files as attachment:<filename>",
            ),
        ],
        run: reply,
    },
    Command {
        path: &["task", "help"],
        summary: "Show the task tool's actions, or one action's payload",
        usage: "agentrq-workspace task help [action]",
        options: &[],
        run: |ctx| ctx.action_help("task"),
    },
];

fn task_get(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let payload = json!({
        "taskId": ctx.required(0, "taskId")?,
        "includeConversation": ctx.args.flag("conversation").then_some(true),
        "cursor": whole_flag(ctx, "cursor", 0)?,
        "limit": whole_flag(ctx, "limit", 0)?,
    });
    ctx.act("task", "get", payload, "getTask")
}

/// Every `--attach`, read from disk.
pub(super) fn attachments(ctx: &Ctx<'_>) -> Result<Option<Vec<Attachment>>> {
    let paths = ctx.args.values("attach");
    if paths.is_empty() {
        return Ok(None);
    }
    paths
        .iter()
        .map(|path| read_attachment(path))
        .collect::<Result<_>>()
        .map(Some)
}

fn task_create(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let title = ctx.required(0, "title")?;
    let body = ctx
        .text_option("body", "the task body")?
        .unwrap_or_default();
    let mut payload = object(json!({
        "title": title,
        "body": body,
        "assignee": ctx.value("assignee"),
        "cronSchedule": ctx.value("cron"),
        "eventId": ctx.value("event"),
        // Only sent when asked for. Absent means "the workspace default", and
        // a literal false would override that with an opinion never expressed.
        "clearContext": ctx.args.flag("clear-context").then_some(true),
    }));
    if let Some(attachments) = attachments(ctx)? {
        let others = json_len(&crate::mcp::prune(payload.clone()));
        if batch_attachments(attachments.clone(), others)?.len() > 1 {
            return Err(Error::usage(
                "the attachments do not fit one request together: attach fewer here and send the rest with reply",
            ));
        }
        payload.insert(
            "attachments".to_owned(),
            serde_json::to_value(attachments).unwrap_or_default(),
        );
    }
    ctx.act("task", "create", Value::Object(payload), "createTask")
}

fn task_status(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let task_id = ctx.required(0, "taskId")?;
    let status = ctx.required(1, "status")?;
    if !TASK_STATUSES.contains(&status.as_str()) {
        return Err(Error::usage(format!(
            "unknown status \"{status}\" (expected one of: {})",
            TASK_STATUSES.join(", ")
        )));
    }
    ctx.act(
        "task",
        "updateStatus",
        json!({ "taskId": task_id, "status": status }),
        "updateTaskStatus",
    )
}

fn task_body(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let task_id = ctx.required(0, "taskId")?;
    let raw = ctx.required(1, "body")?;
    let body = ctx.text(Some(&raw), "the task body")?;
    let payload = object(json!({ "taskId": task_id, "body": body }));
    let mut legacy = payload.clone();
    legacy.insert("action".to_owned(), json!("updateBody"));
    ctx.client
        .call_action("task", "updateBody", payload, Some(("task", legacy)))
        .map(Outcome::from)
}

/// `--ui`, as JSON from inline, `@file` or stdin.
pub(super) fn read_ui(ctx: &mut Ctx<'_>) -> Result<Option<Value>> {
    super::json_option(ctx, "ui", "the ui")
}

fn reply(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let task_id = ctx.required(0, "taskId")?;
    let raw = ctx.required(1, "text")?;
    one_stdin(&[("the text", Some(&raw)), ("--ui", ctx.value("ui"))])?;
    let text = ctx.text(Some(&raw), "the reply text")?.unwrap_or_default();
    let ui = read_ui(ctx)?;
    let send = |text: &str, attachments: Option<&[Attachment]>| {
        let attachments = attachments.map(|group| serde_json::to_value(group).unwrap_or_default());
        let payload =
            json!({ "taskId": task_id, "text": text, "attachments": attachments, "ui": ui });
        let legacy =
            json!({ "chatId": task_id, "text": text, "attachments": attachments, "ui": ui });
        ctx.client
            .call_action(
                "task",
                "reply",
                object(payload),
                Some(("reply", object(legacy))),
            )
            .map(Outcome::from)
    };
    let Some(attachments) = attachments(ctx)? else {
        return send(&text, None);
    };
    // Files too large to share one request go one reply per group: the text
    // with the first, the rest labelled by their position.
    let reserved = json_len(&crate::mcp::prune(object(
        json!({ "text": text, "ui": ui }),
    )));
    let batches = batch_attachments(attachments, reserved)?;
    // A card names its files, so they must arrive in the same reply.
    if ui.is_some() && batches.len() > 1 {
        return Err(Error::usage(
            "the attachments do not fit one request together, and a card needs its files in its own reply: attach fewer",
        ));
    }
    let count = batches.len();
    let mut outcomes = Vec::with_capacity(count);
    for (i, group) in batches.iter().enumerate() {
        let body = if i == 0 {
            text.clone()
        } else {
            let names: Vec<&str> = group.iter().map(|a| a.filename.as_str()).collect();
            format!("Attachments {}/{count}: {}", i + 1, names.join(", "))
        };
        outcomes.push(send(&body, Some(group))?);
    }
    // Every reply's answer, and the last one's result for --json.
    let text = outcomes
        .iter()
        .map(|o| o.text.as_str())
        .collect::<Vec<_>>()
        .join("\n");
    let last = outcomes.pop().unwrap_or_default();
    Ok(Outcome { text, ..last })
}

#[cfg(test)]
mod tests {
    use super::super::testing::*;
    use crate::mcp::fake::FakeServer;
    use serde_json::json;

    #[test]
    fn workspace_reads_the_workspace_or_the_legacy_tool() {
        let server = fake();
        assert_eq!(run(&server, &["workspace"]).unwrap().text, "ok");
        assert_eq!(
            only_call(&server),
            ("workspace".into(), json!({"action": "get", "payload": {}}))
        );
        let old = legacy_server();
        run(&old, &["workspace"]).unwrap();
        assert_eq!(only_call(&old), ("getWorkspace".into(), json!({})));
    }

    #[test]
    fn task_get_and_next_send_what_they_were_given() {
        let server = fake();
        run(
            &server,
            &["task", "get", "t1", "-c", "--cursor", "5", "--limit", "2"],
        )
        .unwrap();
        run(&server, &["task", "get", "t2"]).unwrap();
        run(&server, &["task", "next", "--conversation"]).unwrap();
        let payloads: Vec<_> = server
            .calls()
            .into_iter()
            .map(|(_, args)| args["payload"].clone())
            .collect();
        assert_eq!(
            payloads,
            [
                json!({"taskId": "t1", "includeConversation": true, "cursor": 5, "limit": 2}),
                json!({"taskId": "t2"}),
                json!({"includeConversation": true}),
            ]
        );
        assert_eq!(
            run(&server, &["task", "get"]).unwrap_err().to_string(),
            "missing required argument <taskId>"
        );
        assert_eq!(
            run(&server, &["task", "get", "t", "--limit", "x"])
                .unwrap_err()
                .to_string(),
            "--limit must be a whole number, 0 or more"
        );
    }

    #[test]
    fn task_create_sends_the_body_flags_and_attachments() {
        let dir = tempfile::tempdir().unwrap();
        std::fs::write(dir.path().join("brief.md"), "the brief").unwrap();
        std::fs::write(dir.path().join("a.png"), [1, 2, 3]).unwrap();
        let server = fake();
        let brief = format!("@{}", dir.path().join("brief.md").display());
        let png = dir.path().join("a.png").display().to_string();
        let argv = [
            "task",
            "create",
            "Ship",
            "--body",
            &brief,
            "--assignee",
            "human",
            "--cron",
            "30 * * * *",
            "--event",
            "e1",
            "--clear-context",
            "--attach",
            &png,
        ];
        run(&server, &argv).unwrap();
        let (_, sent) = only_call(&server);
        assert_eq!(
            sent["payload"],
            json!({"title": "Ship", "body": "the brief", "assignee": "human", "cronSchedule": "30 * * * *", "eventId": "e1", "clearContext": true,
                   "attachments": [{"id": "upload-a.png", "filename": "a.png", "mimeType": "image/png", "data": "AQID"}]})
        );

        let plain = fake();
        run(&plain, &["task", "create", "T"]).unwrap();
        assert_eq!(
            only_call(&plain).1["payload"],
            json!({"title": "T", "body": ""})
        );
        assert_eq!(
            run(&plain, &["task", "create"]).unwrap_err().to_string(),
            "missing required argument <title>"
        );
    }

    #[test]
    fn task_create_refuses_attachments_that_need_two_requests() {
        let dir = tempfile::tempdir().unwrap();
        let big = vec![b'x'; 2 << 20];
        std::fs::write(dir.path().join("a.bin"), &big).unwrap();
        std::fs::write(dir.path().join("b.bin"), &big).unwrap();
        let a = dir.path().join("a.bin").display().to_string();
        let b = dir.path().join("b.bin").display().to_string();
        let server = fake();
        let err = run(
            &server,
            &["task", "create", "T", "--attach", &a, "--attach", &b],
        )
        .unwrap_err()
        .to_string();
        assert_eq!(
            err,
            "the attachments do not fit one request together: attach fewer here and send the rest with reply"
        );
        let missing = run(&server, &["task", "create", "T", "--attach", "/no/file"])
            .unwrap_err()
            .to_string();
        assert_eq!(missing, "cannot attach /no/file: no such file");
        assert_eq!(server.calls(), []);
    }

    #[test]
    fn task_status_checks_the_status_first() {
        let server = fake();
        run(&server, &["task", "status", "t1", "completed"]).unwrap();
        assert_eq!(
            only_call(&server).1,
            json!({"action": "updateStatus", "payload": {"taskId": "t1", "status": "completed"}})
        );
        assert_eq!(
            run(&server, &["task", "status", "t1", "done"])
                .unwrap_err()
                .to_string(),
            "unknown status \"done\" (expected one of: notstarted, ongoing, completed, rejected, cron, blocked)"
        );
        assert_eq!(
            run(&server, &["task", "status", "t1"])
                .unwrap_err()
                .to_string(),
            "missing required argument <status>"
        );
        let old = legacy_server();
        run(&old, &["task", "status", "t1", "ongoing"]).unwrap();
        assert_eq!(
            only_call(&old),
            (
                "updateTaskStatus".into(),
                json!({"taskId": "t1", "status": "ongoing"})
            )
        );
    }

    #[test]
    fn task_body_reads_stdin_and_falls_back_to_the_old_task_tool() {
        let server = fake();
        run_with(
            &server,
            &FakeDownloads::default(),
            std::path::Path::new("/"),
            "new body",
            &["task", "body", "t1", "-"],
        )
        .unwrap();
        assert_eq!(
            only_call(&server).1,
            json!({"action": "updateBody", "payload": {"taskId": "t1", "body": "new body"}})
        );
        let old = legacy_server();
        run(&old, &["task", "body", "t1", "text"]).unwrap();
        assert_eq!(
            only_call(&old),
            (
                "task".into(),
                json!({"taskId": "t1", "body": "text", "action": "updateBody"})
            )
        );
        assert_eq!(
            run(&old, &["task", "body", "t1"]).unwrap_err().to_string(),
            "missing required argument <body>"
        );
    }

    #[test]
    fn task_help_asks_the_server() {
        let server = fake();
        run(&server, &["task", "help"]).unwrap();
        run(&server, &["task", "help", "reply"]).unwrap();
        let calls = server.calls();
        assert_eq!(calls[0], ("task".into(), json!({"action": "help"})));
        assert_eq!(
            calls[1],
            (
                "task".into(),
                json!({"action": "help", "payload": {"topic": "reply"}})
            )
        );
    }

    #[test]
    fn reply_sends_text_and_a_card() {
        let dir = tempfile::tempdir().unwrap();
        std::fs::write(dir.path().join("card.json"), r#"[{"version":"1.0"}]"#).unwrap();
        let card = format!("@{}", dir.path().join("card.json").display());
        let server = fake();
        run(&server, &["reply", "t1", "Done", "--ui", &card]).unwrap();
        assert_eq!(
            only_call(&server).1,
            json!({"action": "reply", "payload": {"taskId": "t1", "text": "Done", "ui": [{"version": "1.0"}]}})
        );
        let old = legacy_server();
        run(&old, &["reply", "t1", "Hi"]).unwrap();
        assert_eq!(
            only_call(&old),
            ("reply".into(), json!({"chatId": "t1", "text": "Hi"}))
        );
        assert!(
            run(&old, &["reply", "t1", "Hi", "--ui", "{nope"])
                .unwrap_err()
                .to_string()
                .starts_with("--ui is not valid JSON: ")
        );
        assert_eq!(
            run(&old, &["reply", "t1", "-", "--ui", "-"])
                .unwrap_err()
                .to_string(),
            "only one input can come from stdin (-): the text and --ui both ask for it"
        );
        assert_eq!(
            run(&old, &["reply", "t1"]).unwrap_err().to_string(),
            "missing required argument <text>"
        );
    }

    fn big_files(dir: &std::path::Path, names: &[&str]) -> Vec<String> {
        names
            .iter()
            .map(|name| {
                let path = dir.join(name);
                std::fs::write(&path, vec![b'x'; 2 << 20]).unwrap();
                path.display().to_string()
            })
            .collect()
    }

    #[test]
    fn reply_splits_files_that_do_not_fit_one_request() {
        let dir = tempfile::tempdir().unwrap();
        let files = big_files(dir.path(), &["a.bin", "b.bin", "c.bin"]);
        let server = FakeServer::with_action_tools(&["task"]);
        server.reply_json(200, &json!({"jsonrpc": "2.0", "id": 4, "result": {"content": [{"type": "text", "text": "one"}]}}));
        server.reply_json(200, &json!({"jsonrpc": "2.0", "id": 5, "result": {"content": [{"type": "text", "text": "two"}]}}));
        let outcome = run(
            &server,
            &[
                "reply", "t1", "Logs", "--attach", &files[0], "--attach", &files[1], "--attach",
                &files[2],
            ],
        )
        .unwrap();
        assert_eq!(outcome.text, "one\ntwo\nok");
        let texts: Vec<_> = server
            .calls()
            .into_iter()
            .map(|(_, a)| a["payload"]["text"].clone())
            .collect();
        assert_eq!(
            texts,
            [
                json!("Logs"),
                json!("Attachments 2/3: b.bin"),
                json!("Attachments 3/3: c.bin")
            ]
        );
        let err = run(
            &server,
            &[
                "reply", "t1", "x", "--ui", "[]", "--attach", &files[0], "--attach", &files[1],
            ],
        )
        .unwrap_err();
        assert_eq!(
            err.to_string(),
            "the attachments do not fit one request together, and a card needs its files in its own reply: attach fewer"
        );
    }

    #[test]
    fn reply_with_files_that_fit_sends_them_once() {
        let dir = tempfile::tempdir().unwrap();
        std::fs::write(dir.path().join("a.txt"), "a").unwrap();
        let path = dir.path().join("a.txt").display().to_string();
        let server = fake();
        let outcome = run(&server, &["reply", "t1", "Here", "--attach", &path]).unwrap();
        assert_eq!(outcome.text, "ok");
        assert_eq!(
            only_call(&server).1["payload"]["attachments"][0]["filename"],
            "a.txt"
        );
        let fails = fake();
        fails.reply(Err("down".into()));
        assert!(run(&fails, &["reply", "t1", "Here", "--attach", &path]).is_err());
    }
}
