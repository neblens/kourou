---
paths:
  - "docs/**"
---

# Docs site

- `docs/` is the public Astro Starlight site at `https://kourou.neblens.com`.
- Write in American English (en-US), in sentence case, in a calm, precise, peer-to-peer tone.
- Prefer numbers to adjectives, and never use emoji or words like "revolutionary", "magic" or "AI-powered".
- Describe only what Kourou does today, except `roadmap.mdx`, which the other pages link to rather than repeat, taken without dates from the roadmap of `contributing/product/overview.md`.
- Never copy or link to `contributing/`.
- Draw facts from the code, never from memory.
- State every rule a client or an operator sees in full, since the site owns it.
- Take every color, font, focus and code style from the `--kourou-*` tokens and Starlight variables in `docs/src/styles/theme.css`, never a raw hex in a page.
- The Mermaid `themeVariables` in `docs/astro.config.mjs` are the one place with literal colors, since Mermaid needs them, and each must equal its matching token.
- Every color change covers both themes: the light `:root` block and the `:root[data-theme="dark"]` block in `theme.css`.
- The page is never pure white.
- Amber goes on one primary action per view only, with navy 950 text, never white.
- Never recolor, distort or add effects to the logo, and never shrink it below the height Starlight gives it.
- Copy brand values and assets into the repo as plain values, and never name or link the source they came from.
- Diagrams are mermaid fences, rendered in the browser by `astro-mermaid`.

## Audiences

- `use/` is for developers calling Kourou and `operate/` for the people running an install, each with its own overview, quickstart, guides and reference.
- A page never links into the other tree, saying "your operator" or "the teams calling Kourou" instead.
- The header is the only switch between trees, and the landing page and the splash pages with no sidebar linked from the footer (`roadmap.mdx`, `license.mdx`, `legal-notice.mdx`), the only pages they share.

## Page types

- Each page is one Diátaxis type, except that a guide or a concept page may hold the reference facts of its own subject, as `get-the-images.mdx` and each tree's `storage-and-download-limits.md` do: a tree's quickstart is the tutorial walking one path end to end, a guide in a `guides/` folder, `operate/install-kouadm.mdx` which every operator path needs first, or `operate/reference/client/set-up-a-client.mdx` which opens the client reference, gets one task done, a concept page explains why, at a tree's root, in `use/concepts/`, in `operate/security/`, or in `guides/` right after the first guide it frames, and a reference page states facts to look up: `use/reference/`, `operate/reference/client/`, and the requirements and configuration pages in `operate/guides/custom-deployment/`.
- `use/quickstart.mdx` takes a client from a key to a device download, and `operate/quickstart.mdx` takes an operator from nothing to a running install on one host.
- Each tree's guides follow its quickstart's path in `sidebar.order`, then the other tasks, and the operator guides sit in one folder per sidebar group under `guides/`.
- The `use/` sidebar lists its concept pages after the quickstart and before the guides, which use their terms.
- The landing page is for developers: a navy hero band with the star pattern in its empty right column, then `docs/src/components/Landing.astro` with the problem Kourou solves as plain facts beside a dark panel, how it solves it with a short code example and one column per answer, then where to go next.
- The footer pages keep their title and text to a 45rem column, the nebula pattern of their theme filling the title band past it, and lay out a list of items with `docs/src/components/Features.astro`, as the landing page does.
- The landing page never uses sales copy: no scenario headline, no pain-point story, no FAQ, no feature cards repeating the pages below.
- Title a guide with an imperative verb ("Upload a build"), a concept with a noun, and a reference page with the thing it describes.
- A new task a client or an operator can do gets its own guide, never a section in an existing page.
- A guide shows the tabs of a multi-step flow, and links to the action page for a single call.
- Reference pages own every number and default, each tree's `storage-and-download-limits.md` every limit rule its reader sees, and the other pages link to them rather than repeat them.
- The API reference has one page per action, such as `use/reference/api/models/create-a-model.mdx`, grouped in a folder per resource, never several routes on one page.
- An action page gives its method and path, a table of request fields, an example, the response with a table of its fields, and the errors specific to it, linking to `use/reference/api-conventions.md` for the rest.
- The `kourou` CLI and the Go SDK share `use/reference/client-conventions.md` and get no page per command: each action page shows their call, and `kourou help` and `go doc` list the rest.
- The client reference follows the same pattern: one page per `kouadm` command, such as `operate/reference/client/organizations/create-an-organization.mdx`, in a folder per command group, giving its usage, arguments, an example in `<Tabs syncKey="admin-client">` with the items `CLI` and `Go` for a command calling the admin API, the output with its columns and JSON fields, and its own errors, linking to `operate/reference/client/conventions.md` for the rest.
- The configuration page lists the environment variables, and `kouadm help` lists every flag.

## Writing

- Open every page but the landing page and the legal notice with its most useful fact, never a sentence on who the page is for, and a quickstart or a guide with what the reader will have done.
- Every page but a reference page or a footer page ends with `## Next steps`, two to four links, and a quickstart or a guide also lists its prerequisites after its opening.
- Write in the second person, present tense and active voice, and give steps as imperatives.
- Use plain words, and define each acronym or term a reader of that tree may not know on first use, or replace it.
- Document what most readers need to get started and use Kourou, and move an edge case to its own page linked from where it matters.
- Put the most important fact first, in a page, a section and a sentence.
- Put a procedure in Starlight's `<Steps>`, one action per step, followed by what the reader should see.
- Show every client call, in a tutorial, a guide or an action page, in `<Tabs syncKey="client">` with the items `CLI`, `Go` and `curl`, in that order, so the reader's choice follows them across pages.
- Operator steps call the admin API with `kouadm` only, since curl cannot present its post-quantum client certificate.
- Other operator tools, such as `docker` and `curl`, only run the release images and archives, set up what they need and check that they answer, never a binary no release ships, such as `admin`.
- Every example is copy-pasteable and was run against a real install, with output taken from that run.
- Write placeholders as `<model_id>` and explain each once, below the block that first uses it.
- Link a concept to its page on first mention, with link text that names the target, never "here" or "this page".
- Use an aside (`:::note`, `:::tip`, `:::caution`, `:::danger`) only for what the reader must not miss, such as a key shown once.
- Use the terms of the `## Concepts` table in the tree's overview, one term per concept, everywhere.
- Give every image alt text, and every diagram a sentence that says what it shows.
- Use a table for reference data only, never for steps or reasoning.
- Bold only what a reader scans for, under a tenth of a page, and bold a term the same way on every page.
