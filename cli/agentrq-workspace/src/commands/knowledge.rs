// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! The workspace's memory and its skills.

use serde_json::{Value, json};

use super::{Command, Ctx, Outcome, whole, with_paging};
use crate::args::Opt;
use crate::error::{Error, Result};

const CONTENT: Opt =
    Opt::value("content", "The full new content (@file or - for stdin)").short('C');

pub(super) const COMMANDS: &[Command] = &[
    Command {
        path: &["memory", "load"],
        summary: "Read a workspace memory (defaults to the index); its version goes to stderr",
        usage: "agentrq-workspace memory load [name]",
        options: &[],
        run: memory_load,
    },
    Command {
        path: &["memory", "save"],
        summary: "Replace a workspace memory; when shared with a team, name your index <workspaceId>/memory.md",
        usage: "agentrq-workspace memory save [name] --content TEXT|@file|- [--version N]",
        options: &[
            CONTENT,
            Opt::value(
                "version",
                "The version memory load printed; required to change a memory that exists, refused if it changed since",
            )
            .short('v'),
        ],
        run: memory_save,
    },
    Command {
        path: &["memory", "delete"],
        summary: "Delete a workspace memory",
        usage: "agentrq-workspace memory delete [name]",
        options: &[],
        run: |ctx| ctx.act("memory", "delete", json!({ "name": ctx.positional(0) }), "deleteMemory"),
    },
    Command {
        path: &["skill", "search"],
        summary: "Find the skills this workspace can use, by name or description",
        usage: "agentrq-workspace skill search [q] [--limit N] [--offset N]",
        options: &[
            Opt::value("limit", "How many to return (at most 100; default all)"),
            Opt::value("offset", "How many matches to skip"),
        ],
        run: |ctx| {
            let payload = with_paging(ctx, json!({ "q": ctx.query() }))?;
            ctx.act("skills", "search", payload, "searchSkills")
        },
    },
    Command {
        path: &["skill", "load"],
        summary: "Read a skill file (skill://<name> reads its SKILL.md)",
        usage: "agentrq-workspace skill load <uri>",
        options: &[],
        run: |ctx| ctx.act("skills", "load", json!({ "uri": ctx.required(0, "uri")? }), "loadSkill"),
    },
    Command {
        path: &["skill", "save"],
        summary: "Replace a file of one of this workspace's skills",
        usage: "agentrq-workspace skill save <uri> --content TEXT|@file|- [--version N] [--team | --no-team] [--team-workspace NAME]",
        options: &[
            CONTENT,
            Opt::value(
                "version",
                "The version skill load printed; required to replace a file of a skill shared with your team, refused if it changed since",
            )
            .short('v'),
            Opt::flag(
                "team",
                "Put a new skill in the team workspace this workspace is shared into (the default there)",
            ),
            Opt::flag(
                "no-team",
                "Keep a new skill in your own account rather than the team workspace this workspace is shared into",
            ),
            Opt::value(
                "team-workspace",
                "The team workspace a new skill goes to, when this workspace is shared into more than one",
            ),
        ],
        run: skill_save,
    },
    Command {
        path: &["skill", "delete"],
        summary: "Delete a skill (skill://<name>) or one of its files",
        usage: "agentrq-workspace skill delete <uri>",
        options: &[],
        run: |ctx| ctx.act("skills", "delete", json!({ "uri": ctx.required(0, "uri")? }), "deleteSkill"),
    },
];

fn memory_load(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let outcome = ctx.act(
        "memory",
        "load",
        json!({ "name": ctx.positional(0) }),
        "loadMemory",
    )?;
    // The server sends the memory, then its version in a block of its own:
    // the version goes to stderr, so `memory load > notes.md` is the memory.
    let split = {
        let blocks: Vec<&str> = outcome
            .result
            .as_ref()
            .and_then(|result| result.get("content"))
            .and_then(Value::as_array)
            .map(|content| {
                content
                    .iter()
                    .filter_map(|block| block.get("text").and_then(Value::as_str))
                    .collect()
            })
            .unwrap_or_default();
        match blocks.as_slice() {
            [memory, version @ ..] if !version.is_empty() => {
                Some(((*memory).to_owned(), version.join("\n")))
            }
            _ => None,
        }
    };
    Ok(match split {
        Some((text, note)) => Outcome {
            text,
            note: Some(note),
            ..outcome
        },
        None => outcome,
    })
}

/// `--content`, required.
fn content(ctx: &mut Ctx<'_>, what: &str) -> Result<String> {
    if ctx.value("content").is_none() {
        return Err(Error::usage(
            "--content is required (use @file or - to read from stdin)",
        ));
    }
    Ok(ctx.text_option("content", what)?.unwrap_or_default())
}

/// An optional `--version`, 1 or more.
fn version(ctx: &Ctx<'_>) -> Result<Option<u64>> {
    ctx.value("version")
        .map(|v| whole(v, "version", 1))
        .transpose()
}

fn memory_save(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let content = content(ctx, "the memory content")?;
    let payload =
        json!({ "name": ctx.positional(0), "content": content, "version": version(ctx)? });
    ctx.act("memory", "save", payload, "saveMemory")
}

fn skill_save(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let uri = ctx.required(0, "uri")?;
    let content = content(ctx, "the skill file")?;
    let version = version(ctx)?;
    let (team, no_team) = (ctx.args.flag("team"), ctx.args.flag("no-team"));
    let team_workspace = ctx.value("team-workspace");
    if team && no_team {
        return Err(Error::usage("--team and --no-team cannot be used together"));
    }
    if no_team && team_workspace.is_some() {
        return Err(Error::usage(
            "--no-team and --team-workspace cannot be used together",
        ));
    }
    let team = (team || no_team).then_some(team);
    let payload = json!({ "uri": uri, "content": content, "version": version, "team": team, "teamWorkspace": team_workspace });
    ctx.act("skills", "save", payload, "saveSkill")
}

#[cfg(test)]
mod tests {
    use super::super::testing::*;
    use serde_json::json;

    #[test]
    fn memory_load_puts_the_version_on_stderr() {
        let server = fake();
        server.reply_json(200, &json!({"jsonrpc": "2.0", "id": 4, "result": {"content": [{"type": "text", "text": "# Memory"}, {"type": "text", "text": "Version 3: send it"}]}}));
        let outcome = run(&server, &["memory", "load", "notes.md"]).unwrap();
        assert_eq!(outcome.text, "# Memory");
        assert_eq!(outcome.note.as_deref(), Some("Version 3: send it"));
        assert_eq!(
            only_call(&server).1,
            json!({"action": "load", "payload": {"name": "notes.md"}})
        );

        let single = fake();
        let outcome = run(&single, &["memory", "load"]).unwrap();
        assert_eq!((outcome.text.as_str(), outcome.note), ("ok", None));
        assert_eq!(
            only_call(&single).1,
            json!({"action": "load", "payload": {}})
        );

        let empty = fake();
        empty.reply_json(200, &json!({"jsonrpc": "2.0", "id": 4, "result": {}}));
        assert_eq!(run(&empty, &["memory", "load"]).unwrap().note, None);
    }

    #[test]
    fn memory_save_and_delete_send_name_content_and_version() {
        let server = fake();
        run_with(
            &server,
            &FakeDownloads::default(),
            std::path::Path::new("/"),
            "full note",
            &["memory", "save", "a.md", "--content", "-", "-v", "2"],
        )
        .unwrap();
        run(&server, &["memory", "delete", "a.md"]).unwrap();
        let calls = server.calls();
        assert_eq!(
            calls[0].1,
            json!({"action": "save", "payload": {"name": "a.md", "content": "full note", "version": 2}})
        );
        assert_eq!(
            calls[1].1,
            json!({"action": "delete", "payload": {"name": "a.md"}})
        );
        assert_eq!(
            run(&server, &["memory", "save"]).unwrap_err().to_string(),
            "--content is required (use @file or - to read from stdin)"
        );
        assert_eq!(
            run(
                &server,
                &["memory", "save", "--content", "x", "--version", "0"]
            )
            .unwrap_err()
            .to_string(),
            "--version must be a whole number, 1 or more"
        );
        let old = legacy_server();
        run(&old, &["memory", "save", "--content", "x"]).unwrap();
        assert_eq!(
            only_call(&old),
            ("saveMemory".into(), json!({"content": "x"}))
        );
    }

    #[test]
    fn skill_commands_send_their_payloads() {
        let server = fake();
        run(
            &server,
            &[
                "skill", "search", "release", "notes", "--limit", "5", "--offset", "0",
            ],
        )
        .unwrap();
        run(&server, &["skill", "search"]).unwrap();
        run(&server, &["skill", "load", "skill://x"]).unwrap();
        run(&server, &["skill", "delete", "skill://x"]).unwrap();
        run(
            &server,
            &[
                "skill",
                "save",
                "skill://x",
                "-C",
                "body",
                "--version",
                "4",
                "--team",
            ],
        )
        .unwrap();
        run(
            &server,
            &["skill", "save", "skill://x", "-C", "body", "--no-team"],
        )
        .unwrap();
        run(
            &server,
            &[
                "skill",
                "save",
                "skill://x",
                "-C",
                "body",
                "--team-workspace",
                "Team",
            ],
        )
        .unwrap();
        let payloads: Vec<_> = server
            .calls()
            .into_iter()
            .map(|(_, a)| (a["action"].clone(), a["payload"].clone()))
            .collect();
        assert_eq!(
            payloads,
            [
                (
                    json!("search"),
                    json!({"q": "release notes", "limit": 5, "offset": 0})
                ),
                (json!("search"), json!({})),
                (json!("load"), json!({"uri": "skill://x"})),
                (json!("delete"), json!({"uri": "skill://x"})),
                (
                    json!("save"),
                    json!({"uri": "skill://x", "content": "body", "version": 4, "team": true})
                ),
                (
                    json!("save"),
                    json!({"uri": "skill://x", "content": "body", "team": false})
                ),
                (
                    json!("save"),
                    json!({"uri": "skill://x", "content": "body", "teamWorkspace": "Team"})
                ),
            ]
        );
    }

    #[test]
    fn skill_save_refuses_contradictions() {
        let server = fake();
        let err = |argv: &[&str]| run(&server, argv).unwrap_err().to_string();
        assert_eq!(
            err(&[
                "skill",
                "save",
                "skill://x",
                "-C",
                "b",
                "--team",
                "--no-team"
            ]),
            "--team and --no-team cannot be used together"
        );
        assert_eq!(
            err(&[
                "skill",
                "save",
                "skill://x",
                "-C",
                "b",
                "--no-team",
                "--team-workspace",
                "T"
            ]),
            "--no-team and --team-workspace cannot be used together"
        );
        assert_eq!(err(&["skill", "save"]), "missing required argument <uri>");
        assert_eq!(err(&["skill", "load"]), "missing required argument <uri>");
        assert_eq!(err(&["skill", "delete"]), "missing required argument <uri>");
        assert_eq!(
            err(&["skill", "search", "--limit", "-1"]),
            "Option '--limit' argument is ambiguous.\nDid you forget to specify the option argument for '--limit'?\nTo specify an option argument starting with a dash use '--limit=-XYZ'."
        );
        assert_eq!(
            err(&["skill", "search", "--limit=-1"]),
            "--limit must be a whole number, 0 or more"
        );
        assert_eq!(server.calls(), []);
    }
}
