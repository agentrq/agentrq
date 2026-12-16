# A2UI cards

`task.reply`'s `ui`: a card, A2UI v1.0 messages for one surface.

- **`text` is required**, saying all the card does: push, email, agents see only it.
- Messages: `createSurface` (`surfaceId` `[A-Za-z0-9_-]{1,64}`; `catalogId` as below); `updateComponents`, a flat list, root's `id` `root`; optional `updateDataModel` (`path`, `value`), read as `{"@path": "/x"}`.
- **One card per task**: `createSurface` once, then `updateComponents`/`updateDataModel` with its `surfaceId` update card and `text` in place, until answered. `createSurface` posts a new one.
- A refused `ui` posts nothing.

Components: `Text` (`text`, markdown; `variant` caption), `Image`, `Video`, `AudioPlayer` (`url`: **only `attachment:<filename>`** of a file in the same reply), `Icon` (`name`), `Row`, `Column`, `List` (`children`: ids, or `{"path": "/rows", "componentId": "row"}`, items bind `{"@path": "name"}`), `Card` (`child`), `Tabs` (`tabs`: `{title, child}`), `Divider`, `Button`, `ChoicePicker`: [a2ui-buttons.md](a2ui-buttons.md), `Chart`, `Progress`: [a2ui-charts.md](a2ui-charts.md).

Patterns:
- Result: Card → Column → Text `## Title`, Text, `Chart`; table: List over `/rows` → Row → Text name, value.
- Status: Card → Column → `Progress`, Rows of Icon (`check`, `refresh`, `moreHoriz`, `error`) + Text.

```json
{"action":"reply","payload":{"taskId":"0kGogHmaqvZ","text":"Build passed.","ui":[{"version":"1.0","createSurface":{"surfaceId":"build","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json"}},{"version":"1.0","updateComponents":{"surfaceId":"build","components":[{"id":"root","component":"Card","child":"title"},{"id":"title","component":"Text","text":"## Passed"}]}}]}}
```
Update: `"ui":[{"version":"1.0","updateComponents":{"surfaceId":"build","components":[{"id":"title","component":"Text","text":"## Done"}]}}]`
Files or a >1 KB card (may fail inline):
```sh
npx -y @agentrq/agentrq-ws@latest reply 0kGogHmaqvZ "Done." --attach chart.png --ui @card.json
```
