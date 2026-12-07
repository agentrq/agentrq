# Reading links from a message

`backend/internal/service/msglinks` reads a message's links on the server, and
the Links panel reads them in the browser with marked. They must give the same
answer.

- **The fixture is the contract.** `testdata/messages.json` (whole messages)
  and `testdata/markdown.json` (marked's hrefs on harder cases) are read by both
  the Go tests and `frontend/test/msgLinksFixture.test.js`. If a marked upgrade
  changes them, regenerate them with marked and fix the Go reader to match.
  Never edit them to fit the Go reader.
- **The reader is a port of marked's lexer, not a CommonMark library**, which
  disagrees with marked on punctuation, `<a>` tags and backticks.
- **Every search marked repeats is charged to a budget.** marked is quadratic
  on many inputs (unclosed emphasis, `[a](`, URLs cut at a backtick, deep
  quotes), and the server reads every message: a new scan that can be retried
  from the next character charges what it reads, or a 64 KB message takes
  seconds. Never remove a budget or a shape from the linear-time test.
