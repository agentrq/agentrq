# Team Projects: icon candidates

These are design sources only, and the app does not read them. They replace the icons Team Projects took from a prototype, which looked too much like Linear's. The rationale for each glyph, the screenshots and the colour-vision checks are in the Pano doc "Team Projects: original icon set".

`node generate.mjs` rewrites every SVG and `manifest.json` from the geometry in that script. Edit the script, not the SVGs.

```
a-hex/    Direction A (recommended): statuses on the hexagon of the AgentRQ mark, priority as a pile
b-tile/   Direction B: statuses on a rounded tile, priority as climbing pips
shared/   both directions: project/ icons, marks/ in rows, nav/ Projects entry, empty/ states
```

## Grid

- **Each glyph is drawn on the pixel grid of the size it renders at**, which is 12, 14 or 16. Statuses and priorities have a separate master for each size, and no file is a scaled copy of another, because scaling moves strokes off the pixel grid.
- Project icons are drawn on the 14 grid. The 16px file is the same drawing with 1px of padding, and the 24px icon beside a page title is the 16px file scaled up, which is large enough that this does no harm.
- Frames fill the box. The hexagon's vertical sides sit 1.5px in and its points 1px in. The tile is inset 1.5px.
- Empty states are drawn on a 48 grid with a 1.5px line.

## Stroke

- **Lines are 1px wide, centred on half pixels**, so they stay crisp at 1x and 2x. This matches the sidebar icons (1.5 on a 24 grid drawn at 16px).
- Horizontal and vertical marks are 2px wide, centred on whole pixels. These are the blocked bar, the priority plates and the "!" stem.
- Diagonal marks (the check and the ×) are 1.5px: they antialias at any width, and below 1.5px a mark cut out of a solid shape disappears. At 12px the × is 1px.
- Caps and joins are round everywhere. The hexagon has no other corner radius. The tile's radius is 2.5, 3 and 3.5 at 12, 14 and 16.
- **A mark inside a solid shape is cut out with a mask, never painted white**, so the surface behind shows through it: a row, a hovered row, a card, light or dark.

## Colour

Every glyph is drawn in `currentColor`. The component picks the colour by name:

| | light | dark |
|---|---|---|
| backlog, not started, archived | `gray-400` | `zinc-500` |
| ongoing, completed | `green-500` | `green-500` |
| blocked | `red-500` | `red-500` |
| rejected | `red-400` | `red-500/80` |
| priority low to high | `gray-600` | `zinc-300` |
| no priority | `gray-400` | `zinc-500` |
| urgent | `red-500` | `red-500` |

- Status colours are a task's colours, as on a task's dot. **Nothing is a meter**: no glyph fills up to show progress, so the progress meter keeps its own rule (grey, `#aec477` in dark, never green, amber, orange, yellow or indigo).
- **Shape alone tells every status and every priority apart.** Colour only adds to it. This was checked in greyscale and under deuteranopia and protanopia.
- Project icons take the project's colour: blue, purple, pink, red, sky or gray.

## Motion

Ongoing's ▶ fades to 45% opacity and back over 2.4s, a quieter form of the pulse on a task's ongoing dot. It does not move under `prefers-reduced-motion: reduce`.
