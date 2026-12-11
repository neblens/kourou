---
paths:
  - "docs/**"
---

# Docs site

- `docs/` is the public Astro Starlight site at `https://kourou.neblens.com`, written for users, operators and evaluators.
- Write in English, in sentence case, in a calm, precise, peer-to-peer tone.
- Prefer numbers to adjectives, and never use emoji or words like "revolutionary", "magic" or "AI-powered".
- Describe only what Kourou does today, and never copy or link to `contributing/`.
- Draw facts from `contributing/` and the code, never from memory.
- Take every colour, font, focus and code style from the `--kourou-*` tokens and Starlight variables in `docs/src/styles/theme.css`, never a raw hex in a page.
- The Mermaid `themeVariables` in `docs/astro.config.mjs` are the one place with literal colours, since Mermaid needs them, and each must equal its matching token.
- Every colour change covers both themes: the light `:root` block and the `:root[data-theme="dark"]` block in `theme.css`.
- The page is never pure white.
- Amber goes on one primary action per view only, with navy 950 text, never white.
- Never recolour, distort or add effects to the logo, and never shrink it below the height Starlight gives it.
- Copy brand values and assets into the repo as plain values, and never name or link the source they came from.
- Diagrams are mermaid fences, rendered in the browser by `astro-mermaid`.
