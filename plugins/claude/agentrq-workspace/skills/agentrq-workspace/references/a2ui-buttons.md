# A2UI buttons

A card's `Button` (`child`: its label, `action`: `{"event": {"name", "context", "userMessage"}}`) is how the human answers it.

- **On a `reply` card**, a click posts the human's reply: the action's `event.userMessage`, else its label (a `Text` child), else the action's `name`. `userMessage` belongs in `action.event`: on the Button itself it is refused.
- **To ask and wait**, `task.elicit` with `mode` `a2ui` and the card as `ui`, `message` its text: a click answers `{"action": "accept", "content": {"name", "context", "dataModel"}}`, the action's name and context and the card's data model. `decline` and the timeout's `cancel` are as for a form.
- **Several questions, or several answers to one: never a Button per option**, whose first click answers the whole card. Draw a `ChoicePicker` per question (`label`; `options`: `[{"label", "value"}]`; `value`: `{"@path": "/d1"}`; `variant` `multipleSelection` for several answers) and one Button that sends them all: its reply lists each picker's picks.
- A question's card has no media: it carries no files. `requestedSchema` and `url` are refused beside it.

```json
{"action":"elicit","payload":{"taskId":"0kGogHmaqvZ","message":"Release v1.2 from main?","mode":"a2ui","ui":[{"version":"1.0","createSurface":{"surfaceId":"release","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json"}},{"version":"1.0","updateComponents":{"surfaceId":"release","components":[{"id":"root","component":"Card","child":"col"},{"id":"col","component":"Column","children":["q","go"]},{"id":"q","component":"Text","text":"Release **v1.2** from `main`?"},{"id":"go","component":"Button","child":"label","action":{"event":{"name":"release","context":{"branch":"main"}}}},{"id":"label","component":"Text","text":"Release"}]}}]}}
```
