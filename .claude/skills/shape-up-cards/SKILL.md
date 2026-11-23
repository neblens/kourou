---
name: shape-up-cards
description: Use when creating, rewriting, merging or splitting cards on the Kourou GitHub project board, or when asked to shape, pitch or size a Kourou feature, or when recording a feature's progress after it is built. Writes each card as a compact Shape Up pitch for a whole feature, with an appetite, a way to test it, rabbit holes and no-gos.
---

# Shape Up cards

A card is a shaped pitch for a whole feature a user notices end to end: a problem worth solving, a fixed time budget, and a rough solution that fits it.

- Never a step of a feature: a card that would not fill a small batch on its own is merged into the feature it serves.
- Never two features a user tells apart in one card, even when they touch the same component.

## Boards

- This repository's board is Kourou, project `2` of the `neblens` org.
- The other boards belong to other repositories: Neblens (`1`, platform) and Neblens Agent (`3`, device agent).
- A board holds only work for its own repository.
- A feature spanning several repositories gets one card per board, with the same title, each pitching only its own side.
- Cards are draft issues, grouped by the `Epic` field (Storage, Export, Delivery, Notifications, Access), sized by `Appetite`, placed by `Status` (Backlog, Todo, In Progress, To be fixed, Done).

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

- Plain business language, no library, language or protocol choice.
- The problem never names the solution.
- How to test lists the checks that prove the solution works, edge cases included, as a person would run them.
- A rabbit hole states the decision taken, not an open question.
- A no-go is something a reader would reasonably expect inside, not filler.
- Follow `common-writing-style.md`: bullets, one sentence each, no em dashes.
- The pitch is never rewritten after the bet: what was built goes in Progress, and the pitch stays as shaped.
- Progress is added once the feature passes its commit gate, with one item per Solution bullet, How to test case and rabbit hole.
- An item is checked only once it shipped and was verified.
- An unchecked item names the card it moved to, or why it was dropped.

## Commands

- Read the board: `gh project item-list 2 --owner neblens --limit 200 --format json`.
- Create: `gh project item-create 2 --owner neblens --title "<title>" --body "<body>"`, then set `Epic`, `Appetite` and `Status`.
- Set a field: `gh project item-edit --id <item id> --project-id <project id> --field-id <field id> --single-select-option-id <option id>`, ids from `gh project field-list 2 --owner neblens --format json` and `gh project list --owner neblens --format json`.
- Edit a draft's title or body with its content id (`DI_...`), not its item id: `gh project item-edit --id <DI id> --title ... --body ...`.
- Record progress: append `## Progress` to the body with `gh project item-edit --id <DI id> --body ...`, keeping the pitch unchanged.
- Merge: rewrite the surviving card, then archive the others with `gh project item-archive 2 --owner neblens --id <item id>`, never delete them.
