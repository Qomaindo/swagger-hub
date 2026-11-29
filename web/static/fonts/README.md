# Fonts

Served from `/static/fonts` so pages need no third-party requests (and work without internet).
Declared with `@font-face` in `web/tailwind/input.css`. Downloaded from Google Fonts
(fonts.gstatic.com) on 29 November 2026.

| File | Font | Subset | License |
|---|---|---|---|
| `inter-latin.woff2`, `inter-latin-ext.woff2` | Inter v20, variable weight | latin, latin-ext | SIL Open Font License 1.1 |
| `jetbrains-mono-latin.woff2`, `jetbrains-mono-latin-ext.woff2` | JetBrains Mono v24, variable weight | latin, latin-ext | SIL Open Font License 1.1 |
| `material-symbols-outlined.woff2` | Material Symbols Outlined v387 (opsz 20–24, wght 400, FILL 0–1, GRAD 0) | all icons | Apache License 2.0 |

To update one, request the matching Google Fonts CSS (for example
`https://fonts.googleapis.com/css2?family=Inter:wght@400;500;600;700`) with a modern browser's
User-Agent, download the `woff2` URLs it lists, and keep the `unicode-range` values in `input.css`
in step with that CSS.
