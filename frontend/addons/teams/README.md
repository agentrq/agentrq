# Teams

Teams' web app code: the add-on `teams` (`index.js`), listed in
`../index.js`. The app shows it only while the server has it on, in the
signed-in user's `addons`; while it is off, its pages and the pages under a
team (`/teams/<id>/…`) show what an unknown path does, and none of its parts
are drawn. Core reads it through the slots in `src/addons.js`, as any
add-on's; its tests are in `test/`.

| File | What it is |
| --- | --- |
| `index.js` | The add-on: its slots |
| `api.js` | Its REST calls, through core's `apiCall` |
| `shell.js` | Its pages and its part of the app's shell (the Me \| Team switch, the invitation link's sign-in) |
| `pageMode.js` | Team mode: core's task pages under `/teams/<id>`, read-only |
| `webmcp.js` | Its WebMCP tools and its actions on core's Git Sync tools |
| `skillGroup.js` | The team skills a workspace reaches, in its Skills tab and the slash menu |
| `registry.js` | Its registry, below |
| `teamStore.js`, `useTeamMode.js`, `useTeamTexts.js` | The teams you are in, and team mode's helpers |

## Its registry

Another add-on adds its part of a team under the `teams` key of its own
object. Teams reads it from every add-on that is on (from every bundled one
for its routes and the section a page is in, as such a page of one that is
off draws nothing), merged in the order the add-ons are listed, so an add-on
gives only the keys it needs:

```js
export default {
  name: 'boards',
  teams: {
    pages: [{ path: '/boards', component: () => import('./BoardsPage.vue') }],
    sections: [{ pattern: /^\/boards(\/|$)/, landing: '/boards', editable: true, nav: { label: 'Boards', to: '/boards', icon: 'M2 2h12v12H2z', grid: 16 } }],
    settingsParts: [BoardsSettingsPart],
    webmcp: (kit) => ({ pages: ['boards'], reads: (api) => ({ boards: ({ teamId }) => api.listBoards(teamId) }) }),
  },
}
```

- `pages`: route records under `/teams/:teamId`, without it. Registered for
  every bundled add-on; while the add-on is off, a page of it shows what an
  unknown path does. Each is named the add-on's in `meta.addOn`.
- `sections`: `[{ pattern, landing, editable, nav? }]`, a team's section of
  those pages: `pattern` matches a page's path without the team, `landing`
  is where the Me | Team switch opens another team's section, `editable`
  drops the team bar's "read-only", and `nav: { label, to, icon, grid? }` is
  its row in the team sidebar (`grid`: the icon's viewBox side, 24 if unset).
- `settingsParts`: components drawn under a team's name on its settings
  page, given `team`.
- `webmcp(kit)`: what it adds to Teams' WebMCP tools. `kit` is the one core
  gives every add-on's `webmcp` (`str`, `int`, `bool`, `tool`, `seg`, …),
  with `TEAM_ID`, the team ID field, besides. It answers any of:
  - `pages`: its team pages' names, which `navigate` lists beside `pano`
    under `/teams/<id>/`;
  - `reads(api)`, `readsText`, `readFields`: its actions on `readTeams`, the
    words that name them in its description, and their fields;
  - `writes(api)`, `writesText`, `writeFields`: the same on `manageTeam`;
  - `tools(api)`: tools of its own, after Teams' own.

  `api` is core's and every add-on's REST calls, as WebMCP gets them.

Its other parts, such as a trigger's target or a settings tab, are its own
slots in `src/addons.js`, read whether or not Teams is on.
