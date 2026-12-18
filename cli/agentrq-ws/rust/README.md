# agentrq-ws, the Rust crate

The source of `agentrq-ws`, the AgentRQ workspace client. What it does, and
how to install it, is in [the package README](../README.md): the npm package
`@agentrq/agentrq-ws` installs and runs this crate's release build.

## Building

```bash
cargo build --release              # target/release/agentrq-ws
cargo install --path .             # onto your PATH
```

A build from source has no release key, so it never updates itself. A
release build is stamped with `AGENTRQ_WS_VERSION` (else it reports 0.0.0) and
`AGENTRQ_WS_RELEASE_KEY`, agentrqd's public release key, by
`.github/workflows/cli-agentrq-ws-release.yml`.

## Testing

```bash
cargo test                         # unit tests, then the binary end to end
cargo clippy --all-targets         # pedantic, and warnings fail CI
cargo llvm-cov --summary-only      # CI requires every line and function covered
cargo +1.88 check --locked --all-targets   # the declared minimum Rust
```

The unit tests drive every command against an MCP server in memory, and
`tests/binary.rs` runs the built binary against one on localhost. The update
tests sign manifests with a key of their own.

## License

Apache-2.0, as [the client](../LICENSE).
