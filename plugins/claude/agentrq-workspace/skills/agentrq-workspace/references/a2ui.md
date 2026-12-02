# A2UI cards

`task.reply`'s `ui` is a card shown with `text`: A2UI v1.0 messages for one surface. Draw one when layout beats prose.

- **`text` stays required** and says all the card says: push, email, agents see only it.
- **Media only as `attachment:<filename>`** of a file sent with the same reply, never a URL.
- Messages: `createSurface` (`surfaceId`, `catalogId` `https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json`); `updateComponents`, a flat list, root's `id` `root`; optional `updateDataModel` (`path`, `value`), read with `{"@path": "/x"}`.
- A refused `ui` posts nothing, saying why.

Components: `Text` (`text`, markdown with links; `variant` caption), `Image` (`url`), `Icon` (`name`: check, error…), `Video`, `AudioPlayer`, `Row`, `Column`, `List` (`children`: ids, or `{"path": "/rows", "componentId": "row"}` per item, bound relative: `{"@path": "name"}`), `Card` (`child`), `Tabs` (`tabs`: `{title, child}`), `Divider`, `Button`, `ChoicePicker`: [a2ui-buttons.md](a2ui-buttons.md), `Chart`, `Progress`: [a2ui-charts.md](a2ui-charts.md).

Patterns:
- Result: Card → Column → Text `## Title`, Text, `Chart`.
- Comparison: Card → List over `/rows` → Row → Text name, value.
- Status: Card → Column → `Progress`, Rows of Icon (`check` done, `refresh` running, `moreHoriz` queued, `error`) + Text.

```json
{"action":"reply","payload":{"taskId":"0kGogHmaqvZ","text":"Build passed: 412 tests.","ui":[{"version":"1.0","createSurface":{"surfaceId":"build","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json"}},{"version":"1.0","updateComponents":{"surfaceId":"build","components":[{"id":"root","component":"Card","child":"title"},{"id":"title","component":"Text","text":"## Build passed"}]}}]}}
```
```sh
npx -y @agentrq/agentrq-ws@latest reply 0kGogHmaqvZ "Build passed: 412 tests." --attach chart.png --ui @card.json
```

**Send files with the `npx` line** (`card.json` shows `attachment:chart.png`), not base64 `data`: your context stays small.
