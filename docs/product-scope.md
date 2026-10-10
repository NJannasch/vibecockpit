# Back to the roots: session discovery and continuity

Accepted scope, 2026-10-10: Vibecockpit discovers AI work across tools, retrieves
prior context, shows adoption and usage, and opens the original tool to continue.
Its web UI, terminal UI, CLI, and MCP provide views of the same local evidence.
The discovery scope is AI sessions, transcripts, project references, instructions,
skills, tool configuration, and inventory; this is not an arbitrary full-filesystem
index or an execution harness.

Delivery milestone, 2026-10-10: Nils accepted the focused scope and frontend
cleanup as sufficient for now. Further search and navigation refinements remain
proposals for later work.

## Removed capabilities

- Headless agent spawning, retry loops, dispatch, worktrees, and merge controls.
- Scheduled jobs, cron execution, and agent completion notifications.
- Task boards and task workflow controls.
- Built-in agent chat and generated-file browsing for that chat.
- Model override controls when resuming or starting native sessions.
- Subscription plans, savings advice, and subscription recommendations.

The corresponding REST routes and task/job MCP tools are removed, not hidden.
Calls to removed REST endpoints return JSON 404. Unknown MCP tools are rejected.
The old `board` and `run` CLI commands fail explicitly without opening the TUI.
Requests that supply the removed `model` launch/new field return 400 before
starting a process or creating a project directory.

Existing saved boards, jobs, chat histories, agent logs, and worktrees are left
on disk. This change does not stop pre-existing agents or alter installed binaries.
Legacy execution configuration is ignored; saving current settings writes only
supported settings. Restored historical branches remain available separately.

## Retained capabilities

- Session discovery, fuzzy filtering, native open/resume/new, and native deletion
  where the source tool supports it. DeepSeek Harness remains read-only.
- Cross-tool transcript memory search, context windows, export/import, and MCP.
- Inventory of tools, models, configuration, instructions, skills, and memories.
- Remote sources, secret scanning/redaction, authentication, and MCP audit logs.
- Adoption timeline, usage dashboards, token/message metrics, project breakdowns,
  and estimated API-equivalent costs.

Usage is now at `/usage`; `/costs` still opens it. Links to removed feature pages
fall back to Dashboard. The Usage page includes an Adoption timeline tab.

## Activity evidence

The heatmap covers the last 365 local calendar days, with a tool filter and daily
tool counts accessible by hover, focus, or touch. It defaults to session count.
Each session is assigned to its latest known activity date; resumed sessions move
between date buckets. This is a snapshot, not a complete historical daily event
ledger. Message/token/cost session totals are attributed to the same date.
Future dates and missing or invalid dates do not count as activity.

Adoption dates mean first use visible in retained session history. Configuration
and memory file events reflect modification time; they do not prove creation time.
Cost values use bundled API rates and are estimates, not invoices or subscription
charges.

## DeepSeek Harness integration

Keep the native filesystem adapter and connect DeepSeek to Vibecockpit's MCP
server. `search_sessions` finds relevant prior work, `search_memory` searches
transcripts across tools, `get_session_context` retrieves evidence around a match,
and `get_inventory` exposes available context resources. DeepSeek chooses what
context it needs and owns its execution loop; Vibecockpit does not dispatch it.

## Validation and delivery

Work is isolated on `refactor/focus-session-continuity`. Required validation is
`make check`, a production frontend/binary build, heatmap date/filter tests, and
browser checks of retained navigation, usage, adoption, and removed routes.
Build and run a separate candidate before replacing an installed instance.

Verified locally on 2026-10-10:

- `make check`: Go lint, frontend lint, race tests, and four calendar tests in
  Berlin, UTC, and Los Angeles passed. One pre-existing Memory HTML warning remains.
- Production frontend and Go binary builds passed. Clean frontend builds remove
  obsolete hashed bundles; the embedded static placeholder remains present.
- Chromium desktop (1440px) and mobile (390px) checks passed: 365 heatmap days,
  tool filtering, focus/touch tooltips, adoption, retained navigation, and legacy
  routes. No browser errors or calls to removed APIs; mobile uses the full width.
- The isolated candidate discovered four actual local DeepSeek Harness sessions;
  MCP advertised ten retained tools and returned indexed session context.
- Removed CLI commands rejected, removed HTTP endpoints returned JSON 404, and
  legacy saved-data canaries remained untouched.

DeepSeek approval is controlled by its configured tool policies, not by
Vibecockpit's discovery adapter. The official MCP bridge registers tools into the
normal tool runtime; callers can enforce allow/deny/ask rules through that
pipeline. No installed Harness configuration or approval policy was changed.
See the [official policy contract](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/core/tools/README.md).

## Frontend cleanup follow-up, 2026-10-10

Removed the duplicated hardcoded API pricing-reference tables, their toggle and
styles, and six components unreachable from the frontend entry point: Header,
Modal, NewProject, Onboarding, Settings, and Toast. Their active inline flows
remain in App.svelte. Backend token pricing still supplies estimated costs;
usage metrics, the tool activity heatmap, adoption, settings, onboarding, native
new sessions, toast notifications, and confirmation dialogs retain their current behavior.

Validation: production frontend build and `make check` passed. The existing
Memory.svelte HTML lint warning remains. Desktop and mobile browser checks
confirmed the pricing tables are absent and estimated costs, the 365-day
heatmap, adoption timeline, settings, and new-project dialog remain available
without browser errors.
