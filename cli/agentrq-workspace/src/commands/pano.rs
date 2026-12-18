// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! The Pano: the account's shared markdown docs, and their files on disk.

use std::path::{Path, PathBuf};

use serde_json::{Map, Value, json};

use super::files::download;
use super::{Command, Ctx, Outcome, object, required_version, whole};
use crate::args::Opt;
use crate::attachments::{base_name, read_attachment, resolve_output_path, write_file};
use crate::error::{Error, Result};
use crate::text::one_stdin;

/// The Pano's post-it colors, mirrored from the backend.
pub const PANO_COLORS: &[&str] = &[
    "yellow", "pink", "green", "blue", "orange", "purple", "amber",
];

const EDIT_VERSION: &str =
    "--version is required to change a doc: the version you read (pano read prints it)";

pub(super) const COMMANDS: &[Command] = &[
    Command {
        path: &["pano", "save"],
        summary: "Create a Pano doc, or replace one; prints its id and version",
        usage: "agentrq-workspace pano save [id --version N] --title TEXT --markdown TEXT|@file|- [--file PATH]... [--ttl-days N] [--color NAME]",
        options: &[
            Opt::value(
                "version",
                "The version you read; required with an id, refused if the doc changed since",
            )
            .short('v'),
            Opt::value("title", "The doc's title (required)").short('T'),
            Opt::value(
                "markdown",
                "The doc's full markdown (@file or - for stdin; required)",
            )
            .short('M'),
            Opt::value(
                "file",
                "A linked file, linked from the markdown by its file name (repeatable)",
            )
            .many(),
            Opt::value(
                "ttl-days",
                "Days the doc lives after this save (default: the server default, or its own)",
            ),
            Opt::value(
                "color",
                "Its post-it's color: yellow, pink, green, blue, orange, purple, amber",
            ),
        ],
        run: pano_save,
    },
    Command {
        path: &["pano", "edit"],
        summary: "Change part of a Pano doc without sending it whole; prints its id and new version",
        usage: "agentrq-workspace pano edit <id> --version N [--ops JSON|@file|-] [--replace TEXT --with TEXT] [--append TEXT|@file|-]",
        options: &[
            Opt::value(
                "version",
                "The version you read (required); refused if the doc changed since",
            )
            .short('v'),
            Opt::value(
                "ops",
                "A JSON array of {op: \"append\", text} and {op: \"replace\", oldString, newString}",
            ),
            Opt::value(
                "replace",
                "Text to replace; it must occur exactly once in the markdown",
            ),
            Opt::value("with", "What --replace becomes"),
            Opt::value(
                "append",
                "Text added at the end, as is (@file or - for stdin)",
            ),
        ],
        run: pano_edit,
    },
    Command {
        path: &["pano", "read"],
        summary: "Read a Pano doc, or download it with its files to a directory",
        usage: "agentrq-workspace pano read <id> [--comments] [--attachments] [--out DIR]",
        options: &[
            Opt::flag("comments", "Include the doc's comments").short('c'),
            Opt::flag("attachments", "Include the doc's attachments").short('a'),
            Opt::value(
                "out",
                "Write the markdown and download every file here; prints only their paths",
            )
            .short('o'),
        ],
        run: pano_read,
    },
    Command {
        path: &["pano", "comment"],
        summary: "Comment on a Pano doc",
        usage: "agentrq-workspace pano comment <id> <text|@file|->",
        options: &[],
        run: |ctx| {
            let id = ctx.required(0, "id")?;
            let raw = ctx.required(1, "text")?;
            let comment = ctx.text(Some(&raw), "the comment")?;
            pano(ctx, "comment", json!({ "id": id, "comment": comment }))
        },
    },
    Command {
        path: &["pano", "attach"],
        summary: "Attach files to a Pano doc; they need no link",
        usage: "agentrq-workspace pano attach <id> --file PATH...",
        options: &[Opt::value("file", "A file to attach (repeatable)").many()],
        run: |ctx| {
            let id = ctx.required(0, "id")?;
            let files = files(ctx)?.ok_or_else(|| Error::usage("--file is required"))?;
            pano(ctx, "attach", json!({ "id": id, "files": files })).map(|o| print_doc(o, true))
        },
    },
    Command {
        path: &["pano", "delete"],
        summary: "Delete a Pano doc",
        usage: "agentrq-workspace pano delete <id>",
        options: &[],
        run: |ctx| pano(ctx, "delete", json!({ "id": ctx.required(0, "id")? })),
    },
    Command {
        path: &["pano", "help"],
        summary: "Show the pano tool's actions, or one action's payload",
        usage: "agentrq-workspace pano help [action]",
        options: &[],
        run: |ctx| ctx.action_help("pano"),
    },
];

/// One pano call; a server from before payloads takes its fields beside the
/// action.
fn pano(ctx: &Ctx<'_>, action: &str, payload: Value) -> Result<Outcome> {
    let payload = object(payload);
    let mut legacy = Map::new();
    legacy.insert("action".to_owned(), json!(action));
    legacy.extend(payload.clone());
    ctx.client
        .call_action("pano", action, payload, Some(("pano", legacy)))
        .map(Outcome::from)
}

/// `--file` paths as the pano tool takes files: an attachment without its id.
fn files(ctx: &Ctx<'_>) -> Result<Option<Vec<Value>>> {
    let paths = ctx.args.values("file");
    if paths.is_empty() {
        return Ok(None);
    }
    paths
        .iter()
        .map(|path| {
            let file = read_attachment(path)?;
            Ok(json!({ "filename": file.filename, "mimeType": file.mime_type, "data": file.data }))
        })
        .collect::<Result<_>>()
        .map(Some)
}

/// The pano tool answers a doc as JSON, or a refusal as text. With `id_only`
/// a doc prints as its id and version, which is all a write hands on: the
/// next change must send that version.
fn print_doc(outcome: Outcome, id_only: bool) -> Outcome {
    let Ok(doc) = serde_json::from_str::<Value>(&outcome.text) else {
        return outcome;
    };
    let text = if id_only {
        [doc.get("id"), doc.get("version")]
            .into_iter()
            .flatten()
            .map(|value| {
                value
                    .as_str()
                    .map_or_else(|| value.to_string(), str::to_owned)
            })
            .collect::<Vec<_>>()
            .join(" ")
    } else {
        outcome.text.clone()
    };
    Outcome {
        text,
        data: Some(doc),
        ..outcome
    }
}

fn pano_save(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let Some(title) = ctx.value("title").map(str::to_owned) else {
        return Err(Error::usage("--title is required"));
    };
    if ctx.value("markdown").is_none() {
        return Err(Error::usage(
            "--markdown is required (use @file or - to read from stdin)",
        ));
    }
    let markdown = ctx.text_option("markdown", "the markdown")?;
    let color = ctx.value("color");
    if let Some(color) = color.filter(|color| !PANO_COLORS.contains(color)) {
        return Err(Error::usage(format!(
            "unknown color \"{color}\" (expected one of: {})",
            PANO_COLORS.join(", ")
        )));
    }
    let ttl_days = ctx
        .value("ttl-days")
        .map(|days| whole(days, "ttl-days", 1))
        .transpose()?;
    let id = ctx.positional(0);
    let version = id
        .map(|_| required_version(ctx, EDIT_VERSION))
        .transpose()?;
    let payload = json!({
        "id": id,
        "version": version,
        "title": title,
        "markdown": markdown,
        "ttlDays": ttl_days,
        "color": color,
        "files": files(ctx)?,
    });
    pano(ctx, "save", payload).map(|o| print_doc(o, true))
}

/// The ops of an edit: `--ops`, then `--replace`/`--with`, then `--append`.
fn edit_ops(ctx: &mut Ctx<'_>) -> Result<Vec<Value>> {
    one_stdin(&[
        ("--ops", ctx.value("ops")),
        ("--append", ctx.value("append")),
    ])?;
    let mut ops = Vec::new();
    if let Some(raw) = ctx.text_option("ops", "the ops")? {
        match serde_json::from_str(&raw) {
            Ok(Value::Array(given)) => ops.extend(given),
            Ok(_) => return Err(Error::usage("--ops must be a JSON array of {op, ...}")),
            Err(err) => return Err(Error::usage(format!("--ops is not JSON: {err}"))),
        }
    }
    match (ctx.value("replace"), ctx.value("with")) {
        (Some(old), Some(new)) => {
            ops.push(json!({ "op": "replace", "oldString": old, "newString": new }));
        }
        (Some(_), None) => return Err(Error::usage("--replace needs --with, the text it becomes")),
        (None, Some(_)) => return Err(Error::usage("--with needs --replace, the text to replace")),
        (None, None) => {}
    }
    if let Some(text) = ctx.text_option("append", "the text to append")? {
        ops.push(json!({ "op": "append", "text": text }));
    }
    if ops.is_empty() {
        return Err(Error::usage(
            "nothing to do: give --ops, --replace and --with, or --append",
        ));
    }
    Ok(ops)
}

fn pano_edit(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let id = ctx.required(0, "id")?;
    let version = required_version(ctx, EDIT_VERSION)?;
    let ops = edit_ops(ctx)?;
    pano(
        ctx,
        "edit",
        json!({ "id": id, "version": version, "ops": ops }),
    )
    .map(|o| print_doc(o, true))
}

fn pano_read(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let id = ctx.required(0, "id")?;
    let payload = json!({
        "id": id,
        "includeComments": ctx.args.flag("comments").then_some(true),
        "includeAttachments": ctx.args.flag("attachments").then_some(true),
    });
    let outcome = pano(ctx, "read", payload)?;
    let Some(out) = ctx.value("out") else {
        return Ok(outcome);
    };
    let doc = print_doc(outcome, false).data.unwrap_or_default();
    download_doc(ctx, &doc, out)
}

/// Write a doc's markdown to `<out>/<id>/<id>.md` with its linked files beside
/// it, so the links resolve on disk; attachments go to `attachments/` and
/// comments to `comments.json`. Prints the paths only.
fn download_doc(ctx: &Ctx<'_>, doc: &Value, out: &str) -> Result<Outcome> {
    let Some(id) = doc.get("id").and_then(Value::as_str).and_then(base_name) else {
        return Err(Error::usage("unexpected answer from the pano tool"));
    };
    let into = if out.ends_with(['/', '\\']) {
        out.to_owned()
    } else {
        format!("{out}/")
    };
    let dir = resolve_output_path(id, Some(&into), ctx.cwd, ctx.temp);
    let markdown = doc
        .get("markdown")
        .and_then(Value::as_str)
        .unwrap_or_default();
    let mut paths = vec![write(&dir.join(format!("{id}.md")), markdown.as_bytes())?];
    let listed = |key: &str, into: PathBuf| {
        doc.get(key)
            .and_then(Value::as_array)
            .into_iter()
            .flatten()
            .map(move |file| (file.clone(), into.clone()))
    };
    for (file, into) in
        listed("files", dir.clone()).chain(listed("attachments", dir.join("attachments")))
    {
        let (Some(url), Some(name)) = (
            file.get("url")
                .and_then(Value::as_str)
                .filter(|url| !url.is_empty()),
            file.get("filename")
                .and_then(Value::as_str)
                .and_then(base_name),
        ) else {
            continue;
        };
        paths.push(write(&into.join(name), &download(ctx, url)?)?);
    }
    if let Some(comments) = doc.get("comments") {
        let pretty = serde_json::to_string_pretty(comments).unwrap_or_default();
        paths.push(write(&dir.join("comments.json"), pretty.as_bytes())?);
    }
    let version = doc.get("version").map(|v| format!("version {v}"));
    let text = version
        .into_iter()
        .chain(paths.iter().cloned())
        .collect::<Vec<_>>()
        .join("\n");
    let mut data = doc.clone();
    data["paths"] = json!(paths);
    Ok(Outcome {
        text,
        data: Some(data),
        ..Outcome::default()
    })
}

fn write(path: &Path, content: &[u8]) -> Result<String> {
    write_file(path, content)?;
    Ok(path.display().to_string())
}

#[cfg(test)]
mod tests {
    use super::super::testing::*;
    use crate::mcp::fake::FakeServer;
    use serde_json::{Value, json};

    fn answer(server: &FakeServer, doc: &Value) {
        let text = if doc.is_string() {
            doc.as_str().unwrap_or_default().to_owned()
        } else {
            doc.to_string()
        };
        server.reply_json(200, &json!({"jsonrpc": "2.0", "id": 4, "result": {"content": [{"type": "text", "text": text}]}}));
    }

    #[test]
    fn save_creates_or_replaces_and_prints_id_and_version() {
        let dir = tempfile::tempdir().unwrap();
        std::fs::write(dir.path().join("chart.png"), [9]).unwrap();
        let png = dir.path().join("chart.png").display().to_string();
        let server = fake();
        answer(&server, &json!({"id": "d1", "version": 1, "title": "T"}));
        let outcome = run(
            &server,
            &[
                "pano",
                "save",
                "--title",
                "T",
                "--markdown",
                "# T",
                "--file",
                &png,
                "--ttl-days",
                "30",
                "--color",
                "blue",
            ],
        )
        .unwrap();
        assert_eq!(outcome.text, "d1 1");
        assert_eq!(outcome.data.unwrap()["title"], "T");
        assert_eq!(
            only_call(&server).1,
            json!({"action": "save", "payload": {"title": "T", "markdown": "# T", "ttlDays": 30, "color": "blue",
                   "files": [{"filename": "chart.png", "mimeType": "image/png", "data": "CQ=="}]}})
        );

        let replace = fake();
        answer(&replace, &json!("refused: version 2 is not the latest"));
        let refused = run(
            &replace,
            &["pano", "save", "d1", "-v", "2", "-T", "T", "-M", "x"],
        )
        .unwrap();
        assert_eq!(refused.text, "refused: version 2 is not the latest");
        assert_eq!(
            only_call(&replace).1["payload"],
            json!({"id": "d1", "version": 2, "title": "T", "markdown": "x"})
        );
    }

    #[test]
    fn save_refuses_what_is_missing_or_wrong() {
        let server = fake();
        let err = |argv: &[&str]| run(&server, argv).unwrap_err().to_string();
        assert_eq!(err(&["pano", "save"]), "--title is required");
        assert_eq!(
            err(&["pano", "save", "-T", "t"]),
            "--markdown is required (use @file or - to read from stdin)"
        );
        assert_eq!(
            err(&["pano", "save", "-T", "t", "-M", "m", "--color", "red"]),
            "unknown color \"red\" (expected one of: yellow, pink, green, blue, orange, purple, amber)"
        );
        assert_eq!(
            err(&["pano", "save", "-T", "t", "-M", "m", "--ttl-days", "0"]),
            "--ttl-days must be a whole number, 1 or more"
        );
        assert_eq!(
            err(&["pano", "save", "d1", "-T", "t", "-M", "m"]),
            "--version is required to change a doc: the version you read (pano read prints it)"
        );
        assert_eq!(server.calls(), []);
    }

    #[test]
    fn edit_builds_its_ops_in_order() {
        let server = fake();
        answer(&server, &json!({"id": "d1", "version": 4}));
        let outcome = run_with(
            &server,
            &FakeDownloads::default(),
            std::path::Path::new("/"),
            "tail",
            &[
                "pano",
                "edit",
                "d1",
                "-v",
                "3",
                "--ops",
                r#"[{"op":"append","text":"a"}]"#,
                "--replace",
                "old",
                "--with",
                "new",
                "--append",
                "-",
            ],
        )
        .unwrap();
        assert_eq!(outcome.text, "d1 4");
        assert_eq!(
            only_call(&server).1["payload"],
            json!({"id": "d1", "version": 3, "ops": [
                {"op": "append", "text": "a"},
                {"op": "replace", "oldString": "old", "newString": "new"},
                {"op": "append", "text": "tail"}
            ]})
        );
    }

    #[test]
    fn edit_refuses_what_it_cannot_do() {
        let server = fake();
        let err = |argv: &[&str]| run(&server, argv).unwrap_err().to_string();
        assert_eq!(
            err(&["pano", "edit", "d1"]),
            "--version is required to change a doc: the version you read (pano read prints it)"
        );
        assert_eq!(
            err(&["pano", "edit", "d1", "-v", "1"]),
            "nothing to do: give --ops, --replace and --with, or --append"
        );
        assert_eq!(
            err(&["pano", "edit", "d1", "-v", "1", "--replace", "a"]),
            "--replace needs --with, the text it becomes"
        );
        assert_eq!(
            err(&["pano", "edit", "d1", "-v", "1", "--with", "a"]),
            "--with needs --replace, the text to replace"
        );
        assert_eq!(
            err(&["pano", "edit", "d1", "-v", "1", "--ops", "{}"]),
            "--ops must be a JSON array of {op, ...}"
        );
        assert!(
            err(&["pano", "edit", "d1", "-v", "1", "--ops", "["])
                .starts_with("--ops is not JSON: ")
        );
        assert_eq!(
            err(&[
                "pano", "edit", "d1", "-v", "1", "--ops", "-", "--append", "-"
            ]),
            "only one input can come from stdin (-): --ops and --append both ask for it"
        );
        assert_eq!(err(&["pano", "edit"]), "missing required argument <id>");
    }

    #[test]
    fn read_prints_the_doc_or_downloads_it_with_its_files() {
        let server = fake();
        run(&server, &["pano", "read", "d1", "-c", "-a"]).unwrap();
        assert_eq!(
            only_call(&server).1["payload"],
            json!({"id": "d1", "includeComments": true, "includeAttachments": true})
        );

        let dir = tempfile::tempdir().unwrap();
        let server = fake();
        answer(
            &server,
            &json!({"id": "d1", "version": 7, "markdown": "# Doc ![c](c.png)",
                    "files": [{"filename": "c.png", "url": "https://s.test/c"}, {"filename": "nolink.png"}],
                    "attachments": [{"filename": "../a.txt", "url": "https://s.test/a"}],
                    "comments": [{"text": "nice"}]}),
        );
        let downloads = FakeDownloads {
            files: vec![
                ("https://s.test/c".into(), 200, b"png".to_vec()),
                ("https://s.test/a".into(), 200, b"txt".to_vec()),
            ],
            ..FakeDownloads::default()
        };
        let outcome = run_with(
            &server,
            &downloads,
            dir.path(),
            "",
            &["pano", "read", "d1", "--out", "docs"],
        )
        .unwrap();
        let base = dir.path().join("docs").join("d1");
        let expected = [
            "version 7".to_owned(),
            base.join("d1.md").display().to_string(),
            base.join("c.png").display().to_string(),
            base.join("attachments").join("a.txt").display().to_string(),
            base.join("comments.json").display().to_string(),
        ];
        assert_eq!(outcome.text, expected.join("\n"));
        assert_eq!(
            std::fs::read_to_string(base.join("d1.md")).unwrap(),
            "# Doc ![c](c.png)"
        );
        assert_eq!(
            std::fs::read(base.join("attachments/a.txt")).unwrap(),
            b"txt"
        );
        assert_eq!(
            std::fs::read_to_string(base.join("comments.json")).unwrap(),
            "[\n  {\n    \"text\": \"nice\"\n  }\n]"
        );
        assert_eq!(
            outcome.data.unwrap()["paths"].as_array().map(Vec::len),
            Some(4)
        );
    }

    #[test]
    fn read_into_a_directory_needs_a_doc() {
        let dir = tempfile::tempdir().unwrap();
        let server = fake();
        answer(&server, &json!("no such doc"));
        let err = run_with(
            &server,
            &FakeDownloads::default(),
            dir.path(),
            "",
            &["pano", "read", "d1", "-o", "x/"],
        )
        .unwrap_err();
        assert_eq!(err.to_string(), "unexpected answer from the pano tool");
        let bare = fake();
        answer(&bare, &json!({"id": "d2"}));
        let outcome = run_with(
            &bare,
            &FakeDownloads::default(),
            dir.path(),
            "",
            &["pano", "read", "d2", "-o", "y/"],
        )
        .unwrap();
        assert_eq!(
            outcome.text,
            dir.path()
                .join("y")
                .join("d2")
                .join("d2.md")
                .display()
                .to_string()
        );
    }

    #[test]
    fn comment_attach_delete_and_help_and_the_legacy_tool() {
        let dir = tempfile::tempdir().unwrap();
        std::fs::write(dir.path().join("n.txt"), "n").unwrap();
        let file = dir.path().join("n.txt").display().to_string();
        let server = fake();
        run(&server, &["pano", "comment", "d1", "Looks good"]).unwrap();
        run(&server, &["pano", "attach", "d1", "--file", &file]).unwrap();
        run(&server, &["pano", "delete", "d1"]).unwrap();
        run(&server, &["pano", "help", "save"]).unwrap();
        let calls = server.calls();
        assert_eq!(
            calls[0].1,
            json!({"action": "comment", "payload": {"id": "d1", "comment": "Looks good"}})
        );
        assert_eq!(calls[1].1["payload"]["files"][0]["filename"], "n.txt");
        assert_eq!(
            calls[2].1,
            json!({"action": "delete", "payload": {"id": "d1"}})
        );
        assert_eq!(
            calls[3].1,
            json!({"action": "help", "payload": {"topic": "save"}})
        );
        assert_eq!(
            run(&server, &["pano", "attach", "d1"])
                .unwrap_err()
                .to_string(),
            "--file is required"
        );
        assert_eq!(
            run(&server, &["pano", "comment", "d1"])
                .unwrap_err()
                .to_string(),
            "missing required argument <text>"
        );

        let old = legacy_server();
        run(&old, &["pano", "delete", "d9"]).unwrap();
        assert_eq!(
            only_call(&old),
            ("pano".into(), json!({"action": "delete", "id": "d9"}))
        );
    }
}
