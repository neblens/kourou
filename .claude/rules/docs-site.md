---
paths:
  - "docs/**"
---

# Docs site

- `docs/` is the public Astro Starlight site at `https://kourou.neblens.com`.
- Write in English, in sentence case, in a calm, precise, peer-to-peer tone.
- Prefer numbers to adjectives, and never use emoji or words like "revolutionary", "magic" or "AI-powered".
- Describe only what Kourou does today, except the planned list of `operate/overview.md`, taken without dates from the roadmap of `contributing/product/overview.md`.
- Never copy or link to `contributing/`.
- Draw facts from `contributing/` and the code, never from memory.
- Take every colour, font, focus and code style from the `--kourou-*` tokens and Starlight variables in `docs/src/styles/theme.css`, never a raw hex in a page.
- The Mermaid `themeVariables` in `docs/astro.config.mjs` are the one place with literal colours, since Mermaid needs them, and each must equal its matching token.
- Every colour change covers both themes: the light `:root` block and the `:root[data-theme="dark"]` block in `theme.css`.
- The page is never pure white.
- Amber goes on one primary action per view only, with navy 950 text, never white.
- Never recolour, distort or add effects to the logo, and never shrink it below the height Starlight gives it.
- Copy brand values and assets into the repo as plain values, and never name or link the source they came from.
- Diagrams are mermaid fences, rendered in the browser by `astro-mermaid`.

## Audiences

- `use/` is for developers calling Kourou and `operate/` for the people running an install, each with its own overview, guides and reference.
- A page never links into the other tree, saying "your operator" or "the teams calling Kourou" instead.
- The header is the only switch between trees, and the landing page the only page they share.

## Page types

- Each page is exactly one type, never a mix: the tutorial `use/quickstart.mdx` walks one path end to end, a guide in a `guides/` folder gets one task done, a page at a tree's root explains why, and a page in a `reference/` folder states facts to look up.
- The landing page is for developers: it says what Kourou is in plain facts, shows a short code example, then what you get, where to go next and its status.
- The landing page never uses sales copy: no scenario headline, no pain-point story, no FAQ, no feature cards repeating the pages below.
- Title a guide with an imperative verb ("Upload a build"), a concept with a noun, and a reference page with the thing it describes.
- A new task a client or an operator can do gets its own guide, never a section in a reference page.
- A guide shows the tabs of a multi-step flow, and links to the action page for a single call.
- Reference pages own every number, limit and default, and the other pages link to them rather than repeat them.
- The API reference has one page per action, such as `use/reference/api/models/create-a-model.mdx`, grouped in a folder per resource, never several routes on one page.
- An action page gives its method and path, a table of request fields, an example, the response with a table of its fields, and the errors specific to it, linking to `use/reference/api-conventions.md` for the rest.
- The `kourou` CLI and the Go SDK get no reference page of their own: each action page shows their call, and `kourou help` and `go doc` list the rest.
- The `kouadm` CLI and configuration reference pages list the commands and environment variables, and point to `kouadm help` for every flag.

## Writing

- Open every page with one or two sentences on who it is for and what they will have done or learned.
- A tutorial or a guide then lists its prerequisites, and ends with `## Next steps`, two or three links.
- Write in the second person, present tense and active voice, and give steps as imperatives.
- Put the most important fact first, in a page, a section and a sentence.
- Put a procedure in Starlight's `<Steps>`, one action per step, followed by what the reader should see.
- Show every client call, in a tutorial, a guide or an action page, in `<Tabs syncKey="client">` with the items `CLI`, `Go` and `curl`, in that order, so the reader's choice follows them across pages.
- Operator steps show `kouadm` only, since the admin API needs a post-quantum client certificate that curl cannot present.
- Every example is copy-pasteable and was run against a real install, with output taken from that run.
- Write placeholders as `<model_id>` and explain each once, below the block that first uses it.
- Link a concept to its page on first mention, with link text that names the target, never "here" or "this page".
- Use an aside (`:::note`, `:::tip`, `:::caution`, `:::danger`) only for what the reader must not miss, such as a key shown once.
- Use the terms of `use/overview.md`, one term per concept, everywhere.
- Give every image alt text, and every diagram a sentence that says what it shows.
- Use a table for reference data only, never for steps or reasoning.
