// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! The command table: a verb for every action of every workspace tool.
//!
//! Each command builds the payload its action takes and hands it to the
//! client, so what reaches the server is the same JSON an agent would send.

mod files;
mod knowledge;
mod pano;
mod tasks;
mod team;
mod tools;

use std::io::Read;
use std::path::Path;

use serde_json::{Map, Value};

use crate::args::{Opt, Parsed};
use crate::error::{Error, Result};
use crate::http::Transport;
use crate::mcp::{Client, ToolOutcome};

/// Everything a command may use.
pub struct Ctx<'a> {
    /// The workspace server.
    pub client: &'a Client<'a>,
    /// The parsed command line.
    pub args: &'a Parsed,
    /// Where `-` reads from.
    pub stdin: &'a mut dyn Read,
    /// The working directory, for relative `--out` paths.
    pub cwd: &'a Path,
    /// Where a download goes when no `--out` is given.
    pub temp: &'a Path,
    /// How public links (attachments, Pano files) are downloaded.
    pub downloads: &'a dyn Transport,
}

impl Ctx<'_> {
    /// Positional `index`, required: `name` names it in the error.
    pub fn required(&self, index: usize, name: &str) -> Result<String> {
        self.args
            .positionals
            .get(index)
            .filter(|value| !value.is_empty())
            .cloned()
            .ok_or_else(|| Error::usage(format!("missing required argument <{name}>")))
    }

    /// Positional `index`, if given.
    pub fn positional(&self, index: usize) -> Option<&str> {
        self.args.positionals.get(index).map(String::as_str)
    }

    /// Every positional joined by spaces: a search query, unquoted.
    pub fn query(&self) -> Option<String> {
        (!self.args.positionals.is_empty()).then(|| self.args.positionals.join(" "))
    }

    /// An option's value.
    pub fn value(&self, name: &str) -> Option<&str> {
        self.args.value(name)
    }

    /// Resolve a text argument: inline, `@file` or `-`.
    pub fn text(&mut self, value: Option<&str>, what: &str) -> Result<Option<String>> {
        crate::text::resolve(value, self.stdin, what)
    }

    /// Resolve the text of option `name`.
    pub fn text_option(&mut self, name: &str, what: &str) -> Result<Option<String>> {
        let value = self.args.value(name).map(str::to_owned);
        self.text(value.as_deref(), what)
    }

    /// Call `action` of `tool`; a server from before action tools gets
    /// `legacy` with the same payload.
    pub fn act(&self, tool: &str, action: &str, payload: Value, legacy: &str) -> Result<Outcome> {
        let payload = object(payload);
        self.client
            .call_action(tool, action, payload.clone(), Some((legacy, payload)))
            .map(Outcome::from)
    }

    /// Call `action` of `tool`, a tool born taking actions: no older form.
    pub fn action(&self, tool: &str, action: &str, payload: Value) -> Result<Outcome> {
        self.client
            .call_action(tool, action, object(payload), None)
            .map(Outcome::from)
    }

    /// The server's own help for an action tool, for one action when named.
    pub fn action_help(&self, tool: &str) -> Result<Outcome> {
        let payload = self
            .positional(0)
            .map(|topic| serde_json::json!({ "topic": topic }));
        self.client
            .call_tool(
                tool,
                object(serde_json::json!({ "action": "help", "payload": payload })),
            )
            .map(Outcome::from)
    }
}

/// What a command prints: its text, and for `--json` its data or the raw
/// result. A note goes to stderr.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct Outcome {
    /// What is printed, when not empty.
    pub text: String,
    /// What `--json` prints, before `result`.
    pub data: Option<Value>,
    /// The raw tool result.
    pub result: Option<Value>,
    /// A line for stderr, kept out of the output.
    pub note: Option<String>,
}

impl From<ToolOutcome> for Outcome {
    fn from(outcome: ToolOutcome) -> Self {
        Self {
            text: outcome.text,
            result: Some(outcome.result).filter(|result| !result.is_null()),
            ..Self::default()
        }
    }
}

/// One command.
pub struct Command {
    /// The words that name it: `["task", "get"]`.
    pub path: &'static [&'static str],
    /// One line for the lists.
    pub summary: &'static str,
    /// How it is called.
    pub usage: &'static str,
    /// Its own options, beside the global ones.
    pub options: &'static [Opt],
    /// What it does.
    pub run: fn(&mut Ctx<'_>) -> Result<Outcome>,
}

impl Command {
    /// Its name: the path's words.
    pub fn name(&self) -> String {
        self.path.join(" ")
    }

    /// The options it parses: the global ones, then its own, which replace a
    /// global one of the same name (`memory save --version`).
    pub fn parsed_options(&self) -> Vec<Opt> {
        crate::help::GLOBAL_OPTIONS
            .iter()
            .filter(|global| !self.options.iter().any(|own| own.name == global.name))
            .chain(self.options)
            .copied()
            .collect()
    }
}

/// Every command, in the order the help lists them.
pub fn all() -> Vec<&'static Command> {
    tasks::COMMANDS
        .iter()
        .chain(files::COMMANDS)
        .chain(knowledge::COMMANDS)
        .chain(pano::COMMANDS)
        .chain(tools::COMMANDS)
        .chain(team::COMMANDS)
        .collect()
}

/// The command `argv` names, longest path first, and the arguments after it.
pub fn find(argv: &[String]) -> Option<(&'static Command, &[String])> {
    let mut commands = all();
    commands.sort_by_key(|command| std::cmp::Reverse(command.path.len()));
    commands
        .into_iter()
        .find(|command| {
            command.path.len() <= argv.len()
                && command
                    .path
                    .iter()
                    .zip(argv)
                    .all(|(segment, arg)| segment == arg)
        })
        .map(|command| (command, &argv[command.path.len()..]))
}

/// A family of commands, such as `task`: the leading words and what they hold.
pub struct Group {
    /// The words given.
    pub segments: Vec<String>,
    /// The commands under them.
    pub members: Vec<&'static Command>,
}

/// The family `argv` names, so `task` on its own lists its commands rather
/// than saying "unknown command", which is a dead end for somebody exploring.
pub fn find_group(argv: &[String]) -> Option<Group> {
    let segments: Vec<String> = argv
        .iter()
        .take_while(|arg| !arg.starts_with('-'))
        .cloned()
        .collect();
    if segments.is_empty() {
        return None;
    }
    let members: Vec<&Command> = all()
        .into_iter()
        .filter(|command| {
            command.path.len() > segments.len()
                && segments
                    .iter()
                    .zip(command.path)
                    .all(|(segment, word)| segment == word)
        })
        .collect();
    (!members.is_empty()).then_some(Group { segments, members })
}

/// A JSON object from a `json!` literal; anything else is an empty object.
pub fn object(value: Value) -> Map<String, Value> {
    match value {
        Value::Object(map) => map,
        _ => Map::new(),
    }
}

/// A whole number at least `min`, from a flag's text.
pub fn whole(value: &str, flag: &str, min: u64) -> Result<u64> {
    let refuse = || {
        let floor = if min == 0 { "0 or more" } else { "1 or more" };
        Error::usage(format!("--{flag} must be a whole number, {floor}"))
    };
    let number: f64 = value.trim().parse().map_err(|_| refuse())?;
    let in_range = number.fract() == 0.0 && (0.0..9_007_199_254_740_992.0).contains(&number);
    #[expect(
        clippy::cast_possible_truncation,
        clippy::cast_sign_loss,
        reason = "checked whole and in range above"
    )]
    let whole = number as u64;
    if !in_range || whole < min {
        return Err(refuse());
    }
    Ok(whole)
}

/// An optional whole-number flag.
pub fn whole_flag(ctx: &Ctx<'_>, flag: &str, min: u64) -> Result<Option<u64>> {
    ctx.value(flag)
        .filter(|value| !value.is_empty())
        .map(|value| whole(value, flag, min))
        .transpose()
}

/// A `--version`, required to change something that exists.
pub fn required_version(ctx: &Ctx<'_>, why: &str) -> Result<u64> {
    let value = ctx
        .value("version")
        .ok_or_else(|| Error::usage(why.to_owned()))?;
    whole(value, "version", 1)
}

/// JSON given inline, `@file` or `-`, for `flag`.
pub fn json_option(ctx: &mut Ctx<'_>, flag: &str, what: &str) -> Result<Option<Value>> {
    let Some(raw) = ctx.text_option(flag, what)? else {
        return Ok(None);
    };
    serde_json::from_str(&raw)
        .map(Some)
        .map_err(|err| Error::usage(format!("--{flag} is not valid JSON: {err}")))
}

/// Tool arguments from `--args`; nothing given is `{}`.
pub fn read_args(ctx: &mut Ctx<'_>) -> Result<Map<String, Value>> {
    let raw = ctx
        .text_option("args", "the arguments")?
        .unwrap_or_default();
    if raw.trim().is_empty() {
        return Ok(Map::new());
    }
    match serde_json::from_str(&raw) {
        Ok(Value::Object(map)) => Ok(map),
        Ok(_) => Err(Error::usage("--args must be a JSON object")),
        Err(err) => Err(Error::usage(format!("--args is not valid JSON: {err}"))),
    }
}

/// Adds `--limit` and `--offset` to a search, as whole numbers.
pub fn with_paging(ctx: &Ctx<'_>, mut payload: Value) -> Result<Value> {
    for key in ["limit", "offset"] {
        if let Some(n) = ctx.value(key) {
            payload[key] = Value::from(whole(n, key, 0)?);
        }
    }
    Ok(payload)
}

#[cfg(test)]
pub(crate) mod testing {
    //! Running a command against the fake server.

    use super::*;
    use crate::mcp::fake::FakeServer;

    /// Downloads answered from a list: (url, status, body).
    #[derive(Default)]
    pub struct FakeDownloads {
        pub files: Vec<(String, u16, Vec<u8>)>,
        pub seen: std::cell::RefCell<Vec<String>>,
    }

    impl Transport for FakeDownloads {
        fn send(
            &self,
            request: &crate::http::Request<'_>,
        ) -> std::result::Result<crate::http::Response, String> {
            self.seen.borrow_mut().push(request.url.to_owned());
            self.files
                .iter()
                .find(|(url, _, _)| url == request.url)
                .map(|(_, status, body)| crate::http::Response {
                    status: *status,
                    headers: Vec::new(),
                    body: body.clone(),
                })
                .ok_or_else(|| "connection refused".to_owned())
        }
    }

    /// Runs `argv` (a command and its arguments) against `server`.
    pub fn run_with(
        server: &FakeServer,
        downloads: &FakeDownloads,
        cwd: &Path,
        stdin: &str,
        argv: &[&str],
    ) -> Result<Outcome> {
        let argv: Vec<String> = argv.iter().map(|s| (*s).to_owned()).collect();
        let (command, rest) = find(&argv).expect("a command");
        let parsed = crate::args::parse(rest, &command.parsed_options()).map_err(Error::usage)?;
        let client = Client::new("https://ws.test/mcp", Vec::new(), server, &drop, "0.0.0");
        let mut input = stdin.as_bytes();
        let mut ctx = Ctx {
            client: &client,
            args: &parsed,
            stdin: &mut input,
            cwd,
            temp: cwd,
            downloads,
        };
        (command.run)(&mut ctx)
    }

    /// Runs `argv` against `server` with no stdin and no downloads.
    pub fn run(server: &FakeServer, argv: &[&str]) -> Result<Outcome> {
        run_with(server, &FakeDownloads::default(), Path::new("/"), "", argv)
    }

    /// An action-tool server: every workspace tool takes a payload.
    pub fn fake() -> FakeServer {
        FakeServer::with_action_tools(&[
            "task",
            "memory",
            "skills",
            "workspace",
            "pano",
            "siteTools",
            "issue",
            "project",
        ])
    }

    /// A server from before action tools.
    pub fn legacy_server() -> FakeServer {
        FakeServer::default()
    }

    /// The one tools/call the server saw.
    pub fn only_call(server: &FakeServer) -> (String, Value) {
        let calls = server.calls();
        assert_eq!(calls.len(), 1, "{calls:?}");
        calls.into_iter().next().unwrap_or_default()
    }
}

#[cfg(test)]
mod tests {
    use super::testing::*;
    use super::*;
    use serde_json::json;

    fn strings(words: &[&str]) -> Vec<String> {
        words.iter().map(|s| (*s).to_owned()).collect()
    }

    #[test]
    fn every_command_has_a_unique_name_usage_and_summary() {
        let names: Vec<String> = all().iter().map(|c| c.name()).collect();
        let unique: std::collections::HashSet<&String> = names.iter().collect();
        assert_eq!(unique.len(), names.len(), "{names:?}");
        for command in all() {
            assert!(
                command
                    .usage
                    .starts_with(&format!("agentrq-workspace {}", command.name())),
                "{}",
                command.usage
            );
            assert_ne!(command.summary, "");
        }
    }

    #[test]
    fn the_cli_covers_every_tool_the_workspace_server_offers() {
        // Run each command against a server that records the tools called;
        // every tool of the server must be reached by at least one verb.
        let expected = [
            "help",
            "issue",
            "memory",
            "pano",
            "project",
            "siteTools",
            "skills",
            "task",
            "workspace",
        ];
        let mut reached = std::collections::BTreeSet::new();
        for command in all() {
            let server = fake();
            let _ = run(&server, command.path);
            reached.extend(server.calls().into_iter().map(|(name, _)| name));
        }
        assert_eq!(reached.into_iter().collect::<Vec<_>>(), expected);
    }

    #[test]
    fn finds_the_longest_command_and_its_arguments() {
        let argv = strings(&["tools", "help", "task"]);
        let (command, rest) = find(&argv).unwrap();
        assert_eq!(command.name(), "tools help");
        assert_eq!(rest, ["task"]);
        assert_eq!(find(&strings(&["tools"])).unwrap().0.name(), "tools");
        assert!(find(&strings(&["task"])).is_none());
        assert!(find(&strings(&["nope"])).is_none());
    }

    #[test]
    fn finds_a_family_only_for_a_real_prefix() {
        let group = find_group(&strings(&["task", "--help"])).unwrap();
        assert_eq!(group.segments, ["task"]);
        assert!(group.members.iter().all(|c| c.path[0] == "task"));
        assert!(find_group(&strings(&["--help"])).is_none());
        assert!(find_group(&strings(&["tools"])).is_some());
        assert!(find_group(&strings(&["task", "get"])).is_none());
        assert!(find_group(&strings(&["nope"])).is_none());
    }

    #[test]
    fn whole_numbers_are_checked() {
        assert_eq!(whole("3", "limit", 0).unwrap(), 3);
        assert_eq!(whole(" 2.0 ", "limit", 0).unwrap(), 2);
        assert_eq!(whole("0", "limit", 0).unwrap(), 0);
        assert_eq!(
            whole("0", "version", 1).unwrap_err().to_string(),
            "--version must be a whole number, 1 or more"
        );
        assert_eq!(
            whole("1.5", "limit", 0).unwrap_err().to_string(),
            "--limit must be a whole number, 0 or more"
        );
        assert!(whole("-1", "limit", 0).is_err());
        assert!(whole("x", "limit", 0).is_err());
        assert!(whole("1e300", "limit", 0).is_err());
    }

    #[test]
    fn object_takes_only_objects() {
        assert!(object(json!([1])).is_empty());
        assert_eq!(object(json!({"a": 1}))["a"], 1);
    }
}
