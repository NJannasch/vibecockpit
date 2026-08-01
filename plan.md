# Vibecockpit Maintainability and UI Flow Plan

## Goal

Keep Vibecockpit understandable as it grows from a session browser into a local
agent control plane. Preserve the existing domain packages and improve the
composition layer incrementally. This is not a rewrite.

The target product flow is:

```text
task -> agent run -> session -> tool call -> resource/finding -> cost -> outcome
```

Every important entity should be linkable, and users should be able to move
through this flow without losing filters or investigation context.

## Current Assessment

The Go domain packages for providers, behavior, memory, scheduler, boards, and
harness have useful boundaries and tests. Complexity is concentrated in:

- `frontend/src/App.svelte`: routing, global state, session UI, settings,
  modals, polling, and application lifecycle.
- `internal/web/server.go`: service construction, lifecycle, route
  registration, and handlers for several domains.
- Large feature components such as `BoardView.svelte`,
  `CostsDashboard.svelte`, and `HarnessView.svelte`.
- Frontend navigation and handler contracts, which currently have little
  automated coverage.

Refactor by responsibility and user workflow, not by arbitrary file size.

## Phase 0: Correctness and Lifecycle

- [x] Add `memory` to the valid frontend routes so `/memory` survives reload
  and direct navigation.
- [x] Route every page transition through one navigation function. Remove direct
  `page = ...` mutations such as provider filtering and provider-path errors.
- [x] Start Scheduler polling on mount and clear it on destroy.
- [x] Consolidate first-run and returning-user initialization so completing the
  onboarding wizard also starts notification polling and all required services.
- [x] Change behavior reindexing to poll `/api/behavior/status` until completion
  instead of assuming it finishes after 250 ms.
- [x] Prevent duplicate intervals and overlapping requests across Dashboard,
  Agents, Planner, Harness, Scheduler, and global session refresh.

Acceptance criteria:

- Every sidebar URL reloads to the same page.
- Browser back and forward remain synchronized with the visible page.
- Repeatedly entering and leaving a page creates at most one active poller.
- Reindex progress and completion shown in the UI match backend state.

## Phase 1: Frontend Composition

- [ ] Reduce `App.svelte` to the application shell: sidebar, route outlet,
  global modal host, toast host, theme, and startup lifecycle.
- [x] Extract `SessionsPage.svelte`, including search, grouping, tree/list
  display, resume, model selection, and deletion.
- [x] Extract `SettingsPage.svelte`, including General, Agent, and MCP tabs.
- [x] Extract reusable `Sidebar.svelte` and `PageHeader.svelte` components.
- [x] Introduce a small route module/store. A full routing dependency is optional;
  path parsing and history behavior must have one owner.
- [x] Split `lib/api.js` by domain: sessions, behavior, memory, harness, boards,
  agents, chat, scheduler, inventory, and configuration.
- [ ] Use one request helper for JSON decoding, error messages, cancellation, and
  unavailable-feature responses.
- [x] Introduce a shared polling helper with cancellation, visibility awareness,
  request deduplication, and explicit refresh support.

Suggested frontend shape:

```text
frontend/src/
  App.svelte
  routes.js
  pages/
    SessionsPage.svelte
    SettingsPage.svelte
    BehaviorPage.svelte
  components/
    Sidebar.svelte
    PageHeader.svelte
  lib/api/
    client.js
    sessions.js
    behavior.js
    harness.js
```

## Phase 2: Routable Investigation Flow

- [x] Support entity routes and query-backed filters:

```text
/behavior/activity?provider=codex&q=github.com&range=7d
/behavior/traces/{provider}/{session}
/agents/{task}
/planner/{board}
/sessions?provider=claude&project=example
/settings/mcp
```

- [x] Link a session to its transcript/memory results, behavior trace, and cost.
- [x] Link a finding to the exact trace event and preserve the originating filter.
- [x] Link an agent run to its board task, scheduled job, session, trace, and diff.
- [x] Make heatmap cells open a filtered trace list for that time/category bucket.
- [x] Make domain and sensitive-path facets open all related sessions/findings. Behavior Activity now shows matching findings inline, links each finding to its trace, and offers an explicit Sessions handoff.
- [x] Preserve selected tabs, filters, and entities across navigation and reload.

## Phase 3: Embedded Terminal Workspace

Add an in-browser terminal workspace for resuming local and SSH-discovered
sessions without requiring a desktop terminal on the machine running the
browser. This complements the existing external-terminal launch path; it does
not replace it.

- [x] Add a `Terminal` route with persistent tabs; each tab owns one independently
  running terminal session.
- [x] Offer `Open in web terminal` and `Open in external terminal` from
  Sessions, Memory, Agents, and behavior traces.
- [x] Start local sessions from the provider's existing `ResumeCommand`, with
  the recorded working directory, model override, and sanitized environment.
- [x] Start remote sessions through the configured SSH source, then run the
  provider-specific resume command in the recorded remote working directory.
- [x] Use a real PTY on the execution host and stream input/output over an
  authenticated WebSocket. Support resize, UTF-8, colors, alternate-screen mode,
  and clean exit status.
- [x] Use a proven browser terminal such as xterm.js.
- [x] Keep processes in a server-owned registry independent of the visible page.
  Switching tabs or navigating elsewhere must not stop them.
- [x] Allow tabs to be renamed, reordered, closed, and restored from a list of
  active terminals. Show provider, host, project, state, and unread activity.
- [x] Keep a bounded output ring buffer for browser reconnection after refresh.
- [ ] Define detach, terminate, reconnect, idle timeout, server restart, and
  orphan-cleanup behavior explicitly.
- [x] Support multiple simultaneous local and remote sessions with configurable
  per-user and global limits.
- [x] Audit terminal ID, session ID, provider, host, start/end time, initiator,
  and exit status. Do not persist keystrokes or raw output by default.

Security requirements:

- Enable the feature only on loopback by default. Non-loopback access requires
  the existing bearer token and secure WebSockets behind TLS.
- Validate `Origin`, authorize create/attach/input/resize/close operations, and
  use unguessable terminal IDs.
- Construct commands from provider APIs and structured arguments. Never accept
  an arbitrary shell command through the resume endpoint.
- Resolve sessions and remote sources server-side. The browser must not supply a
  trusted executable, working directory, SSH destination, or identity file.
- Reuse SSH host-key verification and configured authentication. Never expose
  private keys, agent credentials, or environment variables to the browser.
- Make large or multiline paste explicit and display the remote host prominently.

Acceptance criteria:

- At least three local/remote terminals can run concurrently in separate tabs.
- Tabs remain connected while navigating between Vibecockpit pages.
- Refresh can reattach to live PTYs and restore bounded recent output.
- Closing a tab explicitly offers detach or terminate.
- A modified request cannot execute a different binary, directory, provider, or
  SSH host.

## Phase 4: Navigation and Information Architecture

- [x] Group the flat sidebar into product areas:
  - Operate: Planner, Agents, Harness, Scheduler, Chat
  - Observe: Sessions, Behavior, Costs
  - Knowledge: Memory, Inventory
  - System: Settings
- [ ] Keep Dashboard focused on current work, recent findings, cost movement, and
  actions requiring attention.
- [ ] Use consistent vocabulary for task, run, session, trace, and tool call.
- [x] Make provider coverage and index state visible where data may be partial.

## Phase 5: Backend Composition and Lifecycle

- [ ] Keep `internal/web/server.go` limited to server construction and lifecycle.
- [x] Move route registration into `routes.go` and group handlers by feature:
  `sessions.go`, `boards.go`, `agents.go`, `chat.go`, and `scheduler.go`.
- [x] Create a testable `NewServer` that returns an `http.Handler` without
  starting background services or binding a port.
- [x] Add an explicit `Close`/shutdown path for the scheduler, dispatcher,
  GitHub sync, indexes, database handles, and background work.
- [x] Replace unbounded `context.Background()` jobs with a server-owned context.
- [x] Preserve existing domain packages; do not move domain behavior into HTTP
  handlers.

## Phase 6: Behavior Query Performance

- [ ] Measure activity endpoint latency and database size at 10k, 100k, and 1M
  tool calls before changing storage.
- [ ] Store provider, category, timestamp, sensitivity, and agent identity as
  indexed columns rather than filtering only from `event_json`.
- [ ] Normalize paths and domains into resource tables if measurements show that
  JSON decoding or fuzzy filtering is the bottleneck.
- [x] Push time and provider predicates into SQL. Category remains JSON-derived until
  indexed category storage is introduced.
- [ ] Consider materialized hourly/daily buckets only after indexed raw queries
  are insufficient.
- [x] Keep raw event JSON as the lossless source for trace reconstruction.

## Phase 7: Verification

- [x] Add frontend unit tests for route parsing, query serialization, search, and
  polling cleanup.
- [ ] Add Playwright smoke tests for every sidebar route, reload, back/forward,
  entity deep links, mobile layout, and onboarding completion.
- [ ] Add `httptest` contract tests for each web feature, including unavailable
  services, invalid parameters, and background-job status.
- [ ] Retain provider fixtures and behavior-model tests for Claude, Codex, and Kimi.
- [ ] Require `go test ./...`, `go vet ./...`, frontend lint/build, and the
  Playwright smoke suite before merging structural changes.

## Delivery Order

1. Correct routing, lifecycle, and reindex status defects.
2. Add smoke tests that lock down current user-visible behavior.
3. Extract Sessions and Settings from `App.svelte`.
4. Introduce entity routes and cross-feature links.
5. Implement the local PTY terminal workspace, then add SSH-backed terminals.
6. Split web server composition and add graceful shutdown.
7. Benchmark behavior queries, then optimize storage only where measurements
   demonstrate a need.
8. Reorganize sidebar groups after deep links and cross-feature flows work.

Each phase should be independently reviewable and committed without mixing
behavior changes with broad visual restyling.

## Collaboration Layer: Channels, Threads, and Agent Work

The existing Chat surface should evolve into a local-first collaboration layer that

fuses Harness and Sessions without replacing either one. Chat is the coordination
record; the harness remains the execution plane and the session/behavior indexes
remain the evidence plane.

Implementation note: the durable local collaboration core, live Slack-like UI,
open/private channels with discover/join and explicit message/reaction/schedule/webhook/finding watcher activation/replies, typed context picker, resolved backlinks, approvals, retry-safe resume handoffs, retries, provider
profiles, cross-surface Chat handoffs, and mobile channel drawer are now shipped
on `feat/harness`. The unchecked items below are not placeholders for that work;
they identify the remaining gaps: provider-native mid-tool resumability/billing, causality graph aggregation, and broad automated UI/load verification. Initial
external-input and sensitive-output influence findings are now shipped with evidence and
correlation wording.

- [x] Model a workspace conversation as channels, threads, direct messages, and
  group DMs. Keep channel membership as the authorization boundary, with explicit
  open/private/DM visibility and no implicit cross-project access.
- [x] Store messages as durable events with author identity, timestamps, replies,
  reactions, attachments, and delivery state. Index the same event stream for
  full-text search alongside transcripts, findings, runs, and artifacts.
- [x] Add typed context flags to messages and threads instead of relying on copied
  prose. A flag may reference a project/path, session, trace event, finding,
  board task, scheduled job, agent run, terminal, domain, or sensitive resource.
  Flags are immutable references with a human-readable snapshot for safe display.
- [x] Provide compose-time context chips and a side panel that can attach or
  remove references. Selecting a flag opens the existing deep link; selecting an
  entity elsewhere offers “discuss in channel” with the reference attached.
- [x] Treat agents as channel members with explicit capabilities. A mention or
  message trigger creates a proposed harness action, never an implicit shell
  command. Show the proposed tool, provider, model, project, context flags,
  permissions, cost cap, and expected artifacts before execution.
- [x] Require approval for write, network, GitHub CLI, secret-sensitive, or
  destructive actions. Read-only investigation can run automatically when the
  channel policy permits it; every action links back to the originating message,
  thread, agent run, trace, and audit record.
- [x] Project resolved context links into durable artifact cards in the agent reply thread; the cards expose local routes for sessions, terminals, findings, tasks, and runs.
- [x] Stream redacted provider progress lines and durable turn activity into the thread; completed turns add redacted provider-native tool-call artifacts linked to Behavior traces, and running turns now project redacted tool-call replies into the originating thread; completed turns also attach provider token-count and estimated-cost evidence, persist observed token snapshots on the durable turn, and link matching Behavior findings when available. Provider-native retry continuation is shipped for Claude, Codex, Kimi, Gemini, and Agy; mid-tool approval continuation, diffs, and true usage-based billing remain pending. Failed/interrupted turns retain retry and monitor actions.
- [ ] Start with local persistence and existing HTTP/WebSocket contracts. Defer
  Nostr-compatible signing, multi-community tenancy, voice, and remote relay
  federation until the local channel/event/authorization model is stable.

Recommended first slice is complete on `feat/harness`: channels and threads, typed context flags, approval-backed harness runs, policy controls with durable execution-policy and expiring-grant evidence, explicit channel/group message/reaction/schedule/webhook/finding watchers, an authenticated inbound adapter bridge with durable mappings, claim/receipt outbox, a Telegram polling/send worker with Chat health status, inline approval callbacks, reactions, media context, topic-aware routing, quarantine downloads, and attachment outbox delivery, and backlinks from runs/findings/sessions into the originating thread. The next slice is provider-native mid-tool approval continuation and usage-based billing, followed by cross-session causality graph aggregation and expression-based trigger predicates. Telegram adapter rate limits are shipped. Scheduler prompt/result delivery into Chat is now shipped. Attachment quarantine decisions are now durable: Chat members can explicitly clear or reject uploads, and cleared files become eligible for adapter delivery. Conversation-scoped approval grants are now bound to exact hashed execution profiles and are visibly labeled in Chat. The adapter-neutral attachment contract is now shipped: remote metadata is durable and non-downloadable locally, while outbox payloads expose only server-derived routes for ready local files. Watcher-triggered agent replies now default root messages to their own Slack-style thread, including scheduler, external-adapter, and reaction roots.

The next structured-work slice is also shipped: a thread Task action creates a Planner task from the root message and typed context, then persists a board-task artifact for navigation back to Planner.

Scheduled jobs now have the same durable bridge: a job can target a Chat conversation, post its prompt as a root message, and post its redacted result as a threaded reply with a Scheduler artifact backlink.

Chat-created Planner tasks now retain structured conversation origin fields. Board status transitions are projected into the source thread as Planner status replies and artifacts; diff and merge actions also emit linked Agent Monitor outcome artifacts. Review outcomes now arrive from critic or reviewer runs as source-attributed threaded replies and artifacts, with sanitized verdict excerpts. Acceptance outcomes are projected from runner checks, and GitHub webhook outcomes arrive as source-attributed replies and artifacts in the originating thread.
