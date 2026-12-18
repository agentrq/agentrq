// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! Help, generated from the command table so it cannot go stale.

use std::fmt::Write as _;

use crate::args::{Kind, Opt};
use crate::commands::{self, Command, Group};
use crate::version::VERSION;

/// Options every command takes. A command's own option of the same name
/// (`memory save --version`) takes its place.
pub const GLOBAL_OPTIONS: &[Opt] = &[
    Opt::flag("json", "Print the raw JSON result instead of text"),
    Opt::value(
        "server",
        "Which server in .mcp.json to use (default: agentrq-workspace)",
    ),
    Opt::value(
        "config",
        "Path to an .mcp.json (default: nearest one upwards)",
    ),
    Opt::flag("help", "Show help for a command").short('h'),
    Opt::flag("version", "Print the version").short('V'),
];

fn render_options(options: &[Opt]) -> String {
    let rendered: Vec<(String, &str)> = options
        .iter()
        .map(|opt| {
            let mut flags = format!("--{}", opt.name);
            if let Some(short) = opt.short {
                let _ = write!(flags, ", -{short}");
            }
            if opt.kind == Kind::Value {
                flags.push_str(" <value>");
            }
            (flags, opt.description)
        })
        .collect();
    let width = rendered
        .iter()
        .map(|(flags, _)| flags.len())
        .max()
        .unwrap_or_default();
    rendered
        .iter()
        .map(|(flags, description)| format!("  {flags:<width$}  {description}"))
        .collect::<Vec<_>>()
        .join("\n")
}

fn list<'a>(rows: impl Iterator<Item = (String, &'a str)> + Clone) -> String {
    let width = rows
        .clone()
        .map(|(name, _)| name.len())
        .max()
        .unwrap_or_default();
    rows.map(|(name, summary)| format!("  {name:<width$}  {summary}"))
        .collect::<Vec<_>>()
        .join("\n")
}

/// Help for one command.
pub fn command_help(command: &Command) -> String {
    let mut lines = vec![
        command.summary.to_owned(),
        String::new(),
        format!("Usage: {}", command.usage),
    ];
    if !command.options.is_empty() {
        lines.extend([
            String::new(),
            "Options:".to_owned(),
            render_options(command.options),
        ]);
    }
    lines.extend([
        String::new(),
        "Global options:".to_owned(),
        render_options(GLOBAL_OPTIONS),
    ]);
    lines.join("\n")
}

/// Help for a family of commands, such as `task` or `memory`.
pub fn group_help(group: &Group) -> String {
    let name = group.segments.join(" ");
    let rows = group
        .members
        .iter()
        .map(|command| (command.name(), command.summary));
    format!(
        "Usage: agentrq-workspace {name} <command>\n\nCommands:\n{}\n\nRun `agentrq-workspace help {name} <command>` for one of them.",
        list(rows)
    )
}

/// The top-level help.
pub fn main_help() -> String {
    let all = commands::all();
    let rows = all
        .iter()
        .map(|command| (command.name(), command.summary))
        .chain([
            (
                "update".to_owned(),
                "Update this binary to the latest release now",
            ),
            ("help".to_owned(), "Show this help, or help for a command"),
        ]);
    format!(
        "agentrq-workspace {VERSION} — AgentRQ workspace client

Drives the workspace named by the .mcp.json in the current directory (or the
nearest one above it), using the same tools an agent would, without spending an
agent's tokens to do it.

A supervisor's folder also names the account's server, agentrq: commands use
agentrq-workspace there unless you pass --server agentrq.

Usage: agentrq-workspace <command> [options]

Commands:
{}

Global options:
{}

Text arguments accept @path to read a file and - to read stdin.
Attachments are given as plain file paths; downloads are written to disk and
the path is printed. You never handle base64.

It keeps itself up to date: at most once an hour, before a command, it checks
the latest GitHub release and replaces itself with it when it is newer and its
signature checks out.

Examples:
  agentrq-workspace workspace
  agentrq-workspace task next
  agentrq-workspace task create \"Ship the CLI\" --body @notes.md --attach ./diagram.png
  agentrq-workspace reply 0isnjTCkpW5 \"Done — logs attached\" --attach ./run.log
  agentrq-workspace attachment get att-42 --task 0isnjTCkpW5 --out ~/Downloads
  agentrq-workspace memory load
  echo \"the full note\" | agentrq-workspace memory save release-notes.md --content -

Environment:
  AGENTRQ_WS_URL               Use this server URL instead of reading .mcp.json
  AGENTRQ_WS_SERVER            Which server in .mcp.json to use
  AGENTRQ_WORKSPACE_NO_UPDATE  Set to 1 to never update itself",
        list(rows),
        render_options(GLOBAL_OPTIONS)
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn command_help_lists_its_options_then_the_global_ones() {
        let argv = vec!["attachment".to_owned(), "get".to_owned()];
        let (command, _) = commands::find(&argv).unwrap();
        let help = command_help(command);
        assert!(help.starts_with("Download an attachment to a file (no base64, ever)\n\nUsage: agentrq-workspace attachment get"));
        assert!(help.contains("Options:\n  --task, -t <value>  The task holding the attachment (required)\n  --out, -o <value>   Destination"));
        assert!(help.contains(
            "Global options:\n  --json            Print the raw JSON result instead of text\n"
        ));
        assert!(help.contains("  --version, -V     Print the version"));
        let workspace = commands::find(&["workspace".to_owned()]).unwrap().0;
        assert!(!command_help(workspace).contains("\nOptions:"));
    }

    #[test]
    fn group_help_lists_the_family() {
        let group = commands::find_group(&["memory".to_owned()]).unwrap();
        assert_eq!(
            group_help(&group),
            "Usage: agentrq-workspace memory <command>\n\nCommands:\n  memory load    Read a workspace memory (defaults to the index); its version goes to stderr\n  \
             memory save    Replace a workspace memory; when shared with a team, name your index <workspaceId>/memory.md\n  \
             memory delete  Delete a workspace memory\n\nRun `agentrq-workspace help memory <command>` for one of them."
        );
    }

    #[test]
    fn main_help_lists_every_command() {
        let help = main_help();
        assert!(help.starts_with(&format!(
            "agentrq-workspace {VERSION} — AgentRQ workspace client"
        )));
        for command in commands::all() {
            assert!(
                help.contains(&format!("  {} ", command.name())),
                "{}",
                command.name()
            );
        }
        assert!(help.contains("  help "));
        assert!(help.contains("  update "));
        assert!(help.ends_with("AGENTRQ_WORKSPACE_NO_UPDATE  Set to 1 to never update itself"));
        assert_eq!(list(std::iter::empty()), "");
        assert_eq!(render_options(&[]), "");
    }
}
