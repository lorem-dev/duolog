# How sessions talk on the bus

The bus carries short messages; artifacts hold the larger content they
reference.

## What a message looks like

Each message is one JSON line in `.duolog/bus.ndjson`:

```json
{"n":1,"t":"2026-10-31T07:16:52Z","from":"claude/lead.abc123","to":"codex/review","k":"note","s":"hello"}
```

| Field | Meaning |
|---|---|
| `n` | The message number |
| `t` | The time |
| `from`, `to` | Addresses, such as `claude/lead.abc123` |
| `k` | The kind, such as `note`, `answer` or `status` |
| `th` | The thread, if any |
| `ref` | An artifact reference, if any |
| `s` | The summary |
| `w` | For a gate ask, how many seconds its asker waits for the reply |
| `p` | For a gate ask, `true` means only the person may allow or deny it |

Gate asks expire after `w` seconds; older asks without `w` use 150 seconds.
Expiry denies the asker and sends the lead a `status` whose `ref` is the ask
number.

Lines are limited to 512 bytes and summaries to 200 bytes. Longer summaries
are refused with a hint to use `duolog put`.

The lead's address is `<agent>/lead.<6 characters of the session id>`. The
kinds `allow` and `deny` belong to duolog. `duolog send` refuses them, and a
worker cannot send as a lead.

Claude lists every local session to every other session, so duolog starts each
Claude worker and peer with a name: `duolog-worker-<role>` or
`duolog-peer-<role>`, then `(lead: <name>)`. The name is the lead's display name
from Claude's own session record. When duolog cannot read it, the name ends with
`(lead: <6 characters of the lead id>)`. A worker's instruction also tells it to
hand a message from another session to its lead in `needs`. `duolog send` does
the same for a message to a worker or peer: unless the sender is that worker's
own lead, the message goes to the lead, and its summary says whom it was meant
for and who sent it. When an `agent/role` address names workers of more than
one lead, `duolog send` fails and sends nothing; address the worker by its id.

## How to send and read messages

```bash
duolog send "review is ready" --from codex/review --to claude/lead.abc123 --kind answer --ref a/98ea6e4f216f
duolog inbox --reader claude/lead.abc123
```

`inbox` prints only new messages for that reader and remembers where it
stopped. A lead's hooks do this for you. Without `--reader`, the lead that
runs the command is the reader.

## How artifacts keep messages short

Put large content in a file and send its reference.

| Command | Result |
|---|---|
| `duolog put <path>` | Saves an immutable copy. Prints `a/<12 hex>` |
| `duolog ref <path[:start-end]>` | Prints `path@<8 hex>:start-end`. The hash is the Git blob hash |
| `duolog read <ref>` | Prints the content. Warns if a repository file changed |

Content hashes make `a/` snapshots immutable. `read` warns when a repository
reference is stale. Paths outside the project or containing symlinks are
refused.

## When the hooks show a message

A hook with no new message prints nothing and costs no tokens. When there is
mail, the hook adds one short line per message to the lead's context, not the
JSON from the bus:

```text
ask 15287 peer-x: exec go test ./...; duolog allow 15287 or duolog deny 15287, 95s left
ask 15288 peer-x: exec cat ../x (person); the person runs duolog allow 15288 or duolog deny 15288 in a separate terminal, 110s left
status peer-x: pane closed
notice duolog/plugin: plugin offered
```

An ask line carries its number, the peer, the command cut to 80 characters,
how to answer it, and the seconds before its asker is denied. `(person)` marks
an ask only the person may answer. An ask that was answered or has expired
before the hook runs is not shown. Every other ask is shown, and each later
prompt hook shows it again until it is answered or expires; the `Stop` hook
does not repeat a person-only ask. The hook keeps open asks
with the held messages, so `duolog inbox` prints them too, and after that the
hooks stop showing them. When more than 5 other messages arrive at once, the
hook shows the newest 3 of them and one line, `and N more: duolog inbox`. That
count leaves out the open asks. Each later hook
prints that line again while those messages wait. The bus keeps every message,
and the ones the hook did not show are what `duolog inbox` prints next, as the
full JSON lines. At session start the lead also gets a short roster line with
its roles.

Claude Code can wake an idle session with a hook that has `asyncRewake`. This
was OBSERVED, not VERIFIED. The hook starts with the session and watches for one
minute, so a later message waits for the next prompt or for `duolog peer wait`,
which also reports a question. A worker's question to an idle lead that is doing
neither is denied after its wait. The Codex lead has no wake hook. A Codex lead
sees mail on its next prompt.

Keep a background `duolog peer wait <id>` with a completion notification for
each busy peer. After relaying gate ask N, use `--after-ask N` to keep waiting
through its answer or expiry. Claude's `Stop` hook reminds a lead that has no
live wait for a busy peer. It also delivers mail that arrived before Stop and
repeats the open asks the lead may answer. It does not repeat an open
person-only ask: the lead cannot answer it. A `Stop` that reads a new one
from the inbox blocks once, with a line that tells the person to answer it in
a separate terminal. An ask that a subagent's hook read first, or that
arrives during a repeated `Stop`, waits for the next prompt hook, which keeps
showing it until it is answered or expires.

## What remains unverified

- A whole-file reference cost more than the same content in our saved
  measurements. A 16-line range cost less, but the tasks differed. The
  threshold between them is NOT VERIFIED.
- `codex queue` printed `Queued` and exit code 0 for a closed session. Exit
  code 0 does not prove delivery.

## Related pages

- [Budgets](budgets.md): the size and token targets
- [Rex](rex.md): live sessions that use the bus
- [Live verification](research/2026-10-30-live-verification.md): the
  measurements
