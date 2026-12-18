// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! Events, questions to the human, shared websites' tools, and the server's
//! tools themselves.

use serde_json::{Map, Value, json};

use super::tasks::read_ui;
use super::{Command, Ctx, Outcome, object, read_args, whole_flag, with_paging};
use crate::args::Opt;
use crate::error::{Error, Result};
use crate::text::one_stdin;

const ARGS: Opt = Opt::value("args", "Tool arguments as JSON (@file or - for stdin)").short('a');

pub(super) const COMMANDS: &[Command] = &[
    Command {
        path: &["event", "publish"],
        summary: "Publish a named event",
        usage: "agentrq-workspace event publish <name> [--payload TEXT|@file|-] [--task ID] [--faq Q=A]...",
        options: &[
            Opt::value("payload", "What happened (@file or - for stdin)").short('p'),
            Opt::value("task", "The task this publish completes").short('t'),
            Opt::value("faq", "question=answer pair (repeatable)").many(),
        ],
        run: event_publish,
    },
    Command {
        path: &["ask"],
        summary: "Ask the human a question and wait for the answer",
        usage: "agentrq-workspace ask <taskId> <message> [--field name[:type[:description]]]... [--url URL] [--ui JSON|@file|-]",
        options: &[
            Opt::value("mode", "'form', 'url' or 'a2ui' (inferred when omitted)").short('m'),
            Opt::value("field", "Form field, e.g. branch:string:Which branch").many(),
            Opt::value("schema", "Full requestedSchema as JSON (@file supported)"),
            Opt::value("url", "Link to show the human (mode=url)").short('u'),
            Opt::value(
                "ui",
                "The question as an A2UI v1.0 card, a JSON array of messages (@file supported; mode=a2ui): \
                 a Button's click answers, the message its fallback",
            ),
            Opt::value("timeout", "Seconds to wait, max 3600 (default 3600)"),
        ],
        run: ask,
    },
    Command {
        path: &["site-tools"],
        summary: "List the websites shared with this workspace and their tools, ranked by q or filtered by a pattern",
        usage: "agentrq-workspace site-tools [q] [--pattern REGEX] [--limit N] [--offset N]",
        options: &[
            Opt::value(
                "pattern",
                "A regular expression a tool's name or description must match",
            ),
            Opt::value(
                "limit",
                "How many tools to return (at most 100; default all)",
            ),
            Opt::value("offset", "How many matches to skip"),
        ],
        run: |ctx| {
            let payload = with_paging(
                ctx,
                json!({ "q": ctx.query(), "pattern": ctx.value("pattern") }),
            )?;
            ctx.act("siteTools", "search", payload, "listSiteTools")
        },
    },
    Command {
        path: &["site-tool"],
        summary: "Show a shared website's tool, with its input schema",
        usage: "agentrq-workspace site-tool <site> <tool>",
        options: &[],
        run: |ctx| {
            let payload =
                json!({ "site": ctx.required(0, "site")?, "tool": ctx.required(1, "tool")? });
            ctx.act(
                "siteTools",
                "getDefinition",
                payload,
                "getSiteToolDefinition",
            )
        },
    },
    Command {
        path: &["call-site-tool"],
        summary: "Run a shared website's tool in the human's Chrome",
        usage: "agentrq-workspace call-site-tool <site> <tool> --task <taskId> [--args '{\"k\":\"v\"}'|@file|-]",
        options: &[
            Opt::value(
                "task",
                "The task you are working on; approvals are asked there",
            )
            .short('t'),
            ARGS,
        ],
        run: call_site_tool,
    },
    Command {
        path: &["tools", "help"],
        summary: "The server's help: every tool, one tool's actions, or one action's payload with an example",
        usage: "agentrq-workspace tools help [tool|tool.action]",
        options: &[],
        run: |ctx| {
            ctx.client
                .call_tool("help", object(json!({ "action": ctx.positional(0) })))
                .map(Outcome::from)
        },
    },
    Command {
        path: &["tools"],
        summary: "List the tools this workspace server offers",
        usage: "agentrq-workspace tools",
        options: &[],
        run: list_tools,
    },
    Command {
        path: &["call"],
        summary: "Call any workspace tool directly with JSON arguments",
        usage: "agentrq-workspace call <tool> [--args '{\"k\":\"v\"}'|@file|-]",
        options: &[ARGS],
        // An escape hatch, so a tool added to the server tomorrow is reachable
        // today without waiting for this client to grow a verb for it.
        run: |ctx| {
            let name = ctx.required(0, "tool")?;
            let args = read_args(ctx)?;
            ctx.client.call_tool(&name, args).map(Outcome::from)
        },
    },
];

/// `--faq question=answer` pairs.
fn faq(ctx: &Ctx<'_>) -> Result<Option<Vec<Value>>> {
    let pairs = ctx.args.values("faq");
    if pairs.is_empty() {
        return Ok(None);
    }
    pairs
        .iter()
        .map(|pair| match pair.split_once('=') {
            Some((question, answer)) if !question.is_empty() => {
                Ok(json!({ "question": question, "answer": answer }))
            }
            _ => Err(Error::usage(format!(
                "--faq expects question=answer, got \"{pair}\""
            ))),
        })
        .collect::<Result<_>>()
        .map(Some)
}

fn event_publish(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let name = ctx.required(0, "name")?;
    let payload = ctx.text_option("payload", "the payload")?;
    let body =
        json!({ "name": name, "payload": payload, "taskId": ctx.value("task"), "faq": faq(ctx)? });
    ctx.act("workspace", "publishEvent", body, "publishEvent")
}

/// A form's schema from `--field name[:type[:description]]`.
///
/// The protocol restricts a form to a flat object of primitives, which is what
/// makes describing one on a command line reasonable at all; `--schema` stays
/// for anything this shorthand cannot say.
pub fn requested_schema(fields: &[String]) -> Result<Option<Value>> {
    if fields.is_empty() {
        return Ok(None);
    }
    let mut properties = Map::new();
    let mut required = Vec::with_capacity(fields.len());
    for field in fields {
        let mut parts = field.splitn(3, ':');
        let name = parts.next().unwrap_or_default();
        let kind = parts.next().unwrap_or("string");
        if name.is_empty() {
            return Err(Error::usage(format!(
                "--field expects a name, got \"{field}\""
            )));
        }
        if !["string", "number", "integer", "boolean"].contains(&kind) {
            return Err(Error::usage(format!(
                "--field \"{name}\" has unsupported type \"{kind}\" (string, number, integer, boolean)"
            )));
        }
        let mut property = json!({ "type": kind });
        if let Some(description) = parts.next() {
            property["description"] = json!(description);
        }
        properties.insert(name.to_owned(), property);
        required.push(name);
    }
    Ok(Some(
        json!({ "type": "object", "properties": properties, "required": required }),
    ))
}

fn ask(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let task_id = ctx.required(0, "taskId")?;
    let message = ctx.required(1, "message")?;
    one_stdin(&[("--schema", ctx.value("schema")), ("--ui", ctx.value("ui"))])?;
    let mut schema = requested_schema(ctx.args.values("field"))?;
    if let Some(given) = super::json_option(ctx, "schema", "the schema")? {
        schema = Some(given);
    }
    // The mode is implied by which of them was given; making somebody state
    // it as well is ceremony.
    let ui = read_ui(ctx)?;
    let url = ctx.value("url");
    let mode = match (ctx.value("mode"), &ui, url) {
        (Some(mode), _, _) => mode,
        (None, Some(_), _) => "a2ui",
        (None, None, Some(_)) => "url",
        (None, None, None) => "form",
    };
    match mode {
        "url" if url.is_none() => return Err(Error::usage("mode=url needs --url")),
        "form" if schema.is_none() => {
            return Err(Error::usage(
                "mode=form needs at least one --field (or --schema)",
            ));
        }
        "a2ui" if ui.is_none() => return Err(Error::usage("mode=a2ui needs --ui")),
        _ => {}
    }
    let payload = json!({
        "taskId": task_id,
        "message": message,
        "mode": mode,
        "requestedSchema": schema,
        "url": url,
        "ui": ui,
        "timeoutSeconds": whole_flag(ctx, "timeout", 0)?,
    });
    ctx.act("task", "elicit", payload, "elicit")
}

fn call_site_tool(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let site = ctx.required(0, "site")?;
    let tool = ctx.required(1, "tool")?;
    let Some(task) = ctx
        .value("task")
        .filter(|task| !task.is_empty())
        .map(str::to_owned)
    else {
        return Err(Error::usage("--task <taskId> is required"));
    };
    let args = read_args(ctx)?;
    let payload = json!({ "taskId": task, "site": site, "tool": tool, "arguments": args });
    ctx.act("siteTools", "call", payload, "callSiteTool")
}

fn list_tools(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let tools = ctx.client.list_tools()?;
    let text = tools
        .iter()
        .map(|tool| {
            let name = tool.get("name").and_then(Value::as_str).unwrap_or_default();
            let summary = tool
                .get("description")
                .and_then(Value::as_str)
                .and_then(|description| description.split('\n').next())
                .unwrap_or_default();
            format!("{name}\n  {summary}")
        })
        .collect::<Vec<_>>()
        .join("\n");
    Ok(Outcome {
        text,
        data: Some(Value::Array(tools)),
        ..Outcome::default()
    })
}

#[cfg(test)]
mod tests {
    use super::super::testing::*;
    use super::*;

    #[test]
    fn event_publish_sends_payload_task_and_faq() {
        let server = fake();
        run(
            &server,
            &[
                "event",
                "publish",
                "release",
                "-p",
                "v1 out",
                "-t",
                "t1",
                "--faq",
                "why=because",
                "--faq",
                "a=b=c",
            ],
        )
        .unwrap();
        assert_eq!(
            only_call(&server).1,
            json!({"action": "publishEvent", "payload": {"name": "release", "payload": "v1 out", "taskId": "t1",
                   "faq": [{"question": "why", "answer": "because"}, {"question": "a", "answer": "b=c"}]}})
        );
        assert_eq!(
            run(&server, &["event", "publish", "x", "--faq", "=no"])
                .unwrap_err()
                .to_string(),
            "--faq expects question=answer, got \"=no\""
        );
        assert_eq!(
            run(&server, &["event", "publish", "x", "--faq", "none"])
                .unwrap_err()
                .to_string(),
            "--faq expects question=answer, got \"none\""
        );
        let old = legacy_server();
        run(&old, &["event", "publish", "x"]).unwrap();
        assert_eq!(
            only_call(&old),
            ("publishEvent".into(), json!({"name": "x"}))
        );
    }

    #[test]
    fn builds_a_form_schema_from_fields() {
        let fields = vec![
            "branch:string:Which branch: main?".to_owned(),
            "sign:boolean".to_owned(),
            "n".to_owned(),
        ];
        assert_eq!(
            requested_schema(&fields).unwrap().unwrap(),
            json!({"type": "object", "properties": {
                "branch": {"type": "string", "description": "Which branch: main?"},
                "sign": {"type": "boolean"},
                "n": {"type": "string"}
            }, "required": ["branch", "sign", "n"]})
        );
        assert_eq!(requested_schema(&[]).unwrap(), None);
        assert_eq!(
            requested_schema(&[":string".to_owned()])
                .unwrap_err()
                .to_string(),
            "--field expects a name, got \":string\""
        );
        assert_eq!(
            requested_schema(&["x:date".to_owned()])
                .unwrap_err()
                .to_string(),
            "--field \"x\" has unsupported type \"date\" (string, number, integer, boolean)"
        );
    }

    #[test]
    fn ask_infers_its_mode_and_requires_what_the_mode_needs() {
        let server = fake();
        run(
            &server,
            &["ask", "t1", "Which?", "--field", "b", "--timeout", "60"],
        )
        .unwrap();
        run(
            &server,
            &["ask", "t1", "Approve", "--url", "https://x.test"],
        )
        .unwrap();
        run(&server, &["ask", "t1", "Pick", "--ui", "[]"]).unwrap();
        run(
            &server,
            &[
                "ask",
                "t1",
                "Raw",
                "--schema",
                r#"{"type":"object"}"#,
                "-m",
                "form",
            ],
        )
        .unwrap();
        let payloads: Vec<_> = server
            .calls()
            .into_iter()
            .map(|(_, a)| a["payload"].clone())
            .collect();
        assert_eq!(payloads[0]["mode"], "form");
        assert_eq!(payloads[0]["timeoutSeconds"], 60);
        assert_eq!(payloads[0]["requestedSchema"]["required"], json!(["b"]));
        assert_eq!(
            payloads[1],
            json!({"taskId": "t1", "message": "Approve", "mode": "url", "url": "https://x.test"})
        );
        assert_eq!(
            payloads[2],
            json!({"taskId": "t1", "message": "Pick", "mode": "a2ui", "ui": []})
        );
        assert_eq!(payloads[3]["requestedSchema"], json!({"type": "object"}));

        let err = |argv: &[&str]| run(&server, argv).unwrap_err().to_string();
        assert_eq!(
            err(&["ask", "t1", "x"]),
            "mode=form needs at least one --field (or --schema)"
        );
        assert_eq!(
            err(&["ask", "t1", "x", "-m", "url"]),
            "mode=url needs --url"
        );
        assert_eq!(
            err(&["ask", "t1", "x", "-m", "a2ui"]),
            "mode=a2ui needs --ui"
        );
        assert!(
            err(&["ask", "t1", "x", "--schema", "{"]).starts_with("--schema is not valid JSON: ")
        );
        assert_eq!(
            err(&["ask", "t1", "x", "--schema", "-", "--ui", "-"]),
            "only one input can come from stdin (-): --schema and --ui both ask for it"
        );
        assert_eq!(err(&["ask", "t1"]), "missing required argument <message>");
    }

    #[test]
    fn site_tools_commands_send_their_payloads() {
        let server = fake();
        run(
            &server,
            &[
                "site-tools",
                "open",
                "pr",
                "--pattern",
                "^gh",
                "--limit",
                "3",
            ],
        )
        .unwrap();
        run(&server, &["site-tool", "github.com", "open_pr"]).unwrap();
        run(
            &server,
            &[
                "call-site-tool",
                "github.com",
                "open_pr",
                "-t",
                "t1",
                "--args",
                r#"{"n": 1}"#,
            ],
        )
        .unwrap();
        run(
            &server,
            &["call-site-tool", "github.com", "open_pr", "-t", "t1"],
        )
        .unwrap();
        let calls = server.calls();
        assert_eq!(
            calls[0].1,
            json!({"action": "search", "payload": {"q": "open pr", "pattern": "^gh", "limit": 3}})
        );
        assert_eq!(
            calls[1].1,
            json!({"action": "getDefinition", "payload": {"site": "github.com", "tool": "open_pr"}})
        );
        assert_eq!(
            calls[2].1["payload"],
            json!({"taskId": "t1", "site": "github.com", "tool": "open_pr", "arguments": {"n": 1}})
        );
        assert_eq!(calls[3].1["payload"]["arguments"], json!({}));
        assert_eq!(
            run(&server, &["call-site-tool", "s", "t"])
                .unwrap_err()
                .to_string(),
            "--task <taskId> is required"
        );
        assert_eq!(
            run(&server, &["site-tool", "s"]).unwrap_err().to_string(),
            "missing required argument <tool>"
        );
    }

    #[test]
    fn tools_lists_and_explains_and_call_reaches_any_tool() {
        let server = fake();
        let listed = run(&server, &["tools"]).unwrap();
        assert!(
            listed
                .text
                .starts_with("task\n  The task tool.\nmemory\n  The memory tool."),
            "{}",
            listed.text
        );
        assert_eq!(listed.data.unwrap().as_array().map(Vec::len), Some(8));
        run(&server, &["tools", "help", "task.reply"]).unwrap();
        run(&server, &["tools", "help"]).unwrap();
        run(
            &server,
            &[
                "call",
                "workspace",
                "--args",
                r#"{"action": "get", "x": null}"#,
            ],
        )
        .unwrap();
        run(&server, &["call", "workspace", "--args", "  "]).unwrap();
        let calls = server.calls();
        assert_eq!(calls[0], ("help".into(), json!({"action": "task.reply"})));
        assert_eq!(calls[1], ("help".into(), json!({})));
        assert_eq!(calls[2], ("workspace".into(), json!({"action": "get"})));
        assert_eq!(calls[3], ("workspace".into(), json!({})));
        let err = |argv: &[&str]| run(&server, argv).unwrap_err().to_string();
        assert_eq!(err(&["call"]), "missing required argument <tool>");
        assert_eq!(
            err(&["call", "x", "--args", "[1]"]),
            "--args must be a JSON object"
        );
        assert!(err(&["call", "x", "--args", "{"]).starts_with("--args is not valid JSON: "));
        let bare = crate::mcp::fake::FakeServer {
            tools: json!([{"name": "x"}]),
            ..crate::mcp::fake::FakeServer::default()
        };
        assert_eq!(run(&bare, &["tools"]).unwrap().text, "x\n  ");
    }
}
