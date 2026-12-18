// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! From a command line to a printed answer and an exit code.

use std::io::{self, Read, Write};
use std::path::PathBuf;
use std::time::Duration;

use crate::commands::{self, Ctx, Outcome};
use crate::config::{Lookup, resolve_server};
use crate::error::Error;
use crate::help::{command_help, group_help, main_help};
use crate::http::Transport;
use crate::mcp::Client;
use crate::update;
use crate::version::VERSION;

/// Everything outside the process a command may touch, passed in so every
/// command can run against fakes.
pub struct System<'a> {
    /// The working directory.
    pub cwd: PathBuf,
    /// Where a download goes when no `--out` is given.
    pub temp: PathBuf,
    /// An environment variable, unset or empty as `None`.
    pub var: &'a dyn Fn(&str) -> Option<String>,
    /// How the workspace server is reached.
    pub server: &'a dyn Transport,
    /// How public links are downloaded.
    pub downloads: &'a dyn Transport,
    /// How a rate limit is waited out.
    pub sleep: &'a dyn Fn(Duration),
    /// Checks for a newer release now, and updates to it.
    pub update: &'a dyn Fn() -> std::result::Result<update::Outcome, String>,
}

/// The process's standard streams.
pub struct Io<'a> {
    /// Where `-` reads from.
    pub stdin: &'a mut dyn Read,
    /// Where answers go.
    pub stdout: &'a mut dyn Write,
    /// Where errors and notes go.
    pub stderr: &'a mut dyn Write,
}

/// Run one command line and return the exit code.
pub fn run(args: &[String], system: &System<'_>, io: &mut Io<'_>) -> u8 {
    let done = dispatch(args, system, io).and_then(|code| {
        io.stdout.flush()?;
        Ok(code)
    });
    match done {
        Ok(code) => code,
        // Somebody piped the output into `head`: what they wanted was printed.
        Err(Failure::Closed) => 0,
        Err(Failure::Error(err)) => {
            let _ = writeln!(io.stderr, "agentrq-workspace: {err}");
            1
        }
    }
}

enum Failure {
    Error(Error),
    Closed,
}

impl From<Error> for Failure {
    fn from(err: Error) -> Self {
        Self::Error(err)
    }
}

impl From<io::Error> for Failure {
    fn from(err: io::Error) -> Self {
        if err.kind() == io::ErrorKind::BrokenPipe {
            Self::Closed
        } else {
            Self::Error(Error::usage(format!("cannot write the output: {err}")))
        }
    }
}

fn dispatch(
    args: &[String],
    system: &System<'_>,
    io: &mut Io<'_>,
) -> std::result::Result<u8, Failure> {
    let mut args = args.to_vec();
    // `--help "memory load"` reads as `help memory load`: a leading help flag
    // asks for the help of whatever follows. A quoted "memory load" is one
    // argument, so it is split into words.
    if matches!(args.first().map(String::as_str), Some("--help" | "-h")) {
        let words = args[1..]
            .iter()
            .flat_map(|arg| arg.split_whitespace().map(str::to_owned))
            .collect::<Vec<_>>();
        args = std::iter::once("help".to_owned()).chain(words).collect();
    }
    match args.first().map(String::as_str) {
        None => return print(io, &main_help()),
        Some("help") => return help(&args[1..], io),
        Some("--version" | "-V" | "version") => return print(io, VERSION),
        Some("update") if args.len() == 1 => return self_update(system, io),
        _ => {}
    }

    let Some((command, rest)) = commands::find(&args) else {
        // `task` on its own names a family, not a command: listing what it
        // holds is the useful answer, still a failure unless help was asked.
        if let Some(group) = commands::find_group(&args) {
            print(io, &group_help(&group))?;
            return Ok(u8::from(
                !args.iter().any(|arg| arg == "--help" || arg == "-h"),
            ));
        }
        let names: Vec<String> = commands::all()
            .iter()
            .map(|command| command.name())
            .collect();
        return Err(Error::usage(format!(
            "unknown command \"{}\".\nTry one of: {}\nRun `agentrq-workspace help` for the full list.",
            args.join(" "),
            names.join(", ")
        ))
        .into());
    };

    let parsed = crate::args::parse(rest, &command.parsed_options())
        .map_err(|err| Error::usage(format!("{err}\n\nUsage: {}", command.usage)))?;
    if parsed.flag("help") {
        return print(io, &command_help(command));
    }
    // A command's own --version (pano save's, memory save's) takes a value:
    // only the global one is a flag.
    if parsed.flag("version") {
        return print(io, VERSION);
    }

    let env_url = (system.var)("AGENTRQ_WS_URL");
    let env_server = (system.var)("AGENTRQ_WS_SERVER");
    let server = resolve_server(&Lookup {
        cwd: &system.cwd,
        config_path: parsed.value("config"),
        server_name: parsed.value("server"),
        env_url: env_url.as_deref(),
        env_server: env_server.as_deref(),
    })?;
    let client = Client::new(
        &server.url,
        server.headers,
        system.server,
        system.sleep,
        VERSION,
    );
    let outcome = {
        let mut ctx = Ctx {
            client: &client,
            args: &parsed,
            stdin: io.stdin,
            cwd: &system.cwd,
            temp: &system.temp,
            downloads: system.downloads,
        };
        (command.run)(&mut ctx)
    };
    client.close();
    let outcome = outcome?;
    show(&outcome, parsed.flag("json"), io)?;
    Ok(0)
}

fn print(io: &mut Io<'_>, text: &str) -> std::result::Result<u8, Failure> {
    writeln!(io.stdout, "{text}")?;
    Ok(0)
}

fn help(target: &[String], io: &mut Io<'_>) -> std::result::Result<u8, Failure> {
    if target.is_empty() {
        return print(io, &main_help());
    }
    if let Some((command, _)) = commands::find(target) {
        return print(io, &command_help(command));
    }
    if let Some(group) = commands::find_group(target) {
        return print(io, &group_help(&group));
    }
    Err(Error::usage(format!("unknown command \"{}\"", target.join(" "))).into())
}

fn self_update(system: &System<'_>, io: &mut Io<'_>) -> std::result::Result<u8, Failure> {
    match (system.update)() {
        Ok(update::Outcome::Updated { from, to }) => print(io, &format!("updated {from} → {to}")),
        Ok(update::Outcome::UpToDate { latest }) => print(
            io,
            &format!("{VERSION} is up to date (latest release: {latest})"),
        ),
        Ok(update::Outcome::Fresh) => print(io, &format!("{VERSION} is up to date")),
        Err(err) => Err(Error::usage(format!("cannot update: {err}")).into()),
    }
}

/// Print an outcome: `--json` prints its data, else the raw result, else its
/// text as JSON; otherwise the text, when there is any. A note goes to stderr.
fn show(outcome: &Outcome, json: bool, io: &mut Io<'_>) -> std::result::Result<(), Failure> {
    if json {
        let value = outcome
            .data
            .clone()
            .or_else(|| outcome.result.clone())
            .unwrap_or_else(|| serde_json::json!({ "text": outcome.text }));
        writeln!(
            io.stdout,
            "{}",
            serde_json::to_string_pretty(&value).unwrap_or_default()
        )?;
        return Ok(());
    }
    if !outcome.text.is_empty() {
        writeln!(io.stdout, "{}", outcome.text)?;
    }
    if let Some(note) = &outcome.note {
        let _ = writeln!(io.stderr, "{note}");
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::commands::testing::FakeDownloads;
    use crate::mcp::fake::FakeServer;
    use serde_json::json;

    struct Run {
        code: u8,
        stdout: String,
        stderr: String,
    }

    fn run_in(
        dir: &std::path::Path,
        server: &FakeServer,
        vars: &[(&str, &str)],
        stdin: &str,
        argv: &[&str],
    ) -> Run {
        let vars: Vec<(String, String)> = vars
            .iter()
            .map(|(k, v)| ((*k).to_owned(), (*v).to_owned()))
            .collect();
        let var = move |name: &str| vars.iter().find(|(k, _)| k == name).map(|(_, v)| v.clone());
        let downloads = FakeDownloads::default();
        let update = || {
            Ok(update::Outcome::UpToDate {
                latest: "9.9.9".into(),
            })
        };
        let system = System {
            cwd: dir.to_path_buf(),
            temp: dir.to_path_buf(),
            var: &var,
            server,
            downloads: &downloads,
            sleep: &drop,
            update: &update,
        };
        let (mut stdout, mut stderr) = (Vec::new(), Vec::new());
        let mut input = stdin.as_bytes();
        let mut io = Io {
            stdin: &mut input,
            stdout: &mut stdout,
            stderr: &mut stderr,
        };
        let argv: Vec<String> = argv.iter().map(|s| (*s).to_owned()).collect();
        let code = run(&argv, &system, &mut io);
        Run {
            code,
            stdout: String::from_utf8(stdout).unwrap(),
            stderr: String::from_utf8(stderr).unwrap(),
        }
    }

    fn run_url(server: &FakeServer, argv: &[&str]) -> Run {
        run_in(
            std::path::Path::new("/"),
            server,
            &[("AGENTRQ_WS_URL", "https://ws.test/mcp")],
            "",
            argv,
        )
    }

    #[test]
    fn prints_help_and_the_version_without_a_server() {
        let server = FakeServer::default();
        for argv in [&[][..], &["help"], &["--help"], &["-h"]] {
            let out = run_url(&server, argv);
            assert_eq!(
                (out.code, out.stdout.as_str()),
                (0, format!("{}\n", main_help()).as_str())
            );
        }
        assert_eq!(
            run_url(&server, &["--help", "memory load"])
                .stdout
                .lines()
                .next(),
            Some("Read a workspace memory (defaults to the index); its version goes to stderr")
        );
        assert!(
            run_url(&server, &["help", "memory"])
                .stdout
                .starts_with("Usage: agentrq-workspace memory <command>")
        );
        let unknown = run_url(&server, &["help", "nope"]);
        assert_eq!(
            (unknown.code, unknown.stderr.as_str()),
            (1, "agentrq-workspace: unknown command \"nope\"\n")
        );
        for argv in [
            &["--version"][..],
            &["-V"],
            &["version"],
            &["task", "get", "-V"],
        ] {
            assert_eq!(run_url(&server, argv).stdout, format!("{VERSION}\n"));
        }
        assert!(
            run_url(&server, &["task", "get", "--help"])
                .stdout
                .starts_with("Fetch a task by id")
        );
        assert!(server.seen.borrow().is_empty());
    }

    #[test]
    fn a_family_lists_its_commands_and_fails_unless_help_was_asked() {
        let server = FakeServer::default();
        let out = run_url(&server, &["task"]);
        assert_eq!(out.code, 1);
        assert!(
            out.stdout
                .starts_with("Usage: agentrq-workspace task <command>")
        );
        assert_eq!(run_url(&server, &["task", "--help"]).code, 0);
        let unknown = run_url(&server, &["frobnicate"]);
        assert_eq!(unknown.code, 1);
        assert!(unknown.stderr.starts_with(
            "agentrq-workspace: unknown command \"frobnicate\".\nTry one of: workspace, task get,"
        ));
        assert!(
            unknown
                .stderr
                .ends_with("Run `agentrq-workspace help` for the full list.\n")
        );
    }

    #[test]
    fn runs_a_command_and_prints_text_json_and_notes() {
        let server = FakeServer::with_action_tools(&["workspace", "memory"]);
        let out = run_url(&server, &["workspace"]);
        assert_eq!(
            (out.code, out.stdout.as_str(), out.stderr.as_str()),
            (0, "ok\n", "")
        );
        let json_out = run_url(&server, &["workspace", "--json"]);
        assert_eq!(
            json_out.stdout,
            "{\n  \"content\": [\n    {\n      \"type\": \"text\",\n      \"text\": \"ok\"\n    }\n  ]\n}\n"
        );
        server.reply_json(200, &json!({"jsonrpc": "2.0", "id": 9, "result": {"content": [{"type": "text", "text": "# M"}, {"type": "text", "text": "Version 2"}]}}));
        let note = run_url(&server, &["memory", "load"]);
        assert_eq!(
            (note.stdout.as_str(), note.stderr.as_str()),
            ("# M\n", "Version 2\n")
        );
        // Every command closes its session.
        assert_eq!(
            server.methods().iter().filter(|m| *m == "DELETE").count(),
            3
        );
    }

    #[test]
    fn json_falls_back_to_the_text_and_empty_text_prints_nothing() {
        let server = FakeServer::with_action_tools(&["workspace"]);
        server.reply_json(200, &json!({"jsonrpc": "2.0", "id": 9, "result": null}));
        assert_eq!(
            run_url(&server, &["workspace", "--json"]).stdout,
            "{\n  \"text\": \"\"\n}\n"
        );
        server.reply_json(
            200,
            &json!({"jsonrpc": "2.0", "id": 9, "result": {"content": []}}),
        );
        let out = run_url(&server, &["workspace"]);
        assert_eq!((out.code, out.stdout.as_str()), (0, ""));
    }

    #[test]
    fn errors_print_one_line_and_exit_1() {
        let server = FakeServer::with_action_tools(&["task"]);
        let usage = run_url(&server, &["task", "get", "--bogus"]);
        assert_eq!(usage.code, 1);
        assert!(
            usage
                .stderr
                .starts_with("agentrq-workspace: Unknown option '--bogus'.")
        );
        assert!(usage.stderr.ends_with("\n\nUsage: agentrq-workspace task get <taskId> [--conversation] [--cursor N] [--limit N]\n"));
        server.reply_json(200, &json!({"jsonrpc": "2.0", "id": 9, "result": {"isError": true, "content": [{"type": "text", "text": "no such task"}]}}));
        let refused = run_url(&server, &["task", "get", "t1"]);
        assert_eq!(
            (refused.code, refused.stderr.as_str()),
            (1, "agentrq-workspace: no such task\n")
        );
        let dir = tempfile::tempdir().unwrap();
        let missing = run_in(dir.path(), &server, &[], "", &["workspace"]);
        assert_eq!(missing.code, 1);
        assert!(
            missing
                .stderr
                .starts_with("agentrq-workspace: no .mcp.json found in ")
        );
    }

    #[test]
    fn reads_the_server_from_mcp_json_and_its_flags() {
        let dir = tempfile::tempdir().unwrap();
        let config = json!({"mcpServers": {
            "agentrq-workspace": {"type": "http", "url": "https://a.test/mcp", "headers": {"x-key": "1"}},
            "agentrq": {"type": "http", "url": "https://b.test/mcp"}
        }});
        std::fs::write(dir.path().join(".mcp.json"), config.to_string()).unwrap();
        let server = FakeServer::with_action_tools(&["workspace"]);
        assert_eq!(run_in(dir.path(), &server, &[], "", &["workspace"]).code, 0);
        assert_eq!(server.seen.borrow()[0].header("x-key"), Some("1"));
        let other = FakeServer::with_action_tools(&["workspace"]);
        assert_eq!(
            run_in(
                dir.path(),
                &other,
                &[],
                "",
                &["workspace", "--server", "agentrq"]
            )
            .code,
            0
        );
        assert_eq!(other.seen.borrow()[0].header("x-key"), None);
        let path = dir.path().join(".mcp.json").display().to_string();
        assert_eq!(
            run_in(
                std::path::Path::new("/"),
                &other,
                &[],
                "",
                &["workspace", "--config", &path]
            )
            .code,
            0
        );
    }

    #[test]
    fn update_reports_what_it_did() {
        let dir = tempfile::tempdir().unwrap();
        let server = FakeServer::default();
        let out = run_in(dir.path(), &server, &[], "", &["update"]);
        assert_eq!(
            out.stdout,
            format!("{VERSION} is up to date (latest release: 9.9.9)\n")
        );
        let say = |outcome: std::result::Result<update::Outcome, String>| {
            let update = move || outcome.clone();
            let var = |_: &str| None;
            let downloads = FakeDownloads::default();
            let system = System {
                cwd: dir.path().to_path_buf(),
                temp: dir.path().to_path_buf(),
                var: &var,
                server: &server,
                downloads: &downloads,
                sleep: &drop,
                update: &update,
            };
            let (mut stdout, mut stderr) = (Vec::new(), Vec::new());
            let mut io = Io {
                stdin: &mut io::empty(),
                stdout: &mut stdout,
                stderr: &mut stderr,
            };
            let code = run(&["update".to_owned()], &system, &mut io);
            (
                code,
                String::from_utf8(stdout).unwrap() + &String::from_utf8(stderr).unwrap(),
            )
        };
        assert_eq!(
            say(Ok(update::Outcome::Updated {
                from: "1".into(),
                to: "2".into()
            })),
            (0, "updated 1 → 2\n".into())
        );
        assert_eq!(
            say(Ok(update::Outcome::Fresh)),
            (0, format!("{VERSION} is up to date\n"))
        );
        assert_eq!(
            say(Err("offline".into())),
            (1, "agentrq-workspace: cannot update: offline\n".into())
        );
    }

    /// A stdout whose writes, or only its flush, fail with `kind`.
    struct Failing {
        writes: bool,
        kind: io::ErrorKind,
    }

    impl Write for Failing {
        fn write(&mut self, buf: &[u8]) -> io::Result<usize> {
            if self.writes {
                Err(self.kind.into())
            } else {
                Ok(buf.len())
            }
        }
        fn flush(&mut self) -> io::Result<()> {
            Err(self.kind.into())
        }
    }

    #[test]
    fn a_closed_pipe_is_not_an_error_but_a_full_disk_is() {
        let server = FakeServer::with_action_tools(&["workspace"]);
        let var = |name: &str| (name == "AGENTRQ_WS_URL").then(|| "https://ws.test/mcp".to_owned());
        let downloads = FakeDownloads::default();
        let update = || Ok(update::Outcome::Fresh);
        let system = System {
            cwd: PathBuf::from("/"),
            temp: PathBuf::from("/"),
            var: &var,
            server: &server,
            downloads: &downloads,
            sleep: &drop,
            update: &update,
        };
        let mut stderr = Vec::new();
        let mut run_into = |argv: &[&str], writes: bool, kind: io::ErrorKind| {
            let argv: Vec<String> = argv.iter().map(|s| (*s).to_owned()).collect();
            let mut stdout = Failing { writes, kind };
            let mut io = Io {
                stdin: &mut io::empty(),
                stdout: &mut stdout,
                stderr: &mut stderr,
            };
            run(&argv, &system, &mut io)
        };
        assert_eq!(run_into(&["workspace"], true, io::ErrorKind::BrokenPipe), 0);
        assert_eq!(run_into(&["update"], true, io::ErrorKind::BrokenPipe), 0);
        assert_eq!(
            run_into(&["workspace"], false, io::ErrorKind::BrokenPipe),
            0
        );
        assert_eq!(
            run_into(&["workspace", "--json"], true, io::ErrorKind::StorageFull),
            1
        );
        assert_eq!(
            run_into(&["workspace"], false, io::ErrorKind::StorageFull),
            1
        );
        assert_eq!(
            String::from_utf8_lossy(&stderr),
            "agentrq-workspace: cannot write the output: no storage space\n".repeat(2)
        );
    }
}
