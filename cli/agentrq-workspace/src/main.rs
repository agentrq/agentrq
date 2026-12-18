// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.

//! `agentrq-workspace`: the AgentRQ workspace client.
//!
//! Kept to the process boundary: everything it does is in the library, where
//! it runs against injected streams and a fake server in the tests.

use std::process::ExitCode;

fn main() -> ExitCode {
    // Lossy rather than `args()`, which panics on an argument that is not
    // UTF-8: a stack trace is never the answer to something a person typed.
    let args: Vec<String> = std::env::args_os()
        .skip(1)
        .map(|arg| arg.to_string_lossy().into_owned())
        .collect();
    ExitCode::from(agentrq_workspace::main_entry(&args))
}
