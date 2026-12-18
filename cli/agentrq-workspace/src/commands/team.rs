// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! A team's projects and issues: the `issue` and `project` tools a server
//! with teams offers. A server without them answers that the tool is unknown.

use serde_json::{Value, json};

use super::{Command, Ctx, Outcome, object, required_version, whole, whole_flag};
use crate::args::Opt;
use crate::error::{Error, Result};

const CHANGE_VERSION: &str =
    "--version is required to change it: the version you read (get prints it)";

const DESCRIPTION: Opt =
    Opt::value("description", "Its description (@file or - for stdin)").short('d');
const STATUS: Opt = Opt::value("status", "Its status").short('s');
const PRIORITY: Opt = Opt::value("priority", "Its priority").short('p');
const MILESTONE: Opt = Opt::value("milestone", "The milestone's id");
const PARENT: Opt = Opt::value("parent", "The parent issue's id");
const ASSIGNEE: Opt = Opt::value("assignee", "The assignee's user id");
const DUE: Opt = Opt::value("due", "Its due date, YYYY-MM-DD");
const VERSION: Opt = Opt::value(
    "version",
    "The version you read; refused if it changed since",
)
.short('v');
const TARGET: Opt = Opt::value("target", "Its target date, YYYY-MM-DD");
const PROJECT_FIELDS: [Opt; 8] = [
    Opt::value("summary", "One line on what it is"),
    DESCRIPTION,
    Opt::value("icon", "Its icon"),
    Opt::value("color", "Its color"),
    STATUS,
    PRIORITY,
    Opt::value("lead", "The lead's user id"),
    Opt::value("start", "Its start date, YYYY-MM-DD"),
];

pub(super) const COMMANDS: &[Command] = &[
    Command {
        path: &["issue", "search"],
        summary: "Find a team's issues by text, project, milestone, status or person",
        usage: "agentrq-workspace issue search [q] [--project ID] [--status S] [--assignee ID] [--blocked] [--limit N] [--cursor C]",
        options: &[
            Opt::value("project", "Only this project's issues"),
            MILESTONE,
            STATUS,
            PRIORITY,
            ASSIGNEE,
            Opt::value("worked-by", "Only issues this workspace or agent worked on"),
            PARENT,
            Opt::flag("blocked", "Only blocked issues"),
            Opt::value("limit", "How many to return"),
            Opt::value("cursor", "Where the previous page ended"),
        ],
        run: issue_search,
    },
    Command {
        path: &["issue", "get"],
        summary: "Read an issue, with its version",
        usage: "agentrq-workspace issue get <issueId>",
        options: &[],
        run: |ctx| {
            ctx.action(
                "issue",
                "get",
                json!({ "issueId": ctx.required(0, "issueId")? }),
            )
        },
    },
    Command {
        path: &["issue", "create"],
        summary: "Open an issue in a project",
        usage: "agentrq-workspace issue create <title> --project ID [--description TEXT|@file|-] [--status S] [--priority P] [--assignee ID] [--due DATE]",
        options: &[
            Opt::value("project", "The project it belongs to (required)"),
            DESCRIPTION,
            STATUS,
            PRIORITY,
            MILESTONE,
            PARENT,
            ASSIGNEE,
            DUE,
        ],
        run: issue_create,
    },
    Command {
        path: &["issue", "update"],
        summary: "Change an issue; only the fields given change",
        usage: "agentrq-workspace issue update <issueId> --version N [--title T] [--description TEXT|@file|-] [--status S] [--priority P] [--assignee ID] [--due DATE]",
        options: &[
            VERSION,
            Opt::value("title", "Its new title").short('T'),
            DESCRIPTION,
            STATUS,
            PRIORITY,
            MILESTONE,
            PARENT,
            ASSIGNEE,
            DUE,
        ],
        run: issue_update,
    },
    Command {
        path: &["issue", "help"],
        summary: "Show the issue tool's actions, or one action's payload",
        usage: "agentrq-workspace issue help [action]",
        options: &[],
        run: |ctx| ctx.action_help("issue"),
    },
    Command {
        path: &["project", "get"],
        summary: "Read a project, with its milestones and version",
        usage: "agentrq-workspace project get <projectId>",
        options: &[],
        run: |ctx| {
            ctx.action(
                "project",
                "get",
                json!({ "projectId": ctx.required(0, "projectId")? }),
            )
        },
    },
    Command {
        path: &["project", "create"],
        summary: "Start a project",
        usage: "agentrq-workspace project create <name> [--summary TEXT] [--description TEXT|@file|-] [--team ID] [--issue-key KEY] [--target DATE]",
        options: &[
            PROJECT_FIELDS[0],
            PROJECT_FIELDS[1],
            PROJECT_FIELDS[2],
            PROJECT_FIELDS[3],
            PROJECT_FIELDS[4],
            PROJECT_FIELDS[5],
            PROJECT_FIELDS[6],
            PROJECT_FIELDS[7],
            TARGET,
            Opt::value(
                "team",
                "The team it belongs to, when you are in more than one",
            ),
            Opt::value("issue-key", "The prefix of its issues' keys, such as WEB"),
        ],
        run: project_create,
    },
    Command {
        path: &["project", "update"],
        summary: "Change a project; only the fields given change",
        usage: "agentrq-workspace project update <projectId> --version N [--name N] [--summary TEXT] [--status S] [--target DATE]",
        options: &[
            VERSION,
            Opt::value("name", "Its new name"),
            PROJECT_FIELDS[0],
            PROJECT_FIELDS[1],
            PROJECT_FIELDS[2],
            PROJECT_FIELDS[3],
            PROJECT_FIELDS[4],
            PROJECT_FIELDS[5],
            PROJECT_FIELDS[6],
            PROJECT_FIELDS[7],
            TARGET,
        ],
        run: project_update,
    },
    Command {
        path: &["project", "add-milestone"],
        summary: "Add a milestone to a project",
        usage: "agentrq-workspace project add-milestone <projectId> <name> [--description TEXT|@file|-] [--target DATE]",
        options: &[DESCRIPTION, TARGET],
        run: add_milestone,
    },
    Command {
        path: &["project", "update-milestone"],
        summary: "Change a project's milestone; only the fields given change",
        usage: "agentrq-workspace project update-milestone <projectId> <milestoneId> --version N [--name N] [--target DATE] [--sort-order N]",
        options: &[
            VERSION,
            Opt::value("name", "Its new name"),
            DESCRIPTION,
            TARGET,
            Opt::value("sort-order", "Its place among the project's milestones"),
        ],
        run: update_milestone,
    },
    Command {
        path: &["project", "help"],
        summary: "Show the project tool's actions, or one action's payload",
        usage: "agentrq-workspace project help [action]",
        options: &[],
        run: |ctx| ctx.action_help("project"),
    },
];

fn issue_search(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let payload = json!({
        "q": ctx.query(),
        "projectId": ctx.value("project"),
        "milestoneId": ctx.value("milestone"),
        "status": ctx.value("status"),
        "priority": ctx.value("priority"),
        "assignee": ctx.value("assignee"),
        "workedBy": ctx.value("worked-by"),
        "parentId": ctx.value("parent"),
        "blocked": ctx.args.flag("blocked").then_some(true),
        "limit": whole_flag(ctx, "limit", 1)?,
        "cursor": ctx.value("cursor"),
    });
    ctx.action("issue", "search", payload)
}

/// The fields an issue's create and update share.
fn issue_fields(ctx: &mut Ctx<'_>) -> Result<Value> {
    Ok(json!({
        "description": ctx.text_option("description", "the description")?,
        "status": ctx.value("status"),
        "priority": ctx.value("priority"),
        "milestoneId": ctx.value("milestone"),
        "parentId": ctx.value("parent"),
        "assigneeUserId": ctx.value("assignee"),
        "dueDate": ctx.value("due"),
    }))
}

fn merge(head: Value, fields: Value) -> Value {
    let mut merged = object(head);
    merged.extend(object(fields));
    Value::Object(merged)
}

fn issue_create(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let title = ctx.required(0, "title")?;
    let Some(project) = ctx
        .value("project")
        .filter(|p| !p.is_empty())
        .map(str::to_owned)
    else {
        return Err(Error::usage("--project <projectId> is required"));
    };
    let payload = merge(
        json!({ "projectId": project, "title": title }),
        issue_fields(ctx)?,
    );
    ctx.action("issue", "create", payload)
}

fn issue_update(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let issue = ctx.required(0, "issueId")?;
    let version = required_version(ctx, CHANGE_VERSION)?;
    let head = json!({ "issueId": issue, "version": version, "title": ctx.value("title") });
    let payload = merge(head, issue_fields(ctx)?);
    ctx.action("issue", "update", payload)
}

/// The fields a project's create and update share.
fn project_fields(ctx: &mut Ctx<'_>) -> Result<Value> {
    Ok(json!({
        "summary": ctx.value("summary"),
        "description": ctx.text_option("description", "the description")?,
        "icon": ctx.value("icon"),
        "color": ctx.value("color"),
        "status": ctx.value("status"),
        "priority": ctx.value("priority"),
        "leadUserId": ctx.value("lead"),
        "startDate": ctx.value("start"),
        "targetDate": ctx.value("target"),
    }))
}

fn project_create(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let name = ctx.required(0, "name")?;
    let head =
        json!({ "name": name, "teamId": ctx.value("team"), "issueKey": ctx.value("issue-key") });
    let payload = merge(head, project_fields(ctx)?);
    ctx.action("project", "create", payload)
}

fn project_update(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let project = ctx.required(0, "projectId")?;
    let version = required_version(ctx, CHANGE_VERSION)?;
    let head = json!({ "projectId": project, "version": version, "name": ctx.value("name") });
    let payload = merge(head, project_fields(ctx)?);
    ctx.action("project", "update", payload)
}

fn add_milestone(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let project = ctx.required(0, "projectId")?;
    let name = ctx.required(1, "name")?;
    let payload = json!({
        "projectId": project,
        "name": name,
        "description": ctx.text_option("description", "the description")?,
        "targetDate": ctx.value("target"),
    });
    ctx.action("project", "addMilestone", payload)
}

fn update_milestone(ctx: &mut Ctx<'_>) -> Result<Outcome> {
    let project = ctx.required(0, "projectId")?;
    let milestone = ctx.required(1, "milestoneId")?;
    let version = required_version(ctx, CHANGE_VERSION)?;
    let sort_order = ctx
        .value("sort-order")
        .map(|n| whole(n, "sort-order", 0))
        .transpose()?;
    let payload = json!({
        "projectId": project,
        "milestoneId": milestone,
        "version": version,
        "name": ctx.value("name"),
        "description": ctx.text_option("description", "the description")?,
        "targetDate": ctx.value("target"),
        "sortOrder": sort_order,
    });
    ctx.action("project", "updateMilestone", payload)
}

#[cfg(test)]
mod tests {
    use super::super::testing::*;
    use serde_json::json;

    fn payloads(server: &crate::mcp::fake::FakeServer) -> Vec<(String, serde_json::Value)> {
        server
            .calls()
            .into_iter()
            .map(|(_, a)| {
                (
                    a["action"].as_str().unwrap_or_default().to_owned(),
                    a["payload"].clone(),
                )
            })
            .collect()
    }

    #[test]
    fn issue_commands_send_their_fields() {
        let server = fake();
        let argv: &[&[&str]] = &[
            &[
                "issue",
                "search",
                "login",
                "bug",
                "--project",
                "p1",
                "--milestone",
                "m1",
                "--status",
                "todo",
                "--priority",
                "high",
                "--assignee",
                "u1",
                "--worked-by",
                "w1",
                "--parent",
                "i0",
                "--blocked",
                "--limit",
                "10",
                "--cursor",
                "c1",
            ],
            &["issue", "search"],
            &["issue", "get", "i1"],
            &[
                "issue",
                "create",
                "Fix login",
                "--project",
                "p1",
                "-d",
                "steps",
                "--due",
                "2027-01-02",
                "--assignee",
                "u2",
            ],
            &[
                "issue", "update", "i1", "-v", "3", "--title", "Fixed", "--status", "done",
            ],
            &["issue", "help", "search"],
        ];
        for args in argv {
            run(&server, args).unwrap();
        }
        let expected = [
            (
                "search",
                json!({"q": "login bug", "projectId": "p1", "milestoneId": "m1", "status": "todo", "priority": "high", "assignee": "u1", "workedBy": "w1", "parentId": "i0", "blocked": true, "limit": 10, "cursor": "c1"}),
            ),
            ("search", json!({})),
            ("get", json!({"issueId": "i1"})),
            (
                "create",
                json!({"projectId": "p1", "title": "Fix login", "description": "steps", "assigneeUserId": "u2", "dueDate": "2027-01-02"}),
            ),
            (
                "update",
                json!({"issueId": "i1", "version": 3, "title": "Fixed", "status": "done"}),
            ),
            ("help", json!({"topic": "search"})),
        ];
        let expected: Vec<(String, serde_json::Value)> = expected
            .into_iter()
            .map(|(a, p)| (a.to_owned(), p))
            .collect();
        assert_eq!(payloads(&server), expected);
    }

    #[test]
    fn issue_commands_refuse_what_is_missing() {
        let server = fake();
        let err = |argv: &[&str]| run(&server, argv).unwrap_err().to_string();
        assert_eq!(
            err(&["issue", "create", "T"]),
            "--project <projectId> is required"
        );
        assert_eq!(
            err(&["issue", "create"]),
            "missing required argument <title>"
        );
        assert_eq!(
            err(&["issue", "update", "i1"]),
            "--version is required to change it: the version you read (get prints it)"
        );
        assert_eq!(
            err(&["issue", "get"]),
            "missing required argument <issueId>"
        );
        assert_eq!(
            err(&["issue", "search", "--limit", "0"]),
            "--limit must be a whole number, 1 or more"
        );
        assert_eq!(server.calls(), []);
    }

    #[test]
    fn project_commands_send_their_fields() {
        let server = fake();
        let argv: &[&[&str]] = &[
            &["project", "get", "p1"],
            &[
                "project",
                "create",
                "Web",
                "--summary",
                "S",
                "-d",
                "D",
                "--icon",
                "rocket",
                "--color",
                "blue",
                "-s",
                "active",
                "-p",
                "high",
                "--lead",
                "u1",
                "--start",
                "2027-01-01",
                "--target",
                "2027-02-01",
                "--team",
                "t1",
                "--issue-key",
                "WEB",
            ],
            &["project", "update", "p1", "-v", "2", "--name", "Web 2"],
            &[
                "project",
                "add-milestone",
                "p1",
                "Beta",
                "--target",
                "2027-03-01",
            ],
            &[
                "project",
                "update-milestone",
                "p1",
                "m1",
                "-v",
                "1",
                "--sort-order",
                "0",
                "--name",
                "GA",
            ],
            &["project", "help"],
        ];
        for args in argv {
            run(&server, args).unwrap();
        }
        let expected = [
            ("get", json!({"projectId": "p1"})),
            (
                "create",
                json!({"name": "Web", "teamId": "t1", "issueKey": "WEB", "summary": "S", "description": "D", "icon": "rocket", "color": "blue", "status": "active", "priority": "high", "leadUserId": "u1", "startDate": "2027-01-01", "targetDate": "2027-02-01"}),
            ),
            (
                "update",
                json!({"projectId": "p1", "version": 2, "name": "Web 2"}),
            ),
            (
                "addMilestone",
                json!({"projectId": "p1", "name": "Beta", "targetDate": "2027-03-01"}),
            ),
            (
                "updateMilestone",
                json!({"projectId": "p1", "milestoneId": "m1", "version": 1, "name": "GA", "sortOrder": 0}),
            ),
            ("help", serde_json::Value::Null),
        ];
        let expected: Vec<(String, serde_json::Value)> = expected
            .into_iter()
            .map(|(a, p)| (a.to_owned(), p))
            .collect();
        assert_eq!(payloads(&server), expected);
    }

    #[test]
    fn project_commands_refuse_what_is_missing() {
        let server = fake();
        let err = |argv: &[&str]| run(&server, argv).unwrap_err().to_string();
        assert_eq!(
            err(&["project", "create"]),
            "missing required argument <name>"
        );
        assert_eq!(
            err(&["project", "update", "p1"]),
            "--version is required to change it: the version you read (get prints it)"
        );
        assert_eq!(
            err(&["project", "add-milestone", "p1"]),
            "missing required argument <name>"
        );
        assert_eq!(
            err(&[
                "project",
                "update-milestone",
                "p1",
                "m1",
                "-v",
                "1",
                "--sort-order",
                "x"
            ]),
            "--sort-order must be a whole number, 0 or more"
        );
        assert_eq!(
            err(&["project", "update-milestone", "p1"]),
            "missing required argument <milestoneId>"
        );
        assert_eq!(
            err(&["project", "get"]),
            "missing required argument <projectId>"
        );
    }

    #[test]
    fn issue_and_project_always_take_an_action() {
        // Tools born with actions have no older form to fall back to.
        let old = legacy_server();
        run(&old, &["issue", "get", "i1"]).unwrap();
        assert_eq!(
            only_call(&old),
            (
                "issue".into(),
                json!({"action": "get", "payload": {"issueId": "i1"}})
            )
        );
    }
}
