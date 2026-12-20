# How to configure duolog

Configure roles, worker settings and account limits here. The defaults are
in [config.default.yaml](../internal/core/config/config.default.yaml).

## Where duolog reads the config

duolog merges four layers. A later layer changes only the fields it names. A
list, such as `policy.rules`, is one field, so a later list replaces the earlier
one. The default deny rules stay in every case.

| Order | File | Use |
|---|---|---|
| 1 | The embedded default | The rules that ship with duolog |
| 2 | `duolog/config.yaml` in your user config folder | Your rules for all projects |
| 3 | `.duolog/config.yaml` | The project rules. Commit this file |
| 4 | `.duolog/config.local.yaml` | Your private changes. Git ignores it |

In a linked worktree, duolog reads layers 3 and 4 from the main checkout's
shared `.duolog/`. The exception is `agents.codex.skills_dir`, which reads
the worktree's files as [described
below](#where-codex-keeps-its-project-skills).

A local file that Git tracks, for example one added with `git add -f`,
reaches everyone who clones the repository. duolog then reads it with the
rules of `.duolog/config.yaml`: it may only make paid runs, prices, the
account limits and worker settings stricter, and duolog names each value it
ignores. When Git
cannot say whether it tracks the file, duolog treats it as tracked. Outside
a Git checkout, such as a project downloaded as an archive, nothing shows
that the file is yours, so duolog reads it with the same rules, and
`duolog doctor` says why its opt-ins were ignored. Put your own opt-ins in
your user config there.

The user config folder is the one that Go's `os.UserConfigDir` returns. On
macOS it is `~/Library/Application Support`. On Linux it is `~/.config`.

An unknown key is an error. This catches typing mistakes, but it also means a
config that works with a newer duolog may fail with an older one.

A config that does not load stops every duolog command that reads it, the
hooks and the gate included. The gate then fails closed and denies each
worker action. duolog says so in two places, with the file and
the line:

| Where | What it says |
|---|---|
| `duolog doctor` | `error: config error in <file>, line <n>: <message>; hooks and the gate cannot load their rules`, as its first line. Doctor then stops and fails |
| The lead's session start and each prompt | One line of context: `duolog: config error in <file>, line <n>: <message>; the gate cannot load its rules` |

The line number is left out when duolog cannot tell it. A problem found after
the files merged, such as a role with an unknown model, names no file.

## How to check your config in the editor

The config has a JSON Schema. Put this line first in `.duolog/config.yaml`:

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/lorem-dev/duolog/main/duolog-config.schema.json
```

The link points to `main`, so you do not need to change it after an upgrade.
The schema on `main` can describe a newer version than yours. For a schema
that matches your installed binary, run `duolog config schema > schema.json`
and point your editor at that file. duolog generates the schema from its Go
types.

## How a role chooses an agent, model and effort

A role names a kind of work. It has these fields:

| Field | Meaning |
|---|---|
| `use` | The agent, model alias and effort that do the work |
| `fallback` | The alternate route when the `use` agent is unavailable. A route to the lead's agent returns work to the lead; see [below](#how-a-fallback-returns-work-to-the-lead) |
| `sandbox` | `read-only` or `workspace-write`. The most the worker may do to files |
| `context` | `minimal` drops the project instructions, the skill list and, for Claude, every `CLAUDE.md`; `project` keeps them |
| `session` | `fresh` starts a new run; `resume` continues a thread |

To see the result for one role, run:

```bash
duolog route review_final
duolog route review_final --json
```

To see every role and its model, run `duolog roster`. Add `--versions` to see
which Codex version each alias resolves to.

## How a fallback returns work to the lead

When a fallback selects the lead's agent, `duolog delegate` returns a
`run here` answer instead of starting a worker. This applies to Claude and
Codex leads, even when the fallback uses a different model of that agent.
For example, disabling Codex moves the default `planner` from Codex `sol`
to Claude `sonnet`. With a Claude lead, this returns work to the lead.
It does not start a Sonnet worker.

In ordinary role routing, either of these rules makes the lead do the work
itself, with the answer `run here: self task=<task>`:

- The role has `session: resume`, and the route and lead have the same
  agent and normalized model alias. duolog maps concrete model names to
  aliases before comparing them.
- The role has `context: minimal`, both normalized model aliases have entries
  in `models`, and the lead's input price is at most the route's input price.
  This rule applies even across agents, and does not require `session: resume`.

These rules ignore the task's read size. Otherwise, a fallback to the lead's
agent uses the task's `Read` entries to choose the answer:

| Condition | Answer | What the lead does |
|---|---|---|
| At most `limits.self_max_read_files` distinct files and `limits.self_max_read_lines` total lines | `run here: self task=<task>` | Does the work itself |
| Either limit is exceeded, or a referenced file is unreadable | `run here: subagent model=<model> effort=<effort> task=<task>` | Starts its own subagent with the returned model and effort |

The read limits default to 3 files and 200 lines. A line range counts only
its lines. The returned effort never exceeds a known lead effort.
For the default `planner` fallback, a Sonnet lead matches the resume rule.
An Opus lead matches neither rule at the default prices: it gets `self` for
small reads and `subagent model=sonnet` for larger or unreadable reads.

To request a real Sonnet worker from an Opus lead, set the role's `use`:

```yaml
roles:
  planner:
    use: {agent: claude, model: sonnet, effort: medium}
```

`--force` skips only the small-task rule; the rules above still apply.
See [the router](../internal/core/route/router.go) and
[delegation](../internal/app/delegate/run.go) for the routing decisions, and
[read placement](../internal/app/delegate/prepare.go) for the read limits.

## How duolog balances subscriptions by pace

A new task starts on the role's `fallback` agent when the `use` agent runs
ahead of pace. This spreads work over both subscriptions, so neither runs out
before its window resets. The ladder `use`, then `fallback` still decides the
agent. Roles keep their names by kind of work.

An agent is ahead of pace in either of two cases:

- Its used share of the weekly window is more than `routing.margin` above the
  share of that window that has passed.
- Its five-hour window is more than `0.80` used.

The task moves only when all of these hold:

- The `use` agent is ahead of pace.
- The `fallback` is another agent, and it is not ahead of pace.
- The `fallback` runs on a subscription. A paid run or a run that can spill
  into overage is never a target.
- Both quota reads are fresh. Unknown or stale quota means no balancing, and
  the task stays on `use`.

A role may set `balance: false`. Pace balancing then never moves it to its
`fallback`. The ladder `use`, then `fallback` still applies when the `use`
agent is unavailable or out of quota. The default is `true`. The default
`planner` and `review_cross` set `balance: false`, so they stay on Codex as
long as Codex can run, while code moves to Claude when Codex runs low.

`review_cross` reviews what the other vendor wrote. It runs `sol` on Codex at
`high` effort, falls back to `opus` on Claude, reads only (`read-only`), and
has the gate rights of `review_final`. The lead ends a large batch with it;
`review_final` stays for the rest. A project or shared local layer changes
`balance` or `review_cross` like any other role field. No learned class lists
`review_cross`, and a class named for it does not move it: it stays on Codex
while Codex can run.

Once a task has moved away, later tasks stay away until the `use` agent falls
below pace minus the margin. This keeps work from flipping back and forth at
the edge. duolog keeps this one flag per agent in its account state folder.

`duolog route`, `duolog delegate` and `duolog peer open` print the reason:

```text
$ duolog route implement
claude sonnet medium
reason: implement -> claude sonnet: codex 61% of the week at 44% elapsed
```

On a workspace account the used share is the share of the usable part of the
window. A task you pin with `--use` or a profile is never moved to another
agent. `--use` picks the target but does not bypass the quota reserve: when a
window of that agent has no headroom, the task is refused with a line that
names the window and its sum, such as `codex weekly window: 85% used + 1% this
task + 15% reserve = 101%, over 100%`.

| Key | Default | Meaning |
|---|---|---|
| `routing.balance` | `pace` | `pace` balances; `off` keeps the ladder as written |
| `routing.margin` | `0.10` | How far the used share may pass the elapsed share |
| `routing.agent_order` | `[claude, codex]` | The order in which a task whose role names no usable fallback takes an agent: the first one that is registered, switched on, available and not the role's own agent |
| `routing.small_task_files` | `2` | The most files a task's `## Write` section may name for duolog to keep the task in the lead instead of starting a worker; `0` turns this off |

The shared `.duolog/config.yaml` may only tighten these keys. It cannot turn
`balance` off, and it cannot raise `margin`. It may not set
`small_task_files` at all, so that a repository cannot keep work out of the
workers. duolog ignores such a value and names it. Your user file and a local
file of your own may set any key freely.

A hand-over has a fixed cost, so a small task costs less done in place. When
`## Write` names at most `routing.small_task_files` files and the role writes
(`implement`, `mechanical`, `tests`, `docs`, `planner`),
`duolog delegate` starts no worker and answers `run here: self`, with the
reason. It never keeps read-only roles or reviews in the lead. It also skips a
task whose `## Write` is missing, empty, or lists a
glob or folder (a trailing `/` counts even before the folder exists), a
target pinned with `--use`, calibration, judge, replay and escalation runs,
learning mode, and a lead in plan mode.
Pass `--force` to `duolog delegate`, or `force: true` to the MCP `delegate`
tool, to skip this small-task rule. The routing rules
[above](#how-a-fallback-returns-work-to-the-lead) still apply.

## Which models the default roles use

Give whole features to `planner` and keep small fixes in the lead. A project
can change any role. See the
[cost study](research/2026-11-01-cost-study.md) for the measurements.

| Role | Default | Why |
|---|---|---|
| `planner` | Codex `sol`, medium, minimal context, resumed thread | Reads, implements, checks and reports risks and hunks; avoids repeated lead reads |
| `debug` | Codex `sol`, medium, read-only, resumed thread | Finds causes within one repository; no false claims in the study |
| `debug_hard` | Claude `opus`, high, may edit | For logs and evidence across components; those cases were not measured |
| `review_intermediate` | Codex `sol`, medium, read-only | Terra cost half as much but made false findings in half its review runs |
| `plan`, `review_final` | Claude `opus`, high, read-only | Mistakes in planning and final review cost most |

## How to give every worker the same rules

Put test commands, tools and protected files in `.duolog/brief.md`. duolog
prepends it to fresh worker input for caching; resumed threads already have
it. It must be a regular file of at most 32 KiB; links are ignored to avoid
reading secrets. It shares `wire.inline_max_bytes` with Read files.

Workers are told not to commit, push or ask the user, and to edit docs or
changelogs only when Write lists them. The lead owns the workflow; workers
follow the task. Missing workflow skills or steps do not block work. Other
project rules, especially security, privacy and write limits, still apply.

## Why the config holds only model aliases

The config uses `fable`, `opus`, `sonnet`, `haiku`, `astra`, `sol`, `terra`
and `luna`. Claude Code resolves its own aliases when it runs. For Codex,
duolog picks the newest visible `gpt-<version>-<family>` from
`codex debug models`. duolog caches that list for up to 24 hours, and uses
an older cached list when the command fails. A full model name in a role
pins that version on purpose.

The models `fable` and `astra` are for manual use. duolog refuses them unless
you pass `--allow-manual-model`. The list is `limits.manual_only_models`.

## How the lead limits the worker

The lead's own settings are the ceiling:

- A worker never runs above the lead's effort. The scale is `low`, `medium`,
  `high`, `xhigh`, `max`, `ultra`. An unknown lead effort sets no ceiling.
- A worker never gets a wider permission mode than the lead. See
  [Permissions](permissions.md).
- A worker has `DUOLOG_DEPTH=1`, so it cannot delegate again.
  Claude workers and live Claude peers also start without the Agent and Task
  tools.

duolog never passes `--dangerously-bypass-approvals-and-sandbox`. Claude
`bypassPermissions` requires a user-configured role entry, a full lead and
gate preflight; see
[Permissions](permissions.md#how-a-workers-native-mode-is-chosen).

## What the other sections do

| Section | What it sets |
|---|---|
| `wire` | The bus line limits and the inline size |
| `skill_tests` | `ask` (default), `always` or `never` for cross-model skill tests. Save a local preference with `duolog skill test --remember`. See [Skill tests](skills.md) |
| `limits` | Live sessions, how long a worker may run, and the size of a task the lead may do itself. See [below](#how-many-sessions-run-at-once) and [How long a worker may run](#how-long-a-worker-may-run) |
| `routing` | Pace balancing of subscriptions. See [above](#how-duolog-balances-subscriptions-by-pace) |
| `models` | The agent and the prices for each alias. They drive admission of paid runs and the estimates of `duolog stats` and telemetry. Claude cache writes cost 1.25 times `input` for the five-minute cache and 2 times for the one-hour cache |
| `agents` | Which registered agents may run tasks, with `enabled: true` or `false`. One key per agent: `claude`, `codex`, ... The built-in agents are on; any other registered agent is off until you switch it on. `agents.codex.skills_dir` sets Codex's project skills folder; see [below](#where-codex-keeps-its-project-skills) |
| `paid_runs` | Paid runs per agent with a daily USD cap, and the usable share of a workspace account. One key per agent: `claude`, `codex`, ... See [below](#how-paid-runs-are-allowed-and-capped) |
| `balance` | How old a quota read may be, and how learned window rates set the session tiers |
| `sessions` | When a resumed thread closes |
| `policy` | The rules for worker actions. See [Permissions](permissions.md) |
| `capabilities` | What to do when the other agent lacks a skill, plugin or server |
| `sync` | How agents and skills are generated. `sync.agents.model_map` maps a Claude alias to a Codex alias; `sync.agents.model_rows` lists the aliases that stand for one another, one row per model with a key per agent, such as `{claude: opus, codex: sol}`. A pair that `model_map` and `model_rows` map differently is an error. See [Sync](sync.md) |
| `env_passthrough` | The only variables a worker inherits. A free run still drops names that bill per token. A Codex lead's MCP server forwards these names to the runs it starts; run `duolog install` again after you change them. See [Getting started](getting-started.md#how-the-lead-uses-the-duolog-mcp-server) |
| `workers.inherit_plugins` | `false` (default): a Claude worker or peer turns off every plugin your user and project settings enable, except duolog's own. `true`: it loads them all, as your own sessions do. See [below](#what-workers-inherit) |
| `workers.compact_window` | `auto` (default): Claude workers, peers and the lead compact at the size `workers.compact_ladder` gives for your plan. `0`: Claude's own default. `100000` to `1000000`: the context size in tokens at which they compact. See [below](#what-workers-inherit) |
| `lead.compact_notes` | `true` (default): the lead's compaction keeps the open peers, asks, branches and pull requests, and lists the live peers again afterwards. `false` turns both off. See [below](#how-the-lead-keeps-its-state-through-compaction) |
| `lead.fresh_session_hint` | `200000` (default): the context size in tokens from which a Claude lead is reminded to offer you a fresh lead session. `0` turns this off. See [below](#how-the-lead-offers-a-fresh-session) |
| `lead.notify` | `true` (default): duolog alerts you when something waits for you: a terminal notice when a Claude lead's turn ends with news, and a desktop notice for an ask only you can answer and for an MCP `delegate` run that ends failed, needing input or handed back. `false` keeps the notice lines and drops the alerts. Only the user config and a local config of your own may set it. See [Rex](rex.md#how-the-person-is-called-back) |
| `rex` | Timeouts and capture settings for live sessions. See [Rex](rex.md) |
| `rex.stuck_notify_minutes` | Minutes before `peer wait` sends one reminder for an unanswered question. Default: `5`; `0` disables reminders |
| `rex.auto_answers` | Ordered `{match, answer}` rules for safe peer questions. Defaults to answering `Hooks need review` with `Continue without trusting`. A project list replaces the defaults; `[]` disables it. Trust and persistent approval grants are refused; a pane's startup folder-trust question is a [built-in answer](rex.md) for the lead's own project only |
| `coauthors` | Enable worker credit and set commit co-author templates, one key per agent: `claude`, `codex`, ... See [Getting started](getting-started.md#how-to-credit-the-workers-in-commits) |
| `worker_modes` | The native permission mode a `delegate` worker starts in, per role and per model family, one key per agent: `claude`, `codex`, ... See [below](#which-layers-may-change-worker-modes) and [Permissions](permissions.md#how-a-workers-native-mode-is-chosen) |
| `telemetry` | The local history of runs, quota and routing. See [below](#which-layers-may-change-telemetry) and [Telemetry](telemetry.md) |

## Where Codex keeps its project skills

By default, `duolog sync` puts Codex's project skills in `.agents/skills`.
Set `agents.codex.skills_dir` to use another folder. Codex loads skills from
`.codex/skills` too, so a repository can drop `.agents/`:

```yaml
agents:
  codex:
    skills_dir: .codex/skills
```

The value is a path below the project root, written with slashes. Set it in
`.duolog/config.yaml` or `.duolog/config.local.yaml`, not in your user config.
An empty value, an absolute path and a path with `..` are errors. So is a
folder that is, holds or sits inside `.git`, `.duolog`, `.claude/skills`,
`.claude/agents` or `.codex/agents`, and `.codex` itself. Case does not matter.
Only `agents.codex` has this key. User scope keeps `~/.agents/skills`.

`skills_dir` reads the worktree's project and local files. If its local file
is absent, it uses the main checkout's local file.

Sync and `duolog caps` use the folder. When you change the key, the next
`duolog sync` writes the skills to the new folder. It removes the files it
owns from the old folder, and removes that folder when it is empty.

For duolog's own user-scope skills and removal of old project copies, see
[Getting started](getting-started.md#where-duolog-keeps-its-skills).
A backup with different content gets a `.1`, `.2` or later suffix. If it
cannot be written, install fails and keeps the file. A folder at or below
a link stays with a note. A file duolog does not own stays. `duolog caps` reads
both folders until the
old one is empty; the new folder wins on duplicate names.

If Codex is the sync source and you change the key, move the skills by hand
first. Until then sync reports the old folder and removes nothing. The same
holds for `--switch-direction`. Once an old skill is gone for good, sync
treats it like any deleted source. If both names lead to one directory, for
example through a link, sync keeps the files and does not write through the
link.

## How the lead keeps its state through compaction

When Claude compacts the lead's conversation, the summary can lose which peers
are open and what the lead was doing with them. With `lead.compact_notes: true`
(the default), `duolog install` adds a `PreCompact` hook to the lead's Claude
settings. The hook prints instructions that Claude adds to the summary: keep
the open peers with their task files and worktrees, the asks still open, and
the branches and pull requests the lead works on. It then prints the live
`duolog peer list` lines, at most 20. The session start that follows a
compaction prints the same peer lines again. Set `lead.compact_notes: false`
to print neither; the hook reads the setting when it runs. Workers and Codex
leads are not changed.

## How the lead offers a fresh session

Every turn of a lead reads its whole context again, so a long lead session
costs several times a short one. When a Claude lead's prompt hook finds that
the context of the last assistant turn (input, cache read and cache creation
tokens in the session transcript) is at least `lead.fresh_session_hint`
tokens, and no peer or foreground worker of the lead runs, it adds one line
that reminds the lead to tell you that a fresh lead session can take over once
the current wave of cards is finished and written in the plan, with the plan
file and the next card as the hand-over.

The offer is a note, not a question. The lead does not ask in a dialog or wait
for your answer: it goes on with the next card. If you do not answer, the
session goes on and Claude Code compacts it as usual, when the context reaches
the compact window or after about an hour idle (idle compaction). duolog never
starts a session or closes one; the lead does that only when you ask.

The line comes once per lead session, and again each further 100000 tokens.
`0` turns it off. Only your user file and a local file of your own may set the
key; the shared `.duolog/config.yaml` may not, and duolog ignores such a value
and names it. A lead whose size cannot be read, such as a Codex lead, gets no
line and no error.

## What workers inherit

The default environment includes PATH, HOME and USER, plus `CODEX_HOME` and
`CLAUDE_CONFIG_DIR`. It leaves out `ANTHROPIC_API_KEY` and `OPENAI_API_KEY`:
a worker or peer that gets one is billed per token, even when you run on a
subscription. Windows also keeps SYSTEMROOT, USERPROFILE, APPDATA,
LOCALAPPDATA, TEMP, TMP, PATHEXT, COMSPEC and PSMODULEPATH. PSMODULEPATH
lets PowerShell find its modules without a slow search; in one check, each
cmdlet that loaded a module took 18 to 30 seconds without it. An explicit
`env_passthrough` replaces these defaults.
The worker always gets `DUOLOG_DEPTH=1`, its `DUOLOG_LEAD` and `DUOLOG_ROLE`.

Any other variable of your shell is dropped, `DOCKER_HOST` among them. With
Colima or another daemon at a socket of its own, a worker's Docker-backed
tests then cannot find it. List the defaults again with `DOCKER_HOST` in
`.duolog/config.yaml`:

```yaml
env_passthrough: [PATH, HOME, USER, CODEX_HOME, CLAUDE_CONFIG_DIR, DOCKER_HOST]
```

A worker may also set it in front of a command, as
`DOCKER_HOST=unix:///<home>/.colima/default/docker.sock go test ./...`; the
gate judges that as `go test ./...`. See
[Permissions](permissions.md#which-rules-apply-by-default).
Codex trust, hooks and capabilities read `CODEX_HOME` when set. Claude hooks,
permissions and capabilities read `CLAUDE_CONFIG_DIR` when set. Home lookups
use the OS home directory, including USERPROFILE on Windows.

A Codex worker runs its commands with `allow_login_shell=false`. A login shell
reruns your profile, which can reset PATH and lose tools such as `node` from
nvm. The worker keeps the PATH that duolog passes.

A Claude worker starts with auto memory off. Claude keeps that memory per
project path, so a worker's notes would reach the lead and every later session
of the project. It also starts with no MCP servers, because in the cost study
the configured servers added 7.4 thousand tokens to every call. A task that
names an `mcp:` or `plugin:` need keeps them, unless every MCP need is
bridged. A
`minimal` Claude worker skips every `CLAUDE.md`, the one in your home folder
too: Claude loads that file as project instructions when the project is inside
the home folder. A `minimal` worker of either agent keeps its skills only when
the task names a `skill:` or `plugin:` need.

A Claude worker or peer also starts with your plugins off. Every enabled
plugin adds its skills to every request, about 16 thousand tokens for a typical
set. duolog reads `enabledPlugins` from the same user, project and local
settings it reads for the route, and passes the worker an `enabledPlugins` map
in `--settings` that sets each enabled plugin to `false`, except duolog's own.
Your settings files are not changed, and the lead and your own sessions keep
their plugins. Set `workers.inherit_plugins: true` to keep plugins enabled.
Codex workers are not changed here.

`workers.compact_window` sets the context size, in tokens, at which Claude
workers, peers and the lead compact. When it is not `0`, duolog sets
`CLAUDE_CODE_AUTO_COMPACT_WINDOW` to it in the `env` block of the `--settings`
that every Claude worker and peer gets. It is `auto` (the default), `0`
(Claude's own default) or a number from `100000` to `1000000`. Codex workers
are not changed.

`auto` reads your Claude plan at worker start, from the same quota read that
admits the worker, and takes the window from `workers.compact_ladder`. A plan
that is not in the map, or one the read could not name, gets the smallest
value in the map above `0`: `300000` with the defaults. That keeps a session
from running to Claude's own default, which on Opus can be the whole
1M-token context. A plan the map lists with `0` gets Claude's own default.
A window below `300000` is no cheaper: after each compaction the lead reads
the code again, and a 150k window cost 26 to 31% more in the
[compact window study](research/2026-11-11-compact-window-study.md).

| Plan | `workers.compact_ladder` default |
|---|---|
| `pro` (the $20 plan) | `300000` |
| `max` (the $100 plan) | `500000` |
| `ultra` (the $200 plan) | `700000` |

duolog takes the plan name from what Claude reports. Claude names the $200
plan `max` and tells it apart by the tier `max_20x`; duolog reads that pair as
`ultra`.

Your own `compact_ladder` replaces single keys, such as `pro: 400000`, and
adds plans (`free`, `team`, `business`, `enterprise`, `edu`). Each value is `0`
or from `100000` to `1000000`.

A project layer, or a local layer that counts as shared, may only lower
`compact_window` and `compact_ladder` values and set `inherit_plugins` to
`false`; duolog ignores any other `workers` value there and names it. A plan
such a layer adds may not go above the smallest value of the layers below it,
which that plan got before.

The lead gets the same window. `duolog install` (project scope, Claude) reads
your plan from `claude auth status`, takes the window by the same rule, and
writes `CLAUDE_CODE_AUTO_COMPACT_WINDOW` into the `env` block of
`.claude/settings.local.json`, the project's local settings that Claude keeps
out of Git. Install and `duolog doctor` name the fields the plan came from,
such as `subscriptionType max, planTier max_20x` for Ultra. When the read
fails, install keeps the window it wrote before; with none, the lead gets the
smallest ladder value. Run install again after you change plan. A window of
`0` writes nothing. duolog
records the value it wrote in `.duolog/lead-compact.json`, and
`duolog uninstall` removes only that value: one you set or changed stays.

If you set `CLAUDE_CODE_AUTO_COMPACT_WINDOW` yourself, install keeps your value
and says where it found it: in `.claude/settings.local.json`, in another
settings file the lead reads (user, project, a folder above, managed policy),
or in the environment when no settings file sets it. A value duolog wrote
earlier is then removed, because the local file applies over your other
settings. `duolog install --check` and `duolog doctor` print the window that
applies and who set it, and name a project install that has not set one yet.
The lead's window takes effect in the next Claude session.

A free run never gets a name that can bill per token, even when
`env_passthrough` lists it. A free run is one that must stay on your
subscription. The names are matched by their shape, so a new key or provider
switch is caught too:

| Agent | Names a free run drops |
|---|---|
| Claude | `ANTHROPIC_` names that end with `_KEY`, `_TOKEN` or `_BASE_URL`; names that start with `CLAUDE_CODE_USE_` or `AWS_BEARER_TOKEN_`; `ANTHROPIC_PROFILE` and `ANTHROPIC_FEDERATION_RULE_ID` |
| Codex | `CODEX_API_KEY`; `OPENAI_` names that end with `_KEY`, `_TOKEN` or `_BASE_URL`; `OPENAI_FEDERATION_RULE_ID`; the key that the default provider names |

An `AWS_BEARER_TOKEN_*` variable counts even when its value is empty, so one
set globally makes every Claude worker paid. `duolog doctor` prints one line
for each, with the name only.

`CLAUDE_CODE_OAUTH_TOKEN` is a subscription login, so a free run gets it when
`env_passthrough` lists it. A Claude base URL passes too when it matches an
entry of `paid_runs.claude.subscription_endpoints`. Only a paid run of an
agent with `paid_runs.<agent>.allow` gets the other names; see
[below](#how-paid-runs-are-allowed-and-capped). duolog compares names only
and never prints a value.

Free Claude workers and peers always start with fast mode off. Their
`--settings` JSON holds `"fastMode": false`, and no duolog setting changes
that. duolog turns it off because fast mode can draw on usage credits even
inside a subscription window. A paid run keeps the fast mode your settings
choose, since it is paid anyway. duolog never changes the lead's settings or
environment: it only reports how the lead is billed, in `duolog quota` and
`duolog doctor`.

### If you use an API key on purpose

While a name that a free run drops is set in duolog's environment or listed
in `env_passthrough`, and paid runs are not allowed for that agent, the first
`delegate` or `peer open` of each lead adds one line per name. `duolog doctor`
warns every time. Without a registered lead, every launch adds the line. For
`ANTHROPIC_API_KEY` it reads:

```text
claude workers no longer get ANTHROPIC_API_KEY. To let them use it, set paid_runs.claude.allow: true with a daily_cap_usd above 0 and list the key in paid_runs.claude.env.
```

The warning of `duolog doctor` ends with an example to copy:

```text
Example config: paid_runs: {claude: {allow: true, daily_cap_usd: 5, env: [ANTHROPIC_API_KEY]}}
```

When the key was the agent's only login, the login check fails. duolog does not
start a browser login, which would switch your billing, whatever
`capabilities.on_auth_failure` says. The task goes to the lead with the same
line, or with `fail` the delegation fails with it.

To let workers use the key, allow paid runs for that agent with a daily cap,
in `.duolog/config.local.yaml` or your user config:

```yaml
paid_runs:
  claude: {allow: true, daily_cap_usd: 5}
```

`paid_runs.claude.env` already lists `ANTHROPIC_API_KEY`, and the Codex one
lists `OPENAI_API_KEY`. Add a name there only when a paid run needs another
variable. The line and the warning stop once the name passes. duolog still
tries the subscription first. Paid runs require an opt-in and a rolling
24-hour admission cap. Running tasks can exceed the cap.
Calibration on a paid route also needs `paid_runs.<agent>.calibrate: true`.
See
[Calibration](calibration.md#what-calibration-costs-and-how-it-limits-spend).

## How paid runs are allowed and capped

Paid runs are off by default. An opt-in and a rolling 24-hour admission cap
are required; the cap does not stop an admitted run.

Before each run, duolog decides how the run would be billed. It reads the
run's environment, every settings layer, its arguments and the free quota
reads, never a plan or provider name:

| Verdict | Meaning |
|---|---|
| `subscription` | The run uses a subscription window, and paid overage is off |
| `subscription_overage` | As above, but a run past the window would cost money |
| `paid` | Billed per token or credit, or duolog cannot tell |

An unknown value, a settings file it cannot read and a failed or stale quota
read all count as `paid`, so a doubt never spends money. A delegation tries
every free candidate of the role, `use` then `fallback`, before a paid run. A
target you pin with `--use` or a profile keeps its agent. When no candidate
may run, the task goes to the lead with one line that names the signal and
its layer, never its value.

| Key | Default | Meaning |
|---|---|---|
| `paid_runs.<agent>.allow` | `false` | Lets that agent's workers and peers run on a paid route |
| `paid_runs.<agent>.daily_cap_usd` | `0` | Admission budget for estimates and settled costs in the last 24 hours, not a calendar day. Must be above 0 with `allow`; missing it is a load error. Running tasks can exceed it |
| `paid_runs.<agent>.env` | the agent's API key | Optional. Variables that only a paid run of the agent gets |
| `paid_runs.<agent>.calibrate` | `false` | Lets calibration use a paid route. Needs `allow` too |
| `paid_runs.<agent>.account` | `auto` | `workspace` uses only `usable_share` of each window. Workspace evidence in the quota read always wins |
| `paid_runs.<agent>.workspace_tasks` | `1` | How many tasks of that agent run at once on a workspace account, still within the session limits. Only the user config may raise it |
| `paid_runs.usable_share` | `0.5` | The share of each window duolog uses on a workspace account, above 0 and at most 1 |
| `paid_runs.claude.subscription_endpoints` | none | Named base URLs that count as your subscription, such as a company gateway in front of the claude.ai login |

A Codex enterprise or workspace seat on a per-person spend limit works by
default, with no setting: duolog treats it as a subscription. Its limit,
`individualLimit`, is the seat's own spend limit, and duolog stops before it.

Codex sends that limit instead of the five-hour and weekly windows, and sends
the ordinary usage permission as null. A seat counts only with all of these:

- a chatgpt route, and the permission present and null
- no primary or secondary window
- an `individualLimit` with a positive numeric `limit`, a numeric `used`, a
  reset in the future and room left
- a plan name on the account and on its limit that is not a personal one
  (`plus` and the like) and does not name usage-based or pay-as-you-go billing;
  a name duolog does not know counts, so a new enterprise plan works

Anything else stays unknown, which counts as `paid`: a missing permission, an
empty or missing plan, a
`limit` of `0` or `unlimited`, no amount, or only `remainingPercent`. A
permission that says `false` always wins, even from a duplicate with other
numbers. A spend control or reached limit also refuses runs.

duolog shows the limit as the `individual` window, at the higher of `used`
over `limit` and 100 minus `remainingPercent`. Its length is unknown, so it
keeps the weekly lead reserve. An open limit is workspace evidence, so a seat
is a workspace account even with no workspace name, and duolog uses only
`usable_share` of it. When Codex reports credits on the seat, the verdict is
`subscription_overage`. A bad limit beside another window is left out; with no
other window the read fails.

The cap covers the last 24 hours, not a calendar day, so it cannot be spent
twice around midnight. A paid run starts only when the spend of the last 24
hours, the runs in flight at their estimates and this run's estimate stay
within the cap. The estimate comes from the tokens of earlier runs of the
same kind and target, or a high starting bound without them, times the
prices in `models`. A run in progress is not
stopped at the cap; the next admission sees what it spent. Each agent runs
one paid task at a time.

A peer pane keeps the route and the billing it opened with: its environment,
its home folder and the settings layers of its project. Each task sent to it
is admitted again, against the cap and the windows as they are then, and
counts as paid when the pane opened paid. A send from a command that would
put the pane on another route, such as a shell without the pane's API key,
is refused; close the pane with `duolog peer close` and open it again.

A finished run counts the larger of two costs: its tokens times the prices,
and the cost the agent's CLI reports. The prices leave out fast mode and
cloud surcharges, so the spend is a lower bound of the bill. A paid target
without a price is refused. The prices drive admission of paid runs.

duolog never spends paid overage, workspace credits or reset credits on
purpose, and `allow` does not change that. On `subscription_overage` it
stops before the window runs out and refuses a run whose estimate does not
fit in what is left. A run that still crossed into overage counts as paid,
and the next admission treats that agent as `subscription_overage`.

The spend and the in-flight runs live in duolog's user state, next to the
account state, because the money belongs to the account and not to one
project. `duolog quota` and `duolog doctor` show the verdict of each agent's
worker, peer and lead, with the signals, the account kind and a line such as
`paid allowed: 1.20 of 5 USD in 24 h, 0.40 in flight`.

A quota read that does not end in time is read once more, with twice the
time. A busy machine can take seconds to start the agent's CLI, and a Claude
read starts it twice in a row: for `/usage` and for `auth status`. A Claude
`/usage` that fails or ends without a report, on a login that still names a
subscription, is read once more too. The read for `routing.balance: pace` is
not read again: an agent whose read fails is left out of the balance.

When that second read also fails, duolog can use the last good read of the
same route, for as long as `balance.max_age_seconds` allows, counted from
that read: 120 seconds by default. `duolog quota` and `duolog doctor` then say
`using a good quota read N s old`. The earlier read keeps what it
said, so a read that was paid or rejected stays so. Without such a read the
verdict is `paid`. A failed read that shows anything about the account also
stays `paid`, whatever came before: a report that refuses windows, a login
that is out, on an API key, on another provider or unreadable, which duolog
learns from `auth status` after a failed `/usage`. So does a request that needs
a read made now, such as one that waited for a slot. The good reads are kept in
`quota-reads.json`, next to the account state, with names and numbers only.
Workers cannot read or write that folder.

duolog frees a slot and its estimate only when it can prove that the run or
the pane ended. A hold it cannot settle, such as a pane whose `peer open`
was stopped after the pane started, stays and shows in `duolog quota` and
`duolog doctor` as a `held:` line with the reason. Close the pane if it
still runs, then end the hold with `duolog peer release <id>`. The command
refuses while the pane or the command that holds it still runs.

You share `.duolog/config.yaml` in Git, so a cloned repository must not turn
on spending. That file may only make these stricter: `allow: false`,
`calibrate: false`, a lower cap, a lower `usable_share` or
`account: workspace`. Its `models` may raise a price but not lower one, may
not move an alias to another agent or family, and may not price a new alias,
which paid runs then refuse. duolog ignores a looser value there, and
`duolog quota` and `duolog doctor` name it. Turn paid runs on in an untracked
`.duolog/config.local.yaml` of a Git checkout or in your user config.

duolog reads managed settings files, but managed policy outside files is not
checked. A device management profile on macOS or a Windows registry policy
can still turn on a paid route or fast mode for Claude, and `duolog doctor`
says so.

## How many sessions run at once

duolog limits live sessions per agent, by the size of its subscription, and
for all agents together. A larger window holds more parallel work, and a
window duolog has not measured gets the cautious value.

A live session is a running worker process, such as a delegation, fresh or
resumed, or a calibration cell. An open peer pane counts, idle or busy. An
idle resumable thread runs no process and does not count. The count belongs
to the account, across every lead and project.

| Key | Default | Meaning |
|---|---|---|
| `limits.max_total_sessions` | `10` | Live sessions of all agents together |
| `limits.sessions_by_tier.small` | `3` | Live sessions of an agent at the small tier |
| `limits.sessions_by_tier.medium` | `5` | The same at the medium tier |
| `limits.sessions_by_tier.large` | `10` | The same at the large tier |
| `limits.session_wait_seconds` | `60` | How long a delegation waits for a free slot |

The tier comes from a measure, never from a price or a plan name: the share
of a quota window that one million weighted tokens uses, learned from earlier
runs. A small tier is about a personal plan of 20 USD a month, medium a window
about 5 times larger and large about 20 times larger. An agent with no
measured rate yet is `small`, and so is one with a `paid` verdict or a
workspace account. A paid run or a workspace account runs one task at a time
per agent, even when the tier allows more sessions. When your workspace seat
has its own windows, such as a self-serve Business plan, set
`paid_runs.<agent>.workspace_tasks` in your user config to run more tasks at
once, up to the tier's sessions; a paid run still runs alone. Raise
`paid_runs.usable_share` with it to use more of each window. An idle peer
pane runs no task, so it keeps no delegation waiting; its next send waits its
turn instead. A tier steps down at once and steps up only past its cut by
`balance.margin`.

`limits.max_live_sessions` still applies: it limits the resumable threads and
panes per lead and agent. When both limits apply, the lower limit wins.

When a slot is full:

- `duolog delegate` waits up to `limits.session_wait_seconds`, first come first
  served. When a slot frees, it checks the quota and the cap again. After the
  wait it tries the role's next candidate. When none has a slot, the task goes
  to the lead with a line such as
  `claude sessions 3 of 3 (tier small); waited 60 s`.
- `duolog peer open` is refused at once, since a pane stays open for long. The
  line names the open sessions. `duolog peer send` opens no session.
- Calibration cells wait for a slot without a time limit, and
  `duolog calibrate status` says the run is waiting for a session.

Only your user config may raise `max_total_sessions` or a tier above its
default, for example when your plan allows more parallel work than duolog has
measured yet. Every other layer, the shared `.duolog/config.yaml` and
`.duolog/config.local.yaml`, whether Git ignores the local file or not, may
only lower these keys. A value there above both the default and your user
config's value is ignored, and `duolog doctor` says so; the value from your
user config, or the default, applies. The same holds for
`paid_runs.<agent>.workspace_tasks`. Small, medium and large are separate
limits: raising one tier does not raise the next. This example in your user
config runs at most 4 sessions, and each agent at most 3:

```yaml
limits:
  max_total_sessions: 4
  sessions_by_tier: {medium: 3, large: 3}
```

`duolog quota` and `duolog doctor` show each agent's live sessions, its tier
and the window that decided it, and the total, such as
`sessions 3 of 10 in all`.

## How long a worker may run

duolog stops a delegate worker that runs past its run limit, so that a worker
that hangs does not keep its session slot. You set the limit; the lead
may ask for less for one delegation, never more.

| Key | Default | Meaning |
|---|---|---|
| `limits.worker_timeout_minutes` | `30` | Minutes each worker run may take, from 1 to 1440 (24 hours) |

The limit applies to every worker run of a delegation: the first run, a run
again after a login, and the fallback after a quota end. A delegation started
with MCP `wait: false` takes the same limit. So do calibration and judge
runs, which ask for no shorter limit.

The lead asks for a shorter limit in one of two ways:

| Where | Option | Example |
|---|---|---|
| CLI | `duolog delegate --worker-timeout` | `--worker-timeout 90m` or `2h` |
| MCP `delegate` tool | `worker_timeout_minutes` | `"worker_timeout_minutes": 90` |

A request above `limits.worker_timeout_minutes` is cut to it, and the result
line says so, such as
`worker timeout 180m cut to 60m (limits.worker_timeout_minutes)`. Without a
request, the config limit applies. MCP `timeout_minutes` is a different
value: it limits only how long the `delegate` call waits for the result, not
the worker.

A worker stopped at its limit fails with the error code `timeout`. Its line
names the limit and how to raise it. For longer work, raise the key in your
user config:

```yaml
limits:
  worker_timeout_minutes: 180
```

The shared `.duolog/config.yaml` may only lower the limit, since a longer run
spends more of your account. A higher value there is ignored, and
`duolog doctor` says so.

## How a worker borrows the lead's MCP server

A task names the MCP servers it relies on with `duolog delegate --needs
mcp:<name>`. By default, when the worker's agent lacks that server, duolog does
not start the worker. It tells the lead to do that part first
(`on_missing.mcp: lead_first`). With `bridge`, duolog instead hands the lead's
server to the worker for that one run:

```yaml
capabilities:
  on_missing: {mcp: bridge}
  mcp_tools: {tracker: [get_issue, search]}   # optional
```

Bridging is off by default because it gives the server's credentials to the
other vendor's agent. Turn it on only for servers you would also configure in
that agent yourself.

duolog's own MCP server, which install adds for Claude and Codex leads, is not
one to name: in a worker or a peer it lists no tools, and a Codex worker or
peer starts with it turned off.

A worker never installs a plugin. When Claude Code in a peer pane offers one,
such as its LSP plugin recommendation, duolog selects `No, not now` and never
`Yes, install`, `Never for this plugin` or `Disable all ...`, because those
change your own settings. With `on_missing.plugin: lead_first`, the default,
the lead gets one `note` on the bus per peer and plugin. It names the plugin,
its marketplace and what triggered the offer, with the command to install it
yourself, such as `claude plugin install gopls-lsp@claude-plugins-official`.
With any other value the offer is declined and the lead is not told. A
`rex.auto_answers` rule cannot answer these offers. An offer with no option
that declines for now goes to the lead as a question.

duolog reads the server from the lead's agent config and translates it:

| Lead | Where duolog reads it | Worker gets it as |
|---|---|---|
| Claude | `~/.claude.json` (user and local scope) and the project's `.mcp.json` | `-c mcp_servers.<name>.<field>=...` options of `codex exec` |
| Codex | `config.toml` in `CODEX_HOME`, and the project's `.codex/config.toml` when Codex trusts the folder | A temporary file for `--mcp-config` |

Only the servers the task names are bridged, never all of them. Claude's order
applies: local scope, then project, then user. A `.mcp.json` server counts only
after you approved it in Claude, and the project's own `.claude/settings.json`
and `settings.local.json` approve nothing until you trusted the folder. Codex
merges the project layer over the user layer, key by key.

Every env and header value of a bridged server moves into the worker's
environment under a new name, such as `DUOLOG_MCP_TRACKER_1`. The translated
config names the variable: `env_http_headers` for Codex and
`${DUOLOG_MCP_TRACKER_1}` for Claude. A value that the lead's config reads
from a variable, such as `${TRACKER_TOKEN}` or `bearer_token_env_var`, is read
from the environment of `duolog delegate`. The Claude file is written with
mode 0600 in the task folder and removed after the run. On Windows the mode
only sets the read-only flag, and the file keeps the access rules of the task
folder. A url and literal stdio args pass as written,
so a token inside a url path reaches the worker as it is. A Codex worker hides
the new variables from its shell commands with `shell_environment_policy`: as
`filters`, or added to the `exclude` list when the worker's policy uses the
older form, since Codex refuses both forms together.

A Claude worker's Bash tool can read the variables. Claude has two ways to
hide variables, and neither fits:

- `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1` removes variables whose name or value
  looks like a credential from Bash, hooks and stdio servers. In our check it
  also emptied those variables in the `${VAR}` headers of an HTTP server, so
  the server listed no tools. A name that does not look like a credential
  still expands, but Bash sees it too.
- `sandbox.credentials` removes variables from sandboxed Bash commands only.
  It needs Claude's sandbox, which also limits the network of every command,
  and a command that Claude retries outside the sandbox keeps them.

With the gate on, commands that print the environment, such as `env`,
`printenv` or `echo $VAR`, ask the lead. In `full` mode the gate allows what it
would ask, so do not bridge a server to a Claude worker in `full` mode unless
you accept that the worker can read its token.

A Codex stdio server gets only a short default environment, so its variables
pass under their own names with `env_vars`, and the worker's Codex gets them
too. So a server is not bridged when it sets a name the worker already has with
another value, a name the agents or the system read, such as
`OPENAI_BASE_URL`, `CODEX_HOME`, `PATH` or a `*_PROXY`, or a `DUOLOG_` name.
On Windows these names compare without case.

`mcp_tools` limits what a server offers, bridged or the worker's own, and the
same list allows those tools in the gate. Codex gets `enabled_tools`, so it
sees only those tools. Claude gets `--allowedTools mcp__<server>__<tool>`; it
still sees the other tools, and the gate asks the lead before each of them.
Without a list, the whole server is bridged, and every tool asks. See
[Permissions](permissions.md#how-a-workers-mcp-tool-calls-are-checked).

A Claude worker whose only MCP needs are bridged starts with those servers and
no others (`--strict-mcp-config`). When the task also needs one of the
worker's own servers, the bridged servers are added to its own. Then its
other stdio servers start with the bridged variables in their environment too.
A Codex worker always keeps its own servers, and the bridged ones are added. A
server of the same name in the worker's Codex config, even a disabled one,
stops the bridge, because the options would merge into it.

Some servers cannot be bridged. The task then goes to the lead, as with
`lead_first`, with one line that says why:

- A server that signs in with OAuth, such as Codex `auth`, `oauth` or `scopes`
  and Claude `oauth`. A remote server with no credentials in config counts as
  OAuth too, because a public server and an OAuth server look the same.
- A server whose headers come from a helper command.
- Claude connectors and plugin servers, which no config file lists.
- SSE and unknown transports. A Codex server with a `cwd` other than the
  project, because Claude cannot set one.
- A url with a query or user info, a url that reads a variable, and stdio args
  that read a variable, for a Codex worker. Codex takes these as text, so the
  value would be in argv.
- A variable that the lead's environment does not have.

`duolog caps` marks each server `bridgeable` or says why it is not, and
`duolog doctor` names the servers each agent can lend.

MCP bridging was observed in both directions with Codex 0.165.0 and Claude
Code 2.1.316; tokens appeared in no worker argument or `.duolog/` file.

## What happens when a worker cannot sign in

Before a worker starts, duolog checks two logins. A failed login would
otherwise end the run only after the lead waited for it.

| What | How duolog checks it, with no model call |
|---|---|
| The worker's agent | `codex login status` or `claude auth status --json` |
| An MCP server with a token in config | One MCP `initialize` request with the headers the worker gets. Only HTTP 401, 403 or an error that names the token count |
| An MCP server that signs in with OAuth | `codex mcp list --json` or `claude mcp get <name>` |

A passed check is kept for five minutes in `.duolog/cache/auth.json`, which
holds only the time. A stdio server is not checked, because it would have to
start. A server that checks its token only when a tool runs passes too; one
server in our check accepted `initialize` with a wrong token. The
request does not follow a redirect, which would take the headers to another
url. A `.mcp.json` server you did not approve, or one you turned off, gets no
check at all. The worker is
told to stop with `auth:mcp:<server>` in `needs` when a server refuses it, and
duolog reads a refused agent login from the worker's errors. Both get the same
treatment as a failed check. In our check, a Codex worker given a wrong token
this way stopped, and the lead got the line that names the config file.

`capabilities.on_auth_failure` decides what happens next:

| Value | What happens |
|---|---|
| `login_then_lead` | The default. duolog runs the agent's own login once: `codex login`, `claude auth login`, `codex mcp login <name>` or `claude mcp login <name>`. If it works, the worker starts. Otherwise the task goes to the lead |
| `lead` | The task goes to the lead at once, with the login command to show the person |
| `fail` | `duolog delegate` fails |

The login waits up to `login_timeout_seconds` (180 by default) for the person
to finish it in the browser. When it needs a terminal that duolog does not
have, the result line has `needs=auth:<agent>` or `needs=auth:mcp:<name>` and
the command for the person, such as `! codex mcp login tracker`.

When the person closes the login, or it times out or fails, the task goes to
the lead, as with `on_missing.mcp: lead_first`. The line names the agent or the
server and the reason, never the token. After a closed or failed login, duolog
does not ask for it again until the lead's session ends; after a timeout it
may, since the person can finish it from a terminal. Only a server the task
named with `--needs` gets a login. The login command is quoted for a shell. A
server with a token in config has nothing to log in to: the line names the
config entry that holds the token. duolog runs at most one login for each
delegation.

## What a Codex worker's sandbox blocks

A write role runs Codex in `workspace-write`. The cost study saw these limits
with `codex exec` (OBSERVED, Codex 0.165.0 on macOS):

| What fails | Why | What to do |
|---|---|---|
| Tests that use a local database or Redis | The sandbox blocks the network, even localhost | Give the role `network: true` in [`worker_modes`](#which-layers-may-change-worker-modes) in your user config. duolog sets `network_access` and `writable_roots` on every worker's command line, so `.codex/config.toml` does not change them for workers |
| `uv run` | Its cache lock is outside the project | duolog sets `UV_CACHE_DIR` for workers; see below |
| `npx` | Its cache in `~/.npm` is outside the project | Run `node_modules/.bin/<tool>` |
| `git status` with Git LFS | LFS writes to `.git/lfs/tmp` | Name the check in the task instead |

Put the working forms in `.duolog/brief.md`, so that every worker uses them.

## How learning mode chooses a target for each kind of work

Learning mode gives each delegation a task class, and the class picks the
target from a ladder of agent, model and effort entries. It is off by default,
and with it off nothing changes. See [Learning mode](learning.md) for the task
workflow and journal. The `learning` keys and their defaults:

| Key | Default | What it does |
|---|---|---|
| `enabled` | `false` | Turns learning mode on |
| `threshold` | `2.5` | Cost-first: the cheapest entry whose quality minus the margin reaches this |
| `quality_margin` | `0.25` | Quality-first: a cheaper entry this close to the best one wins |
| `prior_runs` | `2` | How many judged runs a prior quality is worth |
| `uncertainty` | `0.5` | The margin is this divided by the square root of prior runs plus judged weight |
| `profile_below_runs` | `3` | Task finish offers to profile an entry with less judged weight |
| `judges` | opus, then sol, both `high` | The first judge whose agent neither side used |
| `classify` | twelve rules | Ordered rules from task features to a class; the first match wins |
| `classes` | ten classes | Roles, ladders, priors and the judge rubric of each class |

A layer replaces `classify` as a whole list, as YAML lists do, so a project
that adds one rule restates the others. `classes` merge per class and field, so
a project can add a class or change one ladder and keep the rest.

## How calibration limits its spend

The `calibration` section caps what a calibration run may spend and which
past commits it uses as tasks. Calibration runs only when you ask the lead for
it; see [Calibration](calibration.md). The order it proposes routes tasks only
while `learning.enabled` is `true`. The keys and their defaults:

| Key | Default | What it does |
|---|---|---|
| `max_weekly_share` | `0.10` | Estimated weekly spend allowance per agent for the whole calibration. Admission checks it before each call; actual spend can exceed it |
| `max_window_share` | `0.5` | Estimated five-hour spend allowance before the run pauses until the window resets; at most `0.5`. Actual spend can exceed it |
| `cell_max_minutes` | `45` | Time cap for one cell and for one run of its checks; a task estimated above it is left out |
| `cell_max_tokens` | `1500000` | The highest token estimate a task may have to be admitted. The runners report usage when a worker ends, so a cell whose reported usage is above it is `failed_limit` with reason `token cap` and no checks: it records its usage, gives no result, and the run goes on |
| `cell_max_turns` | `100` | Turn cap for one cell: `--max-turns` for a Claude worker, advice in the brief for Codex, which has no such option |
| `history_days` | `90` | Days of history mined first, widened when a class has fewer than 3 tasks |
| `filter.min_files`, `filter.max_files` | `1`, `20` | Changed files of a mined commit, without generated and vendored files |
| `filter.min_lines`, `filter.max_lines` | `10`, `400` | Changed lines of a mined commit |
| `filter.large_max_files`, `filter.large_max_lines` | `40`, `1500` | Limits of a larger stratum, used only when the project's work is large |

For cap layers, reserves and overrun limits, see
[Calibration](calibration.md#what-calibration-costs-and-how-it-limits-spend).

## Which layers may change worker modes

`worker_modes` sets the native mode a `duolog delegate` worker starts in.
Without it, workers get duolog's default flags: Claude `acceptEdits`, or
`auto` when the lead allows it (a lead at `full`, or a Claude lead in `auto`),
Codex `workspace-write` at most. Peers ignore the section and start with the
same default, without network or extra writable roots.

Go and uv need no writable root. Codex's `workspace-write` cannot write their
default caches, so duolog starts every Codex `workspace-write` worker and peer
with `GOCACHE`, `GOLANGCI_LINT_CACHE` and `UV_CACHE_DIR` set to folders under
the temp folder (`duolog-go-cache/go-build`, `duolog-go-cache/golangci-lint`
and `duolog-go-cache/uv`), which that sandbox already lets it write. A first
`uv run` there downloads the packages again. Worktrees share them. A value you
pass on through `env_passthrough` stays. duolog also sets them in Codex's
`shell_environment_policy.set`, so a policy that clears the environment does
not drop them.

```yaml
worker_modes:
  roles:
    implement:
      claude: acceptEdits
      codex: workspace-write
      network: true
      writable_roots: ["~/.cache/pip"]
    debug_hard: {claude: auto}
  families:
    luna: {codex: read-only}
    haiku: {claude: acceptEdits}
```

An entry has these keys:

| Key | Meaning |
|---|---|
| `claude` | `plan`, `default`, `acceptEdits`, `auto` or `bypassPermissions`. `plan` gives the worker level `plan`: it starts in Claude's `default` mode, and the gate keeps it read-only |
| `codex` | `read-only` or `workspace-write` |
| `network` | Role entries only. Asks Codex to let the worker's commands reach the network. Default: `false` |
| `writable_roots` | Role entries only. Absolute or `~/` folders Codex commands may write besides the project. Default: none |

duolog passes `network` and `writable_roots` to Codex as
`-c sandbox_workspace_write.network_access` and
`-c sandbox_workspace_write.writable_roots`. It passes both on every
`workspace-write` worker, `false` and `[]` when no entry allows more, so
Codex's own config files cannot widen a worker. Whether `codex exec` honours
these keys is NOT VERIFIED; the worker mode study measures it.

An unknown name is a load error. So is `danger-full-access`: a Codex worker
stays on `workspace-write` or `read-only`, and `network` and `writable_roots`
are the only way to loosen it. They need a role with a `workspace-write`
sandbox and `codex` unset or `workspace-write`. With `codex` unset they ask
for `workspace-write`, and they apply when the lead is in `edits` or `full`.

duolog refuses a root that is a file, a volume root, the home folder or a
parent of it, or a folder that holds or lies in credentials, agent and
duolog settings, or programs the lead runs: `~/.ssh`, `~/.aws`, `~/.gnupg`,
`~/.config/gh`, `~/.config/git`, `~/.docker`, `~/.kube`, the keychains and
keyrings, `~/Library/LaunchAgents`, `~/.claude`, `~/.codex`, and on
Windows the Credential Manager, Vault and DPAPI folders under `%APPDATA%`
and `%LOCALAPPDATA%`. It compares the folders after it resolves symlinks and
the macOS `/System/Volumes/Data` firmlinks, and without case where the
volume ignores case. `delegate` checks the roots
again before each run. Then it also refuses the folders on the worker PATH
that hold `duolog`, `claude` or `codex`, and duolog's state.

Role/family resolution, the lead ceiling, `DUOLOG_MODE` and required gate
preflight are described in
[Permissions](permissions.md#how-a-workers-native-mode-is-chosen).

Only user config can raise modes or enable network or extra roots. Project
and local layers may only lower existing entries or add entries at or below
`acceptEdits`/`workspace-write`, with no network or extra roots. Each layer
keeps earlier reductions. Changing a role in a project layer drops its
above-default mode and extras.

Family limits use the user's model families and role routes, including
mapped counterparts, so learning, model changes, version pins and `--use`
cannot escape them. `doctor` reports ignored values and effective entries;
`route` reports the role's result.

## Which layers may change telemetry

Only the default and your user config set telemetry; a project layer may
set only `enabled: false`. See [Telemetry](telemetry.md).

## Related pages

- [Getting started](getting-started.md): install and first task
- [Permissions](permissions.md): policy rules and modes
- [Learning mode](learning.md): task classes, the journal and learned orders
- [Calibration](calibration.md): a starting order from past work, on request
- [Telemetry](telemetry.md): the local history and how to turn it off
- [Practices and models](research/2026-10-30-practices-and-models.md): the
  evidence behind the defaults
- [Cost study](research/2026-11-01-cost-study.md): what duolog cost against
  one agent, the routing and gate measurements
- [Compact window study](research/2026-11-11-compact-window-study.md): why
  the ladder starts at 300k tokens
