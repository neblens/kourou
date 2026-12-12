---
name: authoring-skills
description: Use when creating, editing, or reviewing an agent skill (SKILL.md), or when asked how to write, structure, or trim a skill. Covers frontmatter, a loading-budget model, and house style.
---

# Authoring Skills

## Frontmatter

- Two keys, both required.
- `name` is the kebab-case folder name.
- `description` states when to trigger, starting with "Use when", naming the concrete situation and the symptoms an agent would see.
- `description` is the only thing always in context, so a vague one means the skill never fires.

## A skill is a workflow, not an essay

- State the outcome, the constraints and the checkpoints that produce evidence, with a defined exit criterion; number steps only where their order matters.
- End on a verification gate that names the proof (passing tests, clean build, a trace, reviewer sign-off): "seems right" is not done.
- A body of background prose with no steps and no exit is a doc, not a skill.

## Budget content across the three loading levels

Every skill loads in stages: put each piece at the cheapest level that works.

| Level                     | Loaded                      | Holds                 | Budget                 |
| ------------------------- | --------------------------- | --------------------- | ---------------------- |
| 1. `name` + `description` | always, in system prompt    | when to trigger       | ~100 tokens            |
| 2. `SKILL.md` body        | when triggered              | the workflow          | aim under ~200 lines   |
| 3. Extra files, scripts   | on demand, only when linked | heavy reference, code | unbounded, off-context |

- Inline only what every run needs, and link the rest.
- Level 3 costs nothing until the agent opens it, so a skill can bundle unlimited reference.
- Never paste an API reference into the body to "save a hop": that tax is paid on every trigger.
- A skill folder holds three Level-3 content types, each read only when the body links it:

```text
authoring-skills/
  SKILL.md        # the workflow (Level 2)
  reference.md    # instructions: deep guidance, read on demand
  schema.json     # resource: a fact the agent looks up, not memorizes
  scripts/
    validate.py   # code: agent runs it, output enters context, source does not
```

- Prefer a script for deterministic work (validation, parsing, formatting): the code never loads, only its output, so it beats re-deriving the logic.
- Name files for what they hold and link them, or the agent never finds them.

## House style (project rule)

- No em dashes. Use a comma, a period, or parentheses.
- Be concise: cut every word that does not change what the agent does.
- If the explanation is longer than the step, delete the explanation.
- One runnable, commented example beats many. Do not reimplement it per language.

## Checklist

- [ ] `description` starts with "Use when" and names the triggering situation
- [ ] Body is a workflow ending in a verification gate, not background prose
- [ ] Each piece sits at its cheapest loading level; heavy reference and code linked at Level 3
- [ ] No em dashes, no filler
