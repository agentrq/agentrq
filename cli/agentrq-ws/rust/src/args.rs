// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! Command-line options, parsed the way agentrq-ws's `node:util` `parseArgs`
//! parsed them, so every command line that worked there works here.
//!
//! Strict: an unknown option is an error, as is a value given to a flag or a
//! value that looks like an option (`--body --x`, `--body -5`). A lone `-` is a
//! value, since it means stdin. `--` ends the options.

use std::collections::HashMap;

/// Whether an option takes a value.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Kind {
    /// Present or absent: `--json`.
    Flag,
    /// Takes a value: `--body TEXT`, `--body=TEXT`, `-b TEXT`, `-bTEXT`.
    Value,
}

/// One option a command accepts.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Opt {
    /// The long name, without `--`.
    pub name: &'static str,
    /// The one-letter alias, without `-`.
    pub short: Option<char>,
    /// Whether it takes a value.
    pub kind: Kind,
    /// Whether it may be repeated, collecting every value.
    pub multiple: bool,
    /// One line for the help.
    pub description: &'static str,
}

impl Opt {
    /// A flag.
    pub const fn flag(name: &'static str, description: &'static str) -> Self {
        Self {
            name,
            short: None,
            kind: Kind::Flag,
            multiple: false,
            description,
        }
    }

    /// An option that takes a value.
    pub const fn value(name: &'static str, description: &'static str) -> Self {
        Self {
            name,
            short: None,
            kind: Kind::Value,
            multiple: false,
            description,
        }
    }

    /// The same option with a one-letter alias.
    #[must_use]
    pub const fn short(mut self, short: char) -> Self {
        self.short = Some(short);
        self
    }

    /// The same option, repeatable.
    #[must_use]
    pub const fn many(mut self) -> Self {
        self.multiple = true;
        self
    }

    /// How the option is named in a message: `-b, --body` or `--body`.
    fn label(&self) -> String {
        match self.short {
            Some(short) => format!("-{short}, --{}", self.name),
            None => format!("--{}", self.name),
        }
    }
}

/// What a command line held.
#[derive(Debug, Default, Clone, PartialEq, Eq)]
pub struct Parsed {
    flags: HashMap<&'static str, bool>,
    values: HashMap<&'static str, Vec<String>>,
    /// The arguments that are not options, in order.
    pub positionals: Vec<String>,
}

impl Parsed {
    /// Whether a flag was given.
    pub fn flag(&self, name: &str) -> bool {
        self.flags.get(name).copied().unwrap_or(false)
    }

    /// An option's value: the last one given.
    pub fn value(&self, name: &str) -> Option<&str> {
        self.values
            .get(name)
            .and_then(|all| all.last())
            .map(String::as_str)
    }

    /// Every value of a repeatable option, in order.
    pub fn values(&self, name: &str) -> &[String] {
        self.values.get(name).map_or(&[], Vec::as_slice)
    }

    /// Whether an option that takes a value was given at all.
    pub fn has(&self, name: &str) -> bool {
        self.values.contains_key(name)
    }
}

/// Parse `args` against `options`.
pub fn parse(args: &[String], options: &[Opt]) -> Result<Parsed, String> {
    let mut parsed = Parsed::default();
    let mut rest = args.iter();
    while let Some(arg) = rest.next() {
        if arg == "--" {
            parsed.positionals.extend(rest.by_ref().cloned());
            break;
        }
        if let Some(long) = arg.strip_prefix("--") {
            let (name, inline) = match long.split_once('=') {
                Some((name, value)) => (name, Some(value)),
                None => (long, None),
            };
            let opt = find(options, |o| o.name == name).ok_or_else(|| unknown(arg_name(arg)))?;
            match (opt.kind, inline) {
                (Kind::Flag, Some(_)) => {
                    return Err(format!(
                        "Option '{}' does not take an argument",
                        opt.label()
                    ));
                }
                (Kind::Flag, None) => set_flag(&mut parsed, opt),
                (Kind::Value, Some(value)) => push(&mut parsed, opt, value.to_owned()),
                (Kind::Value, None) => {
                    let value = next_value(&mut rest, opt, arg)?;
                    push(&mut parsed, opt, value);
                }
            }
        } else if arg.len() > 1 && arg.starts_with('-') {
            parse_shorts(arg, &mut rest, options, &mut parsed)?;
        } else {
            parsed.positionals.push(arg.clone());
        }
    }
    Ok(parsed)
}

/// `-c`, `-bVALUE`, `-cb VALUE`: a group of one-letter options, where the
/// first that takes a value takes the rest of the group, or the next argument.
fn parse_shorts<'a>(
    arg: &str,
    rest: &mut impl Iterator<Item = &'a String>,
    options: &[Opt],
    parsed: &mut Parsed,
) -> Result<(), String> {
    let letters = &arg[1..];
    for (at, letter) in letters.char_indices() {
        let opt = find(options, |o| o.short == Some(letter))
            .ok_or_else(|| unknown(&format!("-{letter}")))?;
        if opt.kind == Kind::Flag {
            set_flag(parsed, opt);
            continue;
        }
        let inline = &letters[at + letter.len_utf8()..];
        let value = if inline.is_empty() {
            next_value(rest, opt, &format!("-{letter}"))?
        } else {
            inline.to_owned()
        };
        push(parsed, opt, value);
        break;
    }
    Ok(())
}

fn find(options: &[Opt], test: impl Fn(&Opt) -> bool) -> Option<&Opt> {
    // The last match wins, so a command's own option replaces a global one of
    // the same name (memory save's --version).
    options.iter().rev().find(|o| test(o))
}

fn arg_name(arg: &str) -> &str {
    arg.split_once('=').map_or(arg, |(name, _)| name)
}

fn unknown(name: &str) -> String {
    format!(
        "Unknown option '{name}'. To specify a positional argument starting with a '-', \
         place it at the end of the command after '--', as in '-- \"{name}\""
    )
}

fn next_value<'a>(
    rest: &mut impl Iterator<Item = &'a String>,
    opt: &Opt,
    written: &str,
) -> Result<String, String> {
    let Some(value) = rest.next() else {
        return Err(format!("Option '{} <value>' argument missing", opt.label()));
    };
    // A lone "-" is stdin; anything else starting with a dash is probably the
    // next option, and taking it as this one's value would hide the mistake.
    if value.len() > 1 && value.starts_with('-') {
        return Err(format!(
            "Option '{written}' argument is ambiguous.\n\
             Did you forget to specify the option argument for '{written}'?\n\
             To specify an option argument starting with a dash use '{written}=-XYZ'."
        ));
    }
    Ok(value.clone())
}

fn set_flag(parsed: &mut Parsed, opt: &Opt) {
    parsed.flags.insert(opt.name, true);
}

fn push(parsed: &mut Parsed, opt: &Opt, value: String) {
    let all = parsed.values.entry(opt.name).or_default();
    if !opt.multiple {
        all.clear();
    }
    all.push(value);
}

#[cfg(test)]
mod tests {
    use super::*;

    const OPTIONS: &[Opt] = &[
        Opt::value("body", "").short('b'),
        Opt::flag("conversation", "").short('c'),
        Opt::value("attach", "").many(),
        Opt::flag("json", ""),
        Opt::flag("version", "").short('V'),
        Opt::value("version", ""),
    ];

    #[test]
    fn options_are_built_the_same_at_run_time() {
        // The table above is built while compiling; this runs the builders.
        let built = [
            Opt::value("body", "").short('b'),
            Opt::flag("conversation", "").short('c'),
            Opt::value("attach", "").many(),
        ];
        assert_eq!(built, OPTIONS[..3]);
    }

    fn run(args: &[&str]) -> Result<Parsed, String> {
        let args: Vec<String> = args.iter().map(|s| (*s).to_owned()).collect();
        parse(&args, OPTIONS)
    }

    #[test]
    fn takes_values_in_every_spelling() {
        assert_eq!(run(&["--body", "-"]).unwrap().value("body"), Some("-"));
        assert_eq!(run(&["--body=a=b"]).unwrap().value("body"), Some("a=b"));
        assert_eq!(run(&["--body="]).unwrap().value("body"), Some(""));
        assert_eq!(run(&["-b", "v"]).unwrap().value("body"), Some("v"));
        assert_eq!(run(&["-bv"]).unwrap().value("body"), Some("v"));
        let grouped = run(&["-cb", "v"]).unwrap();
        assert!(grouped.flag("conversation"));
        assert_eq!(grouped.value("body"), Some("v"));
    }

    #[test]
    fn the_last_value_wins_unless_repeatable() {
        assert_eq!(
            run(&["--body", "x", "--body", "y"]).unwrap().value("body"),
            Some("y")
        );
        let many = run(&["--attach", "a", "--attach", "b"]).unwrap();
        assert_eq!(many.values("attach"), ["a", "b"]);
        assert!(many.has("attach"));
        assert!(!many.has("body"));
        assert_eq!(many.values("body"), [] as [String; 0]);
        assert_eq!(many.value("body"), None);
    }

    #[test]
    fn positionals_mix_with_options_and_follow_a_double_dash() {
        let parsed = run(&["a", "--json", "b", "-", "--", "--body"]).unwrap();
        assert!(parsed.flag("json"));
        assert!(!parsed.flag("conversation"));
        assert_eq!(parsed.positionals, ["a", "b", "-", "--body"]);
    }

    #[test]
    fn a_command_option_replaces_a_global_one_of_the_same_name() {
        let parsed = run(&["--version", "3"]).unwrap();
        assert_eq!(parsed.value("version"), Some("3"));
        assert!(!parsed.flag("version"));
        assert!(run(&["-V"]).unwrap().flag("version"));
    }

    #[test]
    fn refuses_what_parse_args_refused_with_its_words() {
        assert_eq!(
            run(&["--nope"]).unwrap_err(),
            "Unknown option '--nope'. To specify a positional argument starting with a '-', place it at the end of the command after '--', as in '-- \"--nope\""
        );
        assert!(
            run(&["--nope=1"])
                .unwrap_err()
                .starts_with("Unknown option '--nope'.")
        );
        assert!(
            run(&["-x"])
                .unwrap_err()
                .starts_with("Unknown option '-x'.")
        );
        assert_eq!(
            run(&["--conversation=true"]).unwrap_err(),
            "Option '-c, --conversation' does not take an argument"
        );
        assert_eq!(
            run(&["--body"]).unwrap_err(),
            "Option '-b, --body <value>' argument missing"
        );
        assert_eq!(
            run(&["--attach"]).unwrap_err(),
            "Option '--attach <value>' argument missing"
        );
        assert_eq!(
            run(&["--body", "--x"]).unwrap_err(),
            "Option '--body' argument is ambiguous.\nDid you forget to specify the option argument for '--body'?\nTo specify an option argument starting with a dash use '--body=-XYZ'."
        );
        assert!(
            run(&["-b", "-5"])
                .unwrap_err()
                .starts_with("Option '-b' argument is ambiguous.")
        );
    }
}
