# DeepSeek Harness filesystem integration

Implemented on `feat/deepseek-harness-sessions`, based on GitHub main
`d9b2e435609d784220740a6c15e2ae22bd79a170` (2026-10-10).

## Discovery and search

Vibecockpit registers the `dsh` provider when `~/.dsh/sessions` exists.
`DSH_HOME` overrides the Harness home, for example a read-only mounted copy:

```sh
DSH_HOME=/mnt/harness-home ./vibecockpit --list --json
DSH_HOME=/mnt/harness-home ./vibecockpit memory reindex
./vibecockpit memory search 'hypervisor'
```

`DSH_HOME` must point to the directory containing `sessions`, not `sessions`
itself. Set it in the environment of the web/MCP process too. With MCP enabled
in Vibecockpit's configuration, `list_sessions` and `search_memory` accept
`provider: "dsh"`; `get_session_context` reads the sanitized indexed messages.
The web dashboard includes the same provider and transcript search.

The adapter reads authoritative native v4 logs at
`sessions/<workspace-bucket>/session-*/session.v4.jsonl.zstd` or `.jsonl`.
It supports standard concatenated checksummed Zstandard frames without external
executables. It chooses the highest numeric canonical generation; an unsupported
future generation is skipped rather than falling back to stale history.
Projection caches, profiles, credentials, attachments, and migration temporary
files are not read. Symlinks are skipped during discovery.

Metadata uses the original workspace from the header, native title/model,
creation time, transcript modification time, visible-message count, and recorded
usage. Cached input categories are kept separate; reasoning tokens are reported
without adding them twice to output. Local GGUF artifact identifiers have zero
estimated API token charges; hardware, hosting, and electricity are outside that
estimate. Other models retain Vibecockpit's existing estimated pricing behavior.

The searchable view includes original human prompts and assistant text. It
excludes tool output, hidden reasoning, injected context, compaction replacements,
and inherited seed history, preventing duplicate conversations. It is a history
view, not a reconstruction of the model's current context. Known credentials are
redacted in metadata and indexed text using the existing sanitizer. The secret
scanner separately examines all original decoded records, including tool output,
and returns redacted findings. Native logs themselves remain unchanged.

## Operations and limits

The integration is read-only. It never deletes, rewrites, recovers, or truncates
Harness files. Dashboard native-delete and model-override actions are hidden;
provider deletion requests return an unsupported-operation error. Removing a
session from Vibecockpit's memory index does not delete its Harness log.

“Open DSH” starts the installed CLI with `--profile web`; choose the session in
Harness's web selector. Harness currently exposes no direct web-session resume
flag. Vibecockpit uses `dsh` on PATH, or a verified existing npm-cache installation;
it never downloads or installs Harness implicitly. “Open DSH” starts a new web
process; if Harness already occupies its configured port, use the existing
Harness URL instead. A `provider_paths.dsh`
override in Vibecockpit's configuration can select an explicit executable.

Persistent lockfile existence is not evidence of a running session, so this
adapter does not claim an active-session status. Dashboard refresh detects
nested transcript additions, deletions, and appends after its existing ten-second
cache throttle, without decoding files merely to detect changes.

Each read snapshots the source size, validates the v4 header and contiguous event
sequence, and preserves complete records preceding an incomplete append tail.
Invalid checksums or complete malformed records cause that session to be skipped.
Bounds: 64 MiB compressed / 128 MiB plaintext or expanded source, 8 MiB per record,
100,000 events. The memory index retains at most 5,000 messages and 64 KiB per
message. Larger unsupported logs are skipped; this is not unlimited archival
coverage. A mounted home supplies discovery/search only; copying sessions does
not migrate the Harness runtime or grant access to remote model endpoints.

## Verification, 2026-10-10

- `make check`: Go lint, frontend lint, and all Go race tests passed. Frontend
  lint retains one existing warning in `Memory.svelte` about `{@html}`.
- Frontend production build and Go candidate build passed.
- Synthetic tests cover raw/compressed discovery through FTS search and context,
  redaction, hidden-content exclusions, corrupt and incomplete logs, unsupported
  versions, seed boundaries, usage accounting, read-only behavior, and nested
  cache refresh.
- Isolated live index read four actual local DSH sessions and 26 chat messages:
  four indexed, zero errors. MCP discovery returned four sessions; a search
  returned a DSH hit, and context returned two messages. Source files were not
  modified. Counts describe that snapshot and will change with future activity.

Candidate executable: `/tmp/vibecockpit-dsh` (temporary). The installed
Vibecockpit binary and existing MCP process were not replaced. Restart MCP with
an updated build to expose this provider there. Preserve locally recovered
unmerged feature work when deciding which build to install.

## Preserved Git work

Before fetching, all existing refs were saved to
`.git/before-dsh-20261010.bundle`. Fetch was performed without pruning.
Two preserved remote-tracking tips were absent from GitHub and not merged into
current main (177 unmerged harness commits and one agent-polish commit at this
observation). Local recovery branches now retain them:

| Local recovery branch | Commit | Original missing branch |
| --- | --- | --- |
| `recovery/agent-polish-20261010` | `e29db4de81d1480c9d1a698d3331de117497ef56` | `feat/agent-polish` |
| `recovery/harness-20261010` | `d24a8565d13d3bef34338c491de61d62f7cb7ff7` | `feat/harness` |

This preserves the available commits; it does not establish who deleted branches
or recover unknown work that never reached this clone. Neither recovery branch
was merged into the DSH feature. Review those branches separately before
merging or installing their features.

On 2026-10-10, Nils requested remote restoration. Both original GitHub branches
were recreated in an atomic push without force: `feat/harness` at `d24a856` and
`feat/agent-polish` at `e29db4d`. `git ls-remote --heads` verified both full commit
IDs match the preserved tips. The local recovery branches and bundle remain.
