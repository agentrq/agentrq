# Reading links from a message

`backend/internal/service/msglinks` reads a message's links on the server, and
the Links panel reads them in the browser with marked. They must give the same
answer.

- **The fixture is the contract.** `testdata/messages.json` (whole messages)
  and `testdata/markdown.json` (marked's hrefs on harder cases) are read by both
  the Go tests and `frontend/test/msgLinksFixture.test.js`. If a marked upgrade
  changes them, regenerate them with marked and fix the Go reader to match.
  Never edit them to fit the Go reader.
- **The reader is a port of marked's lexer, not a CommonMark library.** Goldmark
  disagreed with marked on 7 of the 27 fixture messages: trailing punctuation,
  `<a>` tags and backticks.
- **Emphasis has a work budget.** marked itself is quadratic on unclosed `*`,
  `_` and `~`. Do not remove the budget or the linear-time test.
