---
name: shape-up-cards
description: Use when creating, rewriting, merging, splitting or scheduling cards (pitches) in the neblens Notion product backlog, or when asked to shape, pitch or size a feature, or when recording a Kourou feature's progress after it is built. Writes each card as a compact Shape Up pitch for a whole feature, with an appetite, a way to test it, rabbit holes and no-gos.
---

# Shape Up cards

A card is a shaped pitch for a whole feature a user notices end to end: a problem worth solving, a fixed time budget, and a rough solution that fits it.

- Never a step of a feature: a card that would not fill a small batch on its own is merged into the feature it serves.
- Never two features a user tells apart in one card, even when they touch the same component.
- Only product work is pitched: company tasks (discovery, funding, sales, legal) and the shaping of the next cycle go to the Notion `Tasks` database (`collection://42be2309-ac1c-8173-bb09-000b06a370dc`).

## Backlog

- Cards live in the Notion database `Pitches`, page Neblens > Product > Product backlog, data source `collection://42be2309-ac1c-8198-8c3c-000b89b97881`.
- `Component`: `Neblens` (web app, device API and device agent) or `Kourou` (model storage and export).
- This repository's cards have `Component` `Kourou` and an `Epic` among Storage, Export, Delivery, Notifications and Access.
- A feature with a platform side and a device side is one Neblens card.
- A feature spanning Neblens and Kourou gets one card per component, with the same title and `Epic`, each pitching only its own side.
- `Status`: Draft, Backlog, Todo, In Progress, To be fixed, Done.
- A Draft is still being shaped: a one-sentence summary, no `Phase` or `Appetite`, and it never goes to the betting table.
- `Phase` (Phase 1, Phase 2, Swarm, Phase 3) comes from the Notion page Roadmap and open questions.
- `Target` is the planned window, the window of its phase by default: Phase 1 from 2027-04-01 to 2027-09-30, Phase 2 from 2027-10-01 to 2028-09-30, Swarm and Phase 3 from 2028-10-01, where a single date means not before.
- `Depends on` lists the cards to build first, and `Blocks` is its reverse.
- On Neblens, `Edition` tags the edition that unlocks the feature, from `docs/FEATURES.md`: `Community`, `Silver`, `Gold` (Gold and Platinum) or `Partner`.

## Cycles

- The `Cycles` database (`collection://42be2309-ac1c-8155-b454-000b1d61384a`) holds six-week builds, each followed by a two-week cool-down.
- Before each cycle, the betting table picks cards from Todo and links them through `Cycle`.
- A card bet on a cycle moves to In Progress and takes the cycle's build dates as `Target`.

## Appetite

- Set the appetite before the solution: it is a budget the solution must fit, never an estimate.
- `Small batch`: two weeks.
- `Big batch`: six weeks, the default for a whole feature.
- A pitch that cannot fit six weeks is trimmed to its core, and what is cut becomes small batches built on it.
- `Small batch` for a contained feature, or one added on top of a feature already pitched.

## Body

```markdown
## Problem

- <who is hurt, when, and what it costs today>

## Appetite

- <Small batch, two weeks | Big batch, six weeks>: <why this budget is right for this problem>

## Solution

- <what users can do once it ships, at fat-marker level>

## How to test

- <action a person takes>: <outcome they observe>

## Rabbit holes

- <risk that could blow the budget>: <how the pitch settles it>

## No-gos

- <tempting thing left out>, covered by <other card title> when one exists.

## Progress

- [x] <item that shipped>
- [ ] <item not done>: <card it moved to | why>
```

- A Neblens card with a device side splits its Solution into `### Platform` and `### Device agent`.
- Plain business language, no library, language or protocol choice.
- The problem never names the solution.
- How to test lists the checks that prove the solution works, edge cases included, as a person would run them.
- A rabbit hole states the decision taken, not an open question.
- A no-go is something a reader would reasonably expect inside, not filler.
- Never mix editions in one card: a free, Silver and Gold feature each get their own (see `docs/FEATURES.md`).
- Follow `common-writing-style.md`: bullets, one sentence each, no em dashes.
- The pitch is never rewritten after the bet: what was built goes in Progress, and the pitch stays as shaped.
- Progress is added once the feature passes its commit gate, with one item per Solution bullet, How to test case and rabbit hole.
- Recording progress moves the card to Done in the same edit, or to To be fixed while a shipped item fails its check.
- An item is checked only once it shipped and was verified.
- An unchecked item names the card it moved to, or why it was dropped.

## Commands

- Use the Notion MCP tools, fetching the data source first for its exact property names.
- Read: `notion-query-data-sources` in SQL mode on the `Pitches` data source.
- Create: `notion-create-pages` with parent `data_source_id`, the title in `Name`, the fields as properties and the body as content.
- Set `Target` with `date:Target:start`, `date:Target:end` and `date:Target:is_datetime` set to 0.
- Edit fields with `notion-update-page` `update_properties`, and the body with `update_content`.
- Record progress: append `## Progress` to the body with `update_content`, keeping the pitch unchanged, and set `Status` with `update_properties`.
- Merge: rewrite the surviving card, move the others' `Depends on` and `Blocks` links to it, then move them to the Notion trash with `notion-delete-pages`, which keeps them restorable.
