# VibeCockpit Collaboration Concept

Status: draft

## Implementation Status

The local collaboration slice is implemented on `feat/harness`: durable DMs,
channels and threads; agent profiles and threaded replies; Slack-like desktop
and mobile chat; open/private channel visibility, discoverable channels, and explicit join flow; context search, typed attachments, durable backlinks, durable artifact cards, streamed/redacted agent progress, deep links, approvals,
recovery, retries, live updates, and Chat handoffs across cockpit surfaces. Agent replies can now carry persistent links to resolved sessions, terminals, findings, tasks, and runs inside the thread, including matching temporal Behavior findings for correlated sessions. Durable turns also retain observed provider token snapshots alongside the estimated cost.

Remaining work is provider-native mid-tool approval continuation and usage-based billing, richer causality graph replay/aggregation, exact provider-action policy grants, and
Playwright/accessibility/load verification. The adapter-neutral attachment contract now accepts remote metadata, keeps remote files non-downloadable in the local UI, and exposes only server-derived local routes for cleared local files. Watcher-triggered replies now stay in the originating Slack-style thread even when the trigger is a root scheduler, external-adapter, or reaction message. The first Telegram adapter worker now polls,
threads inbound replies, sends claimed agent responses, and exposes delivery health in Chat. Context references are now resolved
against current local read models before agent execution, with stale references
retained as visible unauthorized items in the manifest.

Conversation-scoped approval grants are now bound to a hashed execution-action key covering the provider/model, MCP servers, target agents, session, and selected context identities. A 24-hour grant therefore cannot silently authorize a different execution profile; the Chat policy panel labels this scope explicitly.

Approval handoffs are durable and retry-safe: decisions persist a resume claim,
completed turn, or retryable failure, and server restarts recover claims that
were interrupted before the agent turn was queued. This is a local handoff
re-run, not provider-native mid-tool suspension; the latter still requires an
approval-aware execution boundary.

## Summary

VibeCockpit should grow from a dashboard that observes and launches agents into a
workspace where humans and agents can work together in persistent conversations.
The collaboration surface combines the current Chat, Harness, Sessions, Behavior,
Boards, Scheduler, Memory, and Terminal capabilities without replacing their
specialized views.

The core interaction should be simple:

```text
open a channel -> attach relevant context -> mention an agent -> send
```

The agent acknowledges the message, performs its work through the existing
harness, asks for approval when necessary, and responds in the same conversation.
Its answer, progress, tool calls, artifacts, costs, and terminal are linked to the
message that initiated the work.

Chat is the coordination record. Harness is the execution plane. Sessions and
Behavior provide evidence. Boards and Scheduler provide structured and recurring
work. The Terminal provides interactive continuation.

## Product Intent

The collaboration layer should make agent work feel like working with capable
teammates, while retaining the control and observability of an operations tool.
It is not intended to reproduce every feature of Slack, Discord, or Buzz.

### An additive product surface

Chat is additional to every capability VibeCockpit provides today. Dashboard,
Sessions, Behavior, Costs, Memory, Inventory, Planner, Agents, Harness, Scheduler,
Terminal, and Settings remain first-class destinations with their current focused
workflows. Chat does not embed full copies of those screens and is not a required
step before using them.

At the same time, Chat is a substantial workspace of its own. It supports direct
conversations with harness agents, group messages with several humans or agents,
project and topic channels, threads, mentions, replies, reactions, approvals, and
durable agent responses. Harness agents appear as real participants rather than
anonymous background jobs.

The integration works in both directions:

```text
existing view -> Attach to chat -> conversation with typed context
conversation -> Open source -> existing view at the exact entity and filters
```

This makes Chat a connective layer across the product. Users can continue to
browse sessions, inspect traces, manage boards, or operate terminals exactly as
they do today, then bring the relevant evidence into a conversation only when it
helps.

The experience should answer five questions without making the user change views:

1. Who is being asked to do what?
2. Which project, session, finding, path, or other evidence is in scope?
3. What is the agent doing now?
4. Does it need a decision or approval?
5. What did it change, discover, or produce?

## Goals

- Provide channels, threads, direct messages, and small group conversations.
- Make humans and Claude, Codex, Kimi, and other configured agents recognizable
  participants with stable identities and explicit capabilities.
- Let agents acknowledge, make progress, ask questions, request approval, and
  respond directly in the originating thread.
- Preserve all existing VibeCockpit routes and workflows as independent,
  specialized views.
- Turn existing VibeCockpit entities into attachable context rather than copied
  text or fragile URLs.
- Use the current Harness and runner for work instead of creating a second agent
  execution system.
- Preserve causality from an external message through an agent run and every tool
  call, sensitive read, network request, artifact, and final answer.
- Keep the common path quiet and fast while exposing controls when risk or
  complexity requires them.
- Remain local-first and useful for a single operator before adding distributed
  relay or multi-tenant infrastructure.

## Non-Goals for the First Version

- A general-purpose social network or community platform.
- Nostr compatibility, event signing, federation, or multiple hosted tenants.
- Voice, video, huddles, custom emoji, or culture features.
- Replacing GitHub, the kanban board, the session browser, or the terminal.
- Automatically executing arbitrary commands extracted from chat text.
- Allowing every agent to react to every channel message.
- End-to-end encryption or enterprise compliance claims.

These can remain future options if the local event and authorization model proves
stable.

## Design Principles

### Conversation is the record

The chat history records requests, decisions, approvals, outcomes, and links to
the execution evidence. A run must remain understandable after it has finished,
failed, or been cancelled.

### Messages and work are different entities

A message is communication. An agent turn is durable work triggered by a
message. Keeping them separate supports retries, multiple replies, approvals,
streamed progress, cancellation, and several agents in one thread.

### Context is typed

Projects, sessions, traces, findings, paths, domains, tasks, jobs, runs, and
terminals are attached as typed references. They are resolved and authorized by
the server when a run begins. They are not blindly interpolated into a prompt.

### Agents are explicit participants

Every agent has a name, provider, default model, role, project scope, and
capability policy. Group channels use mentions or rules to activate an agent.
Direct messages activate the named agent by default.

### Progressive disclosure

The normal composer shows a message field, attached context, and Send. Provider,
model, permissions, cost cap, worktree strategy, and MCP configuration inherit
from the agent and channel. Advanced overrides live behind one Run settings
control.

### Safety is visible at the decision point

Approval requests appear in the thread where the work was requested. They name
the action, target, reason, scope, and expected consequence. The user should not
need to interpret raw tool-call JSON.

### Evidence is one click away

Agent claims should have receipts. Replies link to the harness run, session,
behavior trace, diff, files, cost, board task, and terminal when those exist.

## Existing Capabilities to Reuse

| Existing capability | Collaboration use |
| --- | --- |
| Chat | Starting point for conversation UI and agent CLI invocation |
| Harness and runner | Execute agent turns, isolate worktrees, track logs and costs |
| Agent Monitor | Live run state, stop controls, logs, diffs, merge actions |
| Boards | Durable task ownership, acceptance criteria, review, and GitHub links |
| Sessions | Resume prior work and attach transcripts as context |
| Memory FTS | Search historical conversations and retrieve prior knowledge |
| Behavior | Tool-call traces, resource paths, domains, anomalies, and findings |
| Terminal workspace | Resume or inspect work interactively in multiple tabs |
| Scheduler | Scheduled channel prompts and recurring agent work |
| MCP server | Structured access to VibeCockpit entities and actions |
| Remote sources | Discover and resume work on SSH-connected hosts |
| Costs | Estimate per-turn and aggregate model usage |
| Inventory | Show available tools, models, MCP servers, and provider coverage |
| Audit | Record approvals and security-relevant actions |
| Secret scanner | Detect sensitive content before publishing or exporting artifacts |

The collaboration layer should orchestrate these capabilities through their
existing domain APIs. It should not copy their business logic into chat handlers.

Conversation policy is durable per channel or group. New conversations conservatively require approval for write, network, GitHub, terminal, sensitive-read, and destructive capabilities. Owners and admins can make a capability auto-run or deny it completely from the chat header; denied capabilities are rejected before message persistence or agent activation. Sensitive context automatically adds the sensitive-read gate. Policy changes are stored as auditable events and are visible in the conversation payload so a thread always explains why an agent paused.

Threads can become structured work without losing the conversation: the thread Task action selects an existing Planner board, carries the root message and typed context into the task description, and writes a board-task artifact with a deep link back to Planner. Task creation stays separate from agent execution, so humans can review or run it using the existing board workflow.

## Attach Context Flow

Context can be attached from either side of the integration.

### From an existing view

Relevant entities expose an Attach to chat action in their existing action menu.
The action opens a lightweight destination picker for recent conversations, an
existing channel or DM, a new thread, or a new direct message. After choosing a
destination, VibeCockpit opens the conversation with the typed reference already
placed in the composer.

Nothing is sent automatically. The user can explain why the context matters,
attach more evidence, mention one or several harness agents, or remove the
reference before sending.

### From the chat composer

The attachment button opens one fuzzy context picker:

```text
Recent | Search | Inventory | History

Filter: type:session project:vibecockpit provider:codex host:local

  Session       Fix terminal reconnect       Codex    12 min ago
  Finding       Sensitive read after fetch   High     34 min ago
  Tool          codex CLI                    Ready    local
  MCP server    vibecockpit                  Ready    stdio/http
  Board task    Add channel context picker   Review   project-alpha
```

The picker searches projects, sessions, transcript and Memory excerpts, Behavior
traces and findings, paths, domains, heatmap ranges, Inventory tools and models,
MCP servers, board tasks, agent runs, scheduler jobs, terminals, files, branches,
commits, costs, and artifacts. It uses keyboard navigation, fuzzy matching, filter
tokens, recent selections, and multi-select without closing the picker.

Inventory context describes capability and availability, never secret values or
raw private configuration. For example, the agent may learn that `gh` and the
VibeCockpit MCP server are available, but attaching those inventory items does not
supply a token.

### Context chips and inherited context

Attached references appear as compact chips above the composer. Each chip shows
its type, short label, scope, and sensitivity when applicable. Selecting a chip
opens its source in the context inspector; removing it affects only the draft.

Project channels inherit their project and host scope. Replies inherit bounded
thread history. Users can select only an excerpt from a transcript, log, diff, or
trace while preserving a backlink to the full source. A thread may save a context
bundle for repeated work.

The server resolves and authorizes references when the turn starts. The resulting
manifest separates inherited channel context, automatic thread history, and
explicitly attached context. Merely viewing Inventory, Memory, Sessions, or
Behavior never silently adds that data to a later prompt.

## Primary Workflows

### Direct conversation with one agent

The user opens a DM with Codex and writes a request. The channel already knows the
default project, model, and permissions. The message immediately appears, Codex
acknowledges it, and an agent turn starts asynchronously. Progress is shown in a
compact activity row. Codex posts a normal message when it has an answer.

The user can reply naturally, stop the work, retry it, open its terminal, or
promote the request to a board task.

### Project channel with several agents

A project channel contains humans and selected agents. Ordinary conversation does
not trigger work. `@claude`, `@codex`, `@kimi`, or `@reviewers` creates one or more
agent turns using the same thread context.

Each agent acknowledges independently and replies under its own identity. Agents
may work concurrently, but each `(channel, agent)` pair processes turns in order.
The user can ask one agent to review another agent's result without losing the
provenance of either run.

### Investigation from a finding

From Behavior, the user selects Discuss in channel on a finding such as an
external domain followed by a sensitive file read. VibeCockpit opens a thread
with context references for the exact finding, session, trace event, path, and
domain. The user asks an agent to investigate.

The agent receives authorized snapshots of those entities. Its subsequent tool
calls extend the same causality chain. The reply links back to the original
finding and any new findings discovered during the run.

### Work that requires approval

An agent determines that it needs to write files, access a new domain, use the
GitHub CLI, read a sensitive path, or perform a destructive operation. Its turn
moves to `waiting_approval` and an approval message appears in the thread.

The user can approve once, or allow the requested capabilities in this conversation
for a bounded 24-hour grant. Deny remains explicit. Approval resumes the same run;
the decision, expiry, and scope are audited and remain linked to the triggering message.
Provider-native tool-level suspension and editable action scopes remain future work.

### Continue in a terminal

An agent reply includes Open terminal when an interactive session or worktree is
available. The terminal opens in a new or existing web terminal tab and preserves
the provider, project, host, and run association. Returning to the conversation
does not stop the terminal.

### Turn conversation into structured work

Any message or thread can become a board task. The title, description, context
references, requested agent, project, and acceptance criteria are prefilled. The
board task and thread retain backlinks. GitHub synchronization remains an optional
delivery and tracking mechanism rather than the only way to initiate agents.

### Scheduled channel work

A scheduled job can post a prompt into a channel as a system-authored message and
optionally activate an agent. Its result returns to the same thread. This gives
recurring work a visible history without hiding execution inside the scheduler.

## Information Architecture

Chat remains an additional item in the existing Operate area. Its internal view
contains channels, direct messages, group messages, and threads, while the rest
of the sidebar and all current routes remain unchanged. A future rename to
Collaboration is a product-language decision, not an architectural requirement.

```text
Chat
  Channels
    # project-alpha
    # incidents
    # research
  Direct messages
    Codex
    Claude
    Kimi
  Recent threads
```

The main view uses three stable regions:

```text
+----------------+--------------------------------+----------------------+
| Conversations  | Channel / thread               | Context and run      |
|                |                                | inspector            |
| Channels       | Messages                       |                      |
| Direct msgs    | Agent activity and approvals   | References           |
| Recent threads |                                | Active turns         |
|                | Composer                       | Artifacts / policy   |
+----------------+--------------------------------+----------------------+
```

- The conversation rail is always available on desktop and becomes a drawer on
  small screens.
- The center column is the primary workspace and must remain usable without the
  inspector.
- The inspector opens only when context, a run, an approval, or an artifact is
  selected. It becomes a full-screen detail view on mobile.
- Channel sections are unframed and compact. Cards are reserved for repeated
  messages, approvals, run summaries, and artifacts.

### Channel header

The header shows the channel name, project or host scope, participant avatars,
and current topic. Search, member management, notification policy, and channel
settings are icon actions with tooltips.

The project and host scope should be visually clear because they affect which
files, sessions, and terminals an agent may access.

### Conversation rail

The rail supports:

- Unread count and mention indicators.
- Presence for agents that can currently run.
- A visible New conversation action for creating a channel, group DM, or agent
  DM.
- Fuzzy filtering across channel name, participant, project, and topic.
- Pinned and recent conversations without deeply nested navigation.

### Composer

The composer supports:

- `@` mention completion for humans, agents, roles, and teams.
- `+` or an attachment icon for typed context and files.
- Context chips displayed above the message field.
- A compact Run settings menu for provider, model, role, permissions, cost cap,
  worktree, and MCP overrides.
- Send, with Stop replacing Send while a directly activated turn is running.
- Multiline input and paste handling without changing the layout.

The composer should not show provider and model selectors by default. Agent
identity is the useful abstraction; implementation details are an override.

### Messages

Human and agent messages share the same basic visual structure. Agent messages
also show the agent identity, provider, model when relevant, and a subtle agent
badge. System events are compact timeline rows rather than chat bubbles.

Messages may contain structured blocks:

- Context reference preview.
- Agent turn status and elapsed time.
- Approval request.
- Diff summary.
- File or artifact.
- Finding or trace excerpt.
- Terminal link.
- Board task or GitHub result.

Every structured block has an Open action that navigates to the existing
specialized view with filters preserved.

### Agent feedback vocabulary

The interaction pattern from `nono-agent` is useful and should be retained:

| State | UI treatment | Meaning |
| --- | --- | --- |
| queued | Clock/status row | Work is waiting for this agent |
| claimed | Eye reaction plus status | The agent accepted responsibility |
| running | Typing indicator and activity row | The agent is working |
| waiting approval | Persistent approval block | A human decision is required |
| responded | Completed status and agent reply | A result was posted |
| failed | Failed status with details | Work stopped with inspectable evidence |
| cancelled | Stopped status | A human or policy stopped the turn |

Emoji reactions are helpful shorthand, but text and icons must communicate the
same state accessibly. An eye means claimed, not completed.

Tool progress should be summarized by default, for example `Read 12 files`,
`Queried github.com`, or `Running tests`. Raw logs and individual calls remain one
click away in Agent Monitor or Behavior.

## Activation and Reply Rules

### Direct messages

- A human message in a one-agent DM activates that agent by default.
- A message can be marked conversation only to prevent activation.
- Replies from the agent are normal durable messages in the same conversation.

### Channels and group DMs

An agent is activated by one of:

- Explicit `@agent` mention.
- Mention of an agent team or role.
- Reply to one of that agent's messages.
- Assignment through an Ask agent action.
- A channel watcher rule that the user has explicitly enabled.
- A scheduled or workflow event configured to activate it.

Ordinary channel messages do not automatically trigger every agent.

### Multi-agent loop prevention

- Agent-authored messages do not trigger agents unless they contain an explicit,
  structured delegation target.
- Delegation carries the originating human message and complete parent turn chain.
- A configurable hop limit defaults to two agent-to-agent delegations.
- Duplicate trigger IDs are idempotent.
- At most one turn is in flight per `(channel, agent)`; later triggers queue.
- A team activation has a maximum fan-out and estimated cost preview.
- Agents cannot silently add other agents or broaden project scope.

## Domain Model

### Actor

```text
Actor
  id
  kind: human | agent | system | integration
  name
  avatar
  status
```

An agent actor references a configured agent profile:

```text
AgentProfile
  actor_id
  provider
  default_model
  role
  system_prompt_ref
  project_scope
  capabilities
  default_cost_cap
  mcp_servers
```

### Conversation

```text
Conversation
  id
  kind: channel | dm | group_dm
  name
  topic
  visibility: open | private | participants
  project_scope
  host_scope
  created_at
  archived_at
```

Membership is the authorization boundary:

```text
Membership
  conversation_id
  actor_id
  role: owner | member | guest | agent
  joined_at
  removed_at
```

### Thread and message

```text
Thread
  id
  conversation_id
  root_message_id
  title
  status: open | resolved
  created_at

Message
  id
  conversation_id
  thread_id
  reply_to_message_id
  author_id
  content
  format_version
  created_at
  edited_at
  deleted_at
  external_source
  external_message_id
```

Messages are append-oriented. Edits and deletion are separate events so the
audit and causality chain remain understandable.

### Context reference

```text
ContextRef
  id
  message_id or thread_id
  kind
  entity_id
  route
  display_snapshot
  scope_snapshot
  created_at
```

Initial reference kinds:

- `project`
- `path`
- `session`
- `trace_event`
- `finding`
- `domain`
- `sensitive_resource`
- `board_task`
- `scheduled_job`
- `agent_run`
- `terminal`
- `artifact`

The display snapshot keeps old conversations readable if the underlying entity
changes. It does not grant access. The server resolves and re-authorizes the live
entity for every run.

### Agent turn

```text
AgentTurn
  id
  trigger_message_id
  conversation_id
  thread_id
  agent_id
  parent_turn_id
  harness_run_id
  provider
  model
  project
  state
  permission_profile
  cost_cap
  estimated_cost
  actual_cost
  created_at
  claimed_at
  completed_at
  error
```

State machine:

```text
queued -> claimed -> running -> responded
                        |  \
                        |   -> failed
                        |   -> cancelled
                        -> waiting_approval -> running
                                              |  \
                                              |   -> failed
                                              -> cancelled
```

An agent response message stores `agent_turn_id` and `reply_to_message_id`. A turn
can create multiple messages, such as a clarification question, approval request,
progress summary, and final response.

### Approval and artifact

```text
Approval
  id
  agent_turn_id
  action_kind
  target
  reason
  requested_scope
  decision
  decided_by
  decided_at
  expires_at

Artifact
  id
  agent_turn_id
  kind: diff | file | report | finding | terminal | task | link
  title
  uri_or_entity_id
  media_type
  sensitivity
  created_at
```

## Event Model and Live Delivery

Use a small versioned event envelope internally:

```json
{
  "id": "event-id",
  "kind": "agent_turn.claimed",
  "version": 1,
  "conversationId": "conversation-id",
  "threadId": "thread-id",
  "actorId": "agent-codex",
  "createdAt": "RFC3339 timestamp",
  "payload": {}
}
```

Persistent events include:

- `conversation.created`, `conversation.updated`, `membership.changed`
- `message.created`, `message.edited`, `message.deleted`
- `reaction.set`, `reaction.removed`
- `context.attached`, `context.detached`
- `agent_turn.queued`, `agent_turn.claimed`, `agent_turn.started`
- `agent_turn.waiting_approval`, `agent_turn.responded`
- `agent_turn.failed`, `agent_turn.cancelled`
- `approval.requested`, `approval.decided`
- `artifact.created`

Ephemeral events include typing, presence, transient log tail updates, and client
read position hints. Important state transitions must never exist only in memory.

Persist events and projections in a local SQLite database using the existing
`modernc.org/sqlite` dependency. Use WAL mode, foreign keys, transactions, and
schema migrations. A projection table for each main entity keeps ordinary reads
simple; the append-oriented event table provides ordering, replay, and audit.

Use the existing Gorilla WebSocket dependency for a collaboration event stream.
The WebSocket carries event envelopes only. Message creation and commands use
authenticated HTTP endpoints so validation, idempotency, and error semantics are
straightforward.

## Agent Execution Integration

The current Chat manager invokes an agent CLI synchronously and stores a simple
`user/assistant` transcript. Replace this request path incrementally:

1. Persist the human message before dispatch.
2. Resolve activation rules and create one `AgentTurn` per selected agent.
3. Enqueue turns without holding the HTTP request open.
4. Claim a turn and construct a harness request using the agent profile, channel
   scope, thread history, and authorized context references.
5. Reuse runner worktree isolation, environment handling, provider arguments,
   logs, costs, cancellation, and acceptance checks.
6. Translate run lifecycle updates into collaboration events.
7. Persist agent-authored messages and artifacts as they arrive.
8. Link the completed turn to its session and Behavior trace when provider data
   becomes available.

The dispatcher should expose a narrow interface so chat does not depend on
runner internals:

```go
type TurnExecutor interface {
    Start(ctx context.Context, request TurnRequest, sink TurnEventSink) (RunRef, error)
    Stop(ctx context.Context, runID string) error
    Resume(ctx context.Context, runID string, decision ApprovalDecision) error
}
```

Claude, Codex, Kimi, and future tools use the same turn lifecycle. Provider-
specific parsing remains in provider and runner packages.

## Context Assembly

The prompt context should be reproducible and inspectable. At turn start, create a
context manifest containing:

- Triggering message and bounded thread history.
- Channel topic, project scope, host scope, and policy.
- Mentioned agent profile and selected overrides.
- Resolved typed context references.
- Explicitly included Memory results.
- Attachment metadata and approved readable paths.
- Parent turn summaries for structured delegation.

Each item records source, timestamp, sensitivity, truncation, and authorization
decision. The UI can show this manifest as What the agent received.

Thread history should use a token budget rather than a fixed number of messages.
Older content is summarized with links to original messages. Context from private
channels cannot cross into another conversation without an explicit authorized
reference.

## Safety and Policy

### Default policy

- Read within the selected project and inspect existing VibeCockpit metadata.
- No arbitrary filesystem roots.
- No new external domains unless allowed by channel or agent policy.
- No sensitive-resource reads without explicit policy or approval.
- No writes, GitHub mutations, secret use, merge, push, or destructive action
  without an applicable approval policy.
- No chat text is evaluated as a shell command by the collaboration service.

### Approval classes

| Class | Examples | Default |
| --- | --- | --- |
| Read-only scoped | Read project files, query sessions | Allow |
| Network read | Fetch a known documentation domain | Channel policy |
| Sensitive read | SSH keys, cloud credentials, environment secrets | Ask |
| Write | Edit files, create a worktree commit | Ask or project policy |
| External mutation | GitHub comment, issue, PR, API write | Ask |
| Destructive | Delete, force operation, terminate shared process | Always ask |

Approval scope options should be constrained and understandable. The current UI
ships the first two safe choices as “Approve once” and “Allow 24h” (conversation
scope). Exact-action grants, editable scope, and provider-native tool interception
remain gated future work.

Broad session-wide sandbox disabling should not be the default approval option.

### Causality and influence analysis

Every agent turn starts a causality chain:

```text
external or local message
  -> context manifest
  -> agent turn
  -> tool calls
  -> resource reads and writes
  -> external requests
  -> artifacts and response
```

Behavior can use this chain to detect high-value findings:

- External content influenced a later sensitive-resource read.
- A session mostly read one project subtree and then crossed its path boundary.
- Content from one private channel was referenced in another scope.
- An agent read a secret-like resource before an external write or network call.
- A group activation caused unexpected multi-agent fan-out or cost.
- An agent attempted an action outside its declared capability policy.

The finding must distinguish correlation from proven causation. Show the source
message, time gap, intervening calls, affected resource, destination, confidence,
and the policy decision that allowed or blocked the action.

## Search, Notifications, and Attention

Search should span channel names, messages, threads, agent replies, artifacts,
Memory, sessions, findings, and board tasks while respecting conversation access.
Reuse SQLite FTS and existing Memory search patterns.

Notifications are minimal by default:

- Direct mentions.
- Approval requests.
- Agent clarification questions.
- Turn completion or failure when the user is not viewing the thread.
- Scheduled work that requires attention.

Typing and ordinary channel activity do not generate notifications. The
Collaboration rail provides unread and needs-attention indicators.

## External Messaging Adapters

The `nono-agent` Telegram design provides a useful adapter pattern:

- Mention or reply activation in groups.
- One conversation context per Telegram chat and topic.
- Eye reaction when a message is claimed.
- Typing and compact tool progress during work.
- In-thread approval actions.
- Success or failure reaction followed by the agent response.

VibeCockpit should make its collaboration service the source of truth and treat
Telegram, Signal, or other messaging systems as adapters. An inbound external
message maps to a conversation and durable message with external IDs. Outbound
agent messages and status reactions are delivered through the adapter and retain
delivery state. Deduplication keys prevent echo loops.

The local release now exposes an authenticated, transport-neutral inbound
adapter bridge at `/api/collaboration/adapters/{adapter}/messages`. It preserves
external IDs, deduplicates retries, renders the adapter as a first-class author,
and routes the message through normal thread and watcher activation. Full
outbound delivery can poll the protected `/api/collaboration/adapters/{adapter}/outbox`
endpoint using durable adapter-to-conversation mappings. Telegram routes keys as
`<chat-id>` or `<chat-id>:topic:<message-thread-id>` and stores that origin on each
message so agent replies return to the originating topic. A poll claims pending
or failed messages; the worker posts a receipt to
`/api/collaboration/adapters/{adapter}/outbox/{messageId}/receipt`. Stale claims
return to the queue after a short lease, while successful receipts are terminal.
Typing, inline approval buttons, emoji reactions, inbound media metadata context, and chat/topic-specific routing are supported by the Telegram worker; local multipart uploads, Telegram file download/quarantine, explicit Chat Clear/Reject decisions, and outbound delivery for cleared attachments are supported. The adapter attachment contract is now transport-neutral: inbound metadata uses `name`, `mediaType`, `sizeBytes`, optional `sha256`, `externalFileId`, and `sensitivity`; the store records `status: remote` with `externalSource` and never accepts an adapter-supplied local path. Outbound messages expose attachment metadata plus a server-derived `route` only when a local file is ready; remote, rejected, or deleted files remain visible as non-downloadable metadata cards. Adapters should fetch local routes through the authenticated collaboration API and report delivery through the existing receipt endpoint.

External adapters are not required for the first local UI release, but the data
model should preserve `external_source` and `external_message_id` from the start.

## Proposed Backend Shape

```text
internal/collaboration/
  model.go          actors, conversations, messages, turns
  store.go          SQLite projections and transactions
  migrations.go     versioned schema
  events.go         event envelope and kinds
  service.go        authorization and domain operations
  hub.go            live subscriptions and bounded fan-out
  dispatcher.go     activation, queueing, and loop prevention
  context.go        typed reference resolution and manifests
  policy.go         capabilities and approval decisions
  search.go         permission-aware FTS
  adapter.go        optional external messaging interface

internal/web/
  collaboration.go  HTTP and WebSocket handlers

frontend/src/
  components/collaboration/
    CollaborationView.svelte
    ConversationRail.svelte
    ChannelHeader.svelte
    MessageList.svelte
    MessageItem.svelte
    Composer.svelte
    ContextPicker.svelte
    ContextInspector.svelte
    AgentTurnRow.svelte
    ApprovalBlock.svelte
    ArtifactBlock.svelte
  lib/api/
    collaboration.js
```

The existing `internal/chat` package remains available during migration, then is
removed or becomes a compatibility importer after existing chats are migrated.

## HTTP and WebSocket Surface

Initial endpoints:

```text
GET    /api/collaboration/conversations
POST   /api/collaboration/conversations
GET    /api/collaboration/conversations/{id}
PATCH  /api/collaboration/conversations/{id}
GET    /api/collaboration/conversations/{id}/messages
POST   /api/collaboration/conversations/{id}/messages
POST   /api/collaboration/messages/{id}/reactions
POST   /api/collaboration/messages/{id}/context
POST   /api/collaboration/messages/{id}/turns
POST   /api/collaboration/turns/{id}/stop
POST   /api/collaboration/approvals/{id}/decision
GET    /api/collaboration/context/search
GET    /api/collaboration/search
GET    /api/collaboration/events/ws
```

Creation requests carry an idempotency key. List endpoints use stable cursor
pagination. WebSocket reconnect accepts a last event sequence and replays a
bounded gap from SQLite before switching to live delivery.

## Migration of Existing Chats

Existing chat directories and `chat.json` files contain useful history and files.
Migration should be automatic and reversible:

1. Detect unmigrated chat records on collaboration-store startup.
2. Create one private conversation per chat.
3. Create or reuse an agent profile for its configured tool and model.
4. Convert `user` and `assistant` entries into human and agent messages.
5. Preserve timestamps, project, model, tool, MCP list, and files.
6. Record the source chat ID and migration version.
7. Leave original files untouched until the new store has been verified.

The UI may initially offer Legacy chats as an import preview. A failed migration
must never prevent the server from starting.


## Technical Design Closure

The concept above defines the intended product. The items in this section close
the remaining gap between that product direction and implementation-ready work.
They distinguish decisions required for the first vertical slice from capabilities
that may evolve after the core flow works.

### Readiness categories

- Blocking means implementation should not begin without the contract.
- Early means the decision must be settled before the first agent turn ships.
- Deferred means the initial schema should leave room for it, but implementation
  is not required for the first release.

### Decision register

| ID | Area | Recommended decision | Readiness |
| --- | --- | --- | --- |
| TD-01 | Persistence | One local SQLite store with transactional events and projections | Blocking |
| TD-02 | IDs and order | Random 128-bit IDs plus database event sequence ordering | Blocking |
| TD-03 | Human identity | One local operator in v1; bearer token authenticates that operator remotely | Blocking |
| TD-04 | Agent identity | Stable profiles derived from runnable tools and configured roles | Blocking |
| TD-05 | Conversations | Explicit channel, DM, and group-DM records with membership | Blocking |
| TD-06 | Threads | Explicit thread records with root messages and optional replies | Blocking |
| TD-07 | Live updates | One authenticated WebSocket with replay from an event sequence | Blocking |
| TD-08 | Execution | Extract an asynchronous direct-run handle from the current runner | Blocking |
| TD-09 | Agent output | Return a structured run result while teeing bounded output to the existing log | Blocking |
| TD-10 | Recovery | Persist queue state; mark uncertain in-flight turns interrupted after restart | Blocking |
| TD-11 | Context | Registry of typed providers with Search and Resolve contracts | Early |
| TD-12 | Activation | DM, mention, reply, explicit watchers, bounded external-event activation, and typed watcher event filters | Early |
| TD-13 | Approval | Preflight capability approval first; tool-level suspension requires a gateway spike | Early |
| TD-14 | Migration | Idempotent import from current chat directories, originals retained | Early |
| TD-15 | Attachments | Local metadata and bounded files with redaction and size limits | Early |
| TD-16 | Search | Permission-aware SQLite FTS over messages and display snapshots | Early |
| TD-17 | External adapters | Durable inbound mappings plus claim/receipt outbox; platform workers later | Early |
| TD-18 | Multiple humans | Add real human identities only with a stronger authentication model | Deferred |
| TD-19 | Signed events | No signing or Nostr requirement for the local release | Deferred |

### Storage contract

Use one database at:

```text
~/.config/vibecockpit/collaboration.db
```

Use the existing `modernc.org/sqlite` dependency with WAL mode, foreign keys, a
busy timeout, and server-owned shutdown. Events and projections are written in
the same transaction. This preserves a replayable history without forcing every
read to rebuild state through full event sourcing.

Required tables:

| Table | Purpose |
| --- | --- |
| `actors` | Local operator, harness agents, system, and future integrations |
| `agent_profiles` | Provider, model, role, scope, capability policy, and availability |
| `conversations` | Channel, DM, or group DM metadata and inherited scope |
| `memberships` | Conversation access and participant role |
| `threads` | Root topic, state, and conversation relationship |
| `messages` | Current message projection and reply relationship |
| `message_revisions` | Edit and soft-delete history |
| `reactions` | One reaction per actor, message, and reaction kind |
| `context_refs` | Typed entity references and redacted display snapshots |
| `context_manifests` | Exact resolved context supplied to an agent turn |
| `agent_turns` | Durable queue, execution state, provider, project, and cost |
| `approvals` | Requested capability, decision, scope, expiry, and actor |
| `artifacts` | Diff, file, finding, terminal, task, or link produced by a turn |
| `attachments` | File metadata, storage path, media type, hash, and sensitivity |
| `read_state` | Last-read message or event sequence per actor and conversation |
| `events` | Ordered versioned collaboration event envelope |
| `external_mappings` | Adapter-to-conversation bindings used by inbound and outbound bridges |
| `external_deliveries` | Claimable adapter deliveries with attempts, lease, failure, and receipt state |

Required constraints and indexes:

- Unique DM membership signature so opening the same DM reuses it.
- Unique idempotency key per mutation scope.
- Unique turn trigger for an agent unless retry is explicitly requested.
- Foreign keys from replies, context references, turns, approvals, and artifacts.
- Index messages by conversation, thread, and creation sequence.
- Index turns by state, agent, conversation, and creation sequence.
- Index events by global sequence and conversation sequence.
- FTS tables for message content, channel metadata, and safe display snapshots.
- No credential values, raw environment values, or terminal output in the store.

Use a monotonically increasing SQLite integer as the authoritative replay order.
Random IDs identify entities across exports. Timestamp alone is not an ordering
mechanism.

### Identity and membership contract

The first release has one human actor representing the local VibeCockpit operator.
Loopback access maps to that actor. Authenticated non-loopback access using the
existing bearer token also maps to the same actor.

This is not multi-user authentication. Channels and memberships still matter in
v1 because they determine which agent and integration actors can see context and
which policies apply. Adding several human identities is deferred until
VibeCockpit has sessions or scoped tokens that can identify individual users.

Agent profiles are stable records derived from:

- Runnable Inventory tools such as Claude, Codex, and Kimi.
- Existing provider defaults and binary paths.
- Configured Harness roles and role prompts.
- Default model, MCP servers, project scope, and capability policy.
- Availability and last validation time.

A provider is not automatically one agent. For example, Codex Implementer and
Codex Reviewer may be separate profiles backed by the same executable. Direct
messages target a profile, not only a provider name.

### Conversation and thread semantics

- A channel has a name, topic, optional project and host scope, and explicit
  members.
- A one-agent DM contains the local operator and one agent profile.
- A group DM contains the local operator and selected agents; future human actors
  can use the same model.
- A channel timeline shows root messages and compact thread reply counts.
- A thread belongs to one conversation and has one root message.
- Replies stay in the thread; opening the thread does not replace channel scope.
- A message may reply to another message inside the same thread.
- A normal DM may remain a flat stream, but its messages can still open threads.

The API should create the thread record automatically when the first threaded
reply is posted. Explicit thread storage remains preferable to deriving all thread
state repeatedly from reply chains.

### Event and WebSocket contract

Each persistent mutation produces one or more versioned events:

```json
{
  "sequence": 1842,
  "id": "random-128-bit-id",
  "kind": "agent_turn.running",
  "version": 1,
  "conversationId": "conversation-id",
  "threadId": "thread-id",
  "actorId": "agent-codex-reviewer",
  "createdAt": "RFC3339 timestamp",
  "payload": {}
}
```

WebSocket clients connect with their last applied sequence. The server:

1. Authorizes the connection using the current web authentication rules.
2. Replays accessible events after that sequence from SQLite.
3. Switches to bounded live fan-out.
4. Sends a resync-required event if the replay gap exceeds retention.
5. Disconnects consistently slow clients instead of blocking publishers.

Ephemeral typing and log-tail messages use the same envelope shape but do not
receive a durable sequence. Durable state such as claimed, waiting approval,
failed, cancelled, or responded is always persisted before fan-out.

HTTP mutations use an `Idempotency-Key` header. Responses use one error envelope:

```json
{
  "error": {
    "code": "context_forbidden",
    "message": "The selected session is outside this conversation scope",
    "details": {}
  }
}
```

### Runner and Harness bridge

The current `runner.RunDirect` is useful but insufficient as the final turn
executor. It blocks until the subprocess exits, redirects output only to a log,
returns no structured assistant response, and exposes no lifecycle handle.

Extract a lower-level asynchronous runner while preserving `RunDirect` as a
compatibility wrapper for Scheduler:

```go
type DirectRunRequest struct {
    ID          string
    Title       string
    Prompt      string
    Tool        string
    Model       string
    Project     string
    MCP         []string
    Environment []string
}

type DirectRunHandle interface {
    RunID() string
    Events() <-chan RunEvent
    Stop(context.Context) error
    Wait(context.Context) (RunResult, error)
}

type RunResult struct {
    ExitCode   int
    Response   string
    SessionID  string
    LogPath    string
    Artifacts  []RunArtifact
    Cost       float64
}
```

The implementation should:

- Reuse binary resolution, environment construction, MCP config, and tracker
  persistence.
- Tee output into the existing log and a bounded response collector.
- Never hold the collaboration store lock while starting or waiting for a process.
- Emit started, output summary, session discovered, stopped, and completed events.
- Preserve cancellation through the server-owned context.
- Attach a source of `chat` or `collaboration` in Agent Monitor.
- Return provider output through a provider-aware result parser.
- Fall back to trimmed process output when no structured parser exists.
- Keep raw logs out of messages; publish only the final response and summaries.

Token-by-token streaming is not required for the first slice. Typing, lifecycle,
and summarized log activity provide useful feedback. Provider-native streaming can
be added without changing the durable message contract.

### Turn queue and recovery

Store queue state in `agent_turns`; do not rely on an in-memory channel as the
source of truth.

- A worker claims a queued turn transactionally with a lease.
- Only one turn per conversation and agent pair may be running.
- Global concurrency respects the existing Harness limit.
- Later messages for the same pair remain ordered.
- Different agents or conversations may run concurrently.
- Cancellation records intent before signalling the process.
- A completed run persists its response message in the same transaction that marks
  the turn responded.
- A failed reply write leaves the turn recoverable, not falsely completed.

On server restart:

- Queued turns remain queued.
- Waiting-approval turns remain waiting.
- Running turns with no verifiable owned process become interrupted.
- Interrupted turns are never automatically retried if side effects may have
  occurred.
- The UI offers Inspect, Retry as new turn, or Mark resolved.
- Retry preserves the parent turn and causality chain.

The current tracker uses PID liveness and accepts PID reuse risk. Before using it
for collaboration recovery, add a process-start fingerprint or keep restart
recovery conservative and mark the turn interrupted.

### Agent response extraction

A successful process exit does not guarantee a useful chat response. Define one
result contract per runnable tool:

1. Prefer provider-native structured output when available.
2. Otherwise parse the final assistant text from stdout.
3. Otherwise use a bounded STATUS summary generated by the Harness instructions.
4. If no answer is recoverable, post a system failure message with links to the
   run and log rather than inventing an assistant response.

The response message records provider, model, run ID, session ID when discovered,
and reply target. Artifacts are separate structured records rendered below the
message.

### Approval boundary

The current CLI subprocess model cannot reliably pause every arbitrary provider
tool call before it executes. This must be stated as a technical limitation rather
than represented as a completed capability.

Use two stages:

#### Initial approval model

Before launching a turn, derive a capability request from agent profile, channel
policy, context, and requested run settings:

- Read project.
- Write project worktree.
- Use configured MCP servers.
- Access listed domains.
- Use GitHub read or GitHub mutation.
- Read sensitive context.
- Create or attach a terminal.

If policy does not allow the requested bundle, create a durable approval before
starting the process. Approved capabilities are translated into the provider
permission configuration and execution environment. Unexpected operations remain
blocked and the run reports failure with evidence.

#### Tool-level approval model

Reliable mid-run suspension requires one or more of:

- An approval-aware MCP proxy for all MCP calls.
- Provider hooks or an ACP-compatible execution protocol.
- A sandbox or command broker that mediates filesystem, process, and network
  access.
- Provider-specific permission events that can suspend and resume the process.

Phase 0 must spike Claude, Codex, and Kimi to determine which actions can be
intercepted. The UI and database may support `waiting_approval` early, but the
product must not promise universal mid-tool suspension until enforcement exists.

### Context provider contract

Do not make the collaboration service understand every source domain. Register
typed providers:

```go
type ContextProvider interface {
    Kinds() []ContextKind
    Search(context.Context, ContextSearch) ([]ContextCandidate, error)
    Resolve(context.Context, Actor, ContextRef) (ResolvedContext, error)
}

type ResolvedContext struct {
    Kind        ContextKind
    EntityID    string
    Title       string
    SourceRoute string
    Snapshot    any
    PromptText  string
    Scope       ContextScope
    Sensitive   bool
    Truncated   bool
}
```

Initial providers and owners:

| Provider | Existing owner | First-slice support |
| --- | --- | --- |
| Project and path | Sessions and filesystem scope | Yes |
| Session and transcript excerpt | Provider registry and Memory | Yes |
| Memory result | Memory FTS | Yes |
| Inventory capability | Inventory | Yes |
| Finding and trace | Behavior | Next |
| Board task | Board | Next |
| Agent run and artifact | Runner | Next |
| Scheduled job | Scheduler | Later |
| Terminal | Terminal manager | Later |
| Cost slice | Costs | Later |

Search returns safe metadata only. Resolve performs current authorization and
builds prompt text at turn start. Display snapshots are redacted and size-bounded.
A context reference is not an authorization grant.

### Context budget contract

Define deterministic context assembly order:

1. System and agent profile.
2. Triggering message.
3. Inherited project and host scope.
4. Explicitly attached context in user-selected order.
5. Recent thread history.
6. Saved thread context.
7. Optional Memory results.

Each source receives a token or byte budget and reports truncation. The manifest
records included and excluded items. When the budget is exceeded, preserve the
trigger and explicit attachments before automatic history. The user may inspect
and reorder context before retrying.

### Attachments and excerpts

Recommended first limits:

- 20 MiB maximum per uploaded file.
- Configurable per-conversation total quota.
- Content hash and media type stored with metadata.
- Files stored under a collaboration data directory, not inside the source
  project unless an approved run copies them.
- Filename normalization and traversal protection.
- Text preview and excerpt size limits.
- Secret scan before an attachment is included in a prompt or sent externally.
- No raw terminal recording; only explicit bounded excerpts may be attached.
- Deleting a message soft-deletes its attachment reference; retention cleanup is
  a separate audited operation.

The exact limits should be constants with configuration only if real use requires
it.

### Configuration additions

Keep configuration small. Recommended shape:

```yaml
collaboration:
  enabled: true
  max_running_turns: 2
  message_retention_days: 0
  attachment_max_mb: 20
  default_project_read: true
  require_approval:
    write: true
    network: true
    github_mutation: true
    sensitive_read: true
```

Agent profiles should initially derive from existing `roles`, Inventory, provider
paths, and Harness defaults. Add a dedicated profile configuration only when users
need names or policies that cannot be expressed through those sources.

The feature should be enabled for local development but isolated behind one
server capability check during migration. Demo mode must use deterministic
read-only sample data and must never launch agents.

### Existing Chat migration and rollback

Migration is import, not destructive conversion:

1. Open or create the collaboration database.
2. Record schema and importer versions.
3. Discover current chat directories.
4. Import each chat under a stable source key.
5. Map the configured tool and model to an agent profile.
6. Convert user and assistant entries to authored messages.
7. Register files as attachments without moving them.
8. Mark the source key imported in the same transaction.
9. Leave the old JSON and working directory untouched.

During one compatibility release, the UI may show imported chats only through the
new surface while the old API remains read-only. Rollback disables Collaboration
and leaves the original chat files usable. Removing the old package and endpoints
is a separate later change with an explicit migration check.

### First vertical slice: one-agent DM

Build one complete path before channels and multi-agent orchestration.

Scope:

1. Create the collaboration database and seed the local operator.
2. Derive one profile each for available Claude, Codex, and Kimi tools.
3. Create or reopen a DM with one selected profile.
4. Persist a human message and return immediately.
5. Create and transactionally claim one agent turn.
6. Assemble the trigger, project, and bounded DM history.
7. Execute it through the asynchronous runner handle.
8. Publish claimed, running, failed, or responded state over WebSocket.
9. Persist the final agent-authored reply and link to Agent Monitor.
10. Reload the page and recover the complete conversation and status.

Include project, Session, Memory result, and Inventory capability context in this
slice. Defer threads, teams, external adapters, broad automation, and tool-level
approval until the DM path is dependable.

Acceptance criteria:

- Sending returns without waiting for the agent process.
- A second DM can run concurrently.
- A second message to the same agent and DM queues in order.
- Navigation and refresh do not lose progress or the final answer.
- Stop records a cancelled turn and terminates the owned process.
- Failure creates an inspectable system event with run and log links.
- The response shows the correct stable agent identity, provider, and model.
- Attached context is visible before send and in What the agent received.
- No credential or raw environment value is persisted.
- Restart never reports an uncertain run as completed.

### Dependency-ordered ticket outline

| Ticket | Work | Depends on |
| --- | --- | --- |
| COL-001 | SQLite schema, migrations, event append, projections | None |
| COL-002 | Actor, profile, conversation, membership, thread, and message service | COL-001 |
| COL-003 | HTTP contracts, idempotency, errors, and authorization | COL-002 |
| COL-004 | Replayable WebSocket hub and event reducer | COL-001, COL-003 |
| COL-005 | Static Chat shell, conversation rail, message list, and composer | Contract prototype |
| COL-006 | Agent-profile derivation from Inventory, roles, and provider config | COL-002 |
| COL-007 | Extract asynchronous direct-run handle and structured result | Runner tests |
| COL-008 | Durable turn worker, leases, serialization, stop, and recovery | COL-001, COL-006, COL-007 |
| COL-009 | DM activation, progress, durable agent reply, and Agent Monitor link | COL-004, COL-005, COL-008 |
| COL-010 | Context provider registry and manifest assembly | COL-002 |
| COL-011 | Project, Session, Memory, and Inventory context providers | COL-010 |
| COL-012 | Fuzzy context picker, chips, What the agent received | COL-005, COL-011 |
| COL-013 | Attach to chat actions in initial existing views | COL-012 |
| COL-014 | Existing Chat importer and compatibility mode | COL-002, COL-006 |
| COL-015 | Channels, group DMs, threads, mentions, and reactions | COL-003, COL-005, COL-009 |
| COL-016 | Multi-agent activation, per-agent queues, teams, and loop prevention | COL-015 |
| COL-017 | Preflight capability policy and durable approvals | COL-008, policy spike |
| COL-018 | Behavior, Board, Harness, and Terminal context and backlinks | COL-010, COL-013 |
| COL-019 | Causality chain and influence findings | COL-008, COL-018 |
| COL-020 | Playwright DM, group, reconnect, approval, and mobile suite | Incremental |
| COL-021 | Retention, backup, export, integrity, and performance tests | Core stable |
| COL-022 | Inbound/outbound adapter bridge with durable claims/receipts; Telegram polling/send worker with Chat health status | Local release stable |

The first reviewable milestone is COL-001 through COL-009. The first useful
product milestone adds COL-010 through COL-014. Channels and multi-agent rooms
follow after the one-agent path is stable, but their schema and UI contracts are
defined from the start.

### Required technical spikes

Run these during Phase 0 and record the results in the repository:

1. Claude, Codex, and Kimi output modes: final-response extraction, session ID,
   cancellation, and permission events.
2. Approval enforcement: determine what each provider exposes and which actions
   require an MCP proxy or sandbox broker.
3. Runner ownership: process handles, tracker integration, PID fingerprint, and
   restart behavior.
4. WebSocket replay: validate ordering and reconnect with two browser tabs.
5. SQLite concurrency: simultaneous message append, turn claim, and FTS search.
6. Context sizing: representative Session, Memory, Inventory, trace, and diff
   attachments against model limits.
7. Current Chat import: real fixture with messages, files, model overrides, and
   missing binaries.

A spike is complete only when it produces a small test or fixture and a recorded
decision. Prototype code that will not ship should remain isolated.

### Definition of ready for implementation

The first vertical slice is ready when all of the following are settled:

- [ ] TD-01 through TD-10 have an accepted contract.
- [ ] Database schema v1 and migration test are reviewed.
- [ ] HTTP and WebSocket examples cover success, replay, and errors.
- [ ] Direct-run extraction has a passing provider fixture for at least Claude,
  Codex, and Kimi, or an explicit unsupported result.
- [ ] The final-response extraction rule is known for each supported tool.
- [ ] Restart and cancellation semantics are documented and tested.
- [ ] Context provider and manifest interfaces are accepted.
- [ ] Preflight approval policy is separated from future mid-run interception.
- [ ] DM desktop and mobile prototype passes layout review.
- [ ] Legacy Chat migration fixture imports idempotently.
- [ ] Feature flag and rollback behavior are defined.
- [ ] COL-001 through COL-009 are small enough for independent review.

### Decisions safe to defer

The following do not block the local collaboration release:

- Nostr event compatibility or cryptographic signing.
- Redis, Postgres, or multi-node fan-out.
- Multiple communities or hosted tenant isolation.
- Multiple human accounts.
- Voice and video.
- Telegram, Signal, or other external delivery.
- Agent-to-agent delegation beyond explicit local teams.
- Token-by-token assistant streaming.
- Long-term analytics materialization.
- End-to-end encryption.

These should not shape the first implementation beyond stable IDs, versioned
events, explicit membership, and adapter-friendly external mapping fields.

## Implementation Plan

Each phase should be independently testable and committed without broad unrelated
refactoring.

### Phase 0: Contract and prototypes

- [ ] Finalize vocabulary: conversation, channel, thread, message, agent, turn,
  run, session, trace, finding, and artifact.
- [ ] Prototype the three-region desktop layout and mobile conversation flow with
  static data.
- [ ] Validate the composer, context picker, approval block, and active-turn row
  using long names, long paths, multiple agents, and narrow viewports.
- [ ] Define the `TurnExecutor`, context resolver, and policy interfaces against
  current runner, behavior, and terminal APIs.
- [ ] Decide whether threads are explicit rows from the first release or derived
  from root-message relationships behind the same API.

Exit criteria: the primary DM, group mention, approval, and artifact workflows are
usable in the prototype without exposing provider-level configuration by default.

### Phase 1: Durable local collaboration core

- [x] Add `internal/collaboration` models, SQLite migrations, projections, event
  append, and transactional operations.
- [x] Add actors, agent profiles, conversations, memberships, threads, messages,
  replies, reactions, context references, and read positions.
- [x] Enable WAL, foreign keys, busy timeout, database integrity checks, and clean
  shutdown through the server-owned lifecycle.
- [x] Add permission-aware conversation and message queries.
- [x] Add FTS for messages and conversation metadata.
- [x] Add unit tests for migrations, membership isolation, reply integrity,
  idempotency, edits, deletion, pagination, and FTS authorization.

Exit criteria: persistent conversations can be created, queried, searched, and
reopened after restart without running an agent.

### Phase 2: Live conversation UI

- [x] Add collaboration HTTP handlers and the replayable WebSocket event stream.
- [x] Build the conversation rail, channel header, message list, thread view,
  composer, unread state, and responsive drawers.
- [x] Add channel, DM, and group-DM creation with agent member selection.
- [x] Add mention completion, replies, reactions, editing, and soft deletion.
- [x] Add optimistic message creation reconciled by event ID.
- [x] Add reconnect, offline, empty, loading, unauthorized, and unavailable
  states without losing a draft.
- [x] Persist per-conversation drafts and last-read position locally.
- [ ] Add component and Playwright tests for desktop and mobile workflows.

Exit criteria: two browser tabs remain synchronized, reload preserves position,
and the conversation UI is useful before agent execution is connected.

### Phase 3: Agent identity, activation, and replies

- [x] Expose configured Claude, Codex, Kimi, and other runnable tools as stable
  agent profiles with availability and defaults.
- [x] Implement DM, mention, reply, Ask agent, and linked-agent activation rules; channels and groups can opt linked agents into an explicit “Always watch” mode while mentions and replies remain the default.
- [x] Add durable `AgentTurn` queue and state transitions.
- [x] Implement per-`(conversation, agent)` serialization, cancellation,
  idempotency, bounded concurrency, and loop prevention.
- [x] Add the `TurnExecutor` adapter over the current Harness and runner.
- [x] Translate tracker state, logs, costs, sessions, and completion into turn
  events and normal agent-authored response messages.
- [x] Add eye/claimed reaction, durable activity history, stop, retry, Open in Agent Monitor actions, and estimated session cost/session links. Live provider-native tool-call activity and provider token evidence are projected into the originating thread; provider-native retry continuation is now available when a correlated session exists; mid-tool approval continuation and usage-based billing remain pending.
- [ ] Remove the global synchronous lock from the current Chat request path.
- [ ] Add tests for simultaneous DMs, several agents in one channel, queued
  messages, provider failures, process crashes, cancellation, and restart recovery.

Exit criteria: a user can mention Claude, Codex, or Kimi, navigate away, and later
find its durable response and complete run evidence in the original thread.

### Phase 4: Typed context and cross-feature flow

- [x] Add one fuzzy context picker with Recent, Search, Inventory, and History
  across projects, sessions, transcripts, traces, findings, paths, domains,
  tools, models, MCP servers, costs, tasks, jobs, runs, terminals, and artifacts.
- [x] Add Attach to chat from Dashboard, Sessions, Behavior, Memory, Inventory,
  Agents, Harness, Boards, Scheduler, Costs, and Terminal where meaningful.
- [ ] Keep all existing views and routes independently usable; do not move their
  full workflows into the Chat inspector.
- [x] Resolve context server-side against current local read models and persist an
  inspectable context manifest for every turn. Stale references remain visible but
  are excluded from provider execution.
- [x] Enforce token budgets, sensitivity labels, authorization, truncation, and
  immutable display snapshots.
- [x] Add backlinks from runs, findings, sessions, tasks, and terminals to their
  originating thread.
- [x] Preserve route filters and return location when opening specialized views.
- [ ] Add tests for stale references, removed access, remote sessions, sensitive
  paths, private conversations, and context-budget overflow.

Exit criteria: investigation can move from a Behavior finding into a thread, into
an agent run, and back to the exact trace without copying identifiers manually.

### Phase 5: Approvals, policy, and causality

- [x] Add agent and channel capability policies with conservative defaults; durable conversation policies now gate activation and expose the decision in Chat.
- [x] Add durable approval requests and retry-safe resume handoffs. Provider-native
  mid-tool suspension remains explicitly out of scope until the execution
  boundary can enforce it.
- [x] Provide approve-once and bounded conversation grants with expiry, visible
  active-grant status, and audit events; deny decisions remain explicit.
- [ ] Add exact-action/channel rules, editable scope, and provider-native mid-tool
  interception rather than only preflight approval.
- [ ] Integrate write, network, GitHub, sensitive-read, secret-use, merge, push,
  terminal, and destructive-action gates.
- [x] Connect trigger message, context manifest, run, provider session, tool calls,
  resources, external domains, artifacts, and response in a redacted causality
  reference and threaded artifact; cross-session graph aggregation remains pending.
- [x] Add influence findings for external-input-to-sensitive-read and
  sensitive-read-to-external-output sequences, with confidence and evidence;
  both findings explicitly describe temporal correlation rather than proven causation.
- [ ] Add approval timeout, server restart, stale decision, duplicate decision,
  and revoked-policy tests.

Exit criteria: risky work pauses and resumes reliably in the thread, and Behavior
can explain the complete chain from request to sensitive or external action.

### Phase 6: Structured work and automation

- [x] Convert a message or thread into a board task with context and backlinks; Chat now exposes a thread-level Planner task dialog and durable board-task artifact.
- [x] Post board, acceptance, review, diff, merge, and GitHub outcomes into the
  originating thread. Board status, diff, merge, acceptance, review, and GitHub
  webhook outcomes are shipped.
  Board status transitions for Chat-created tasks are now projected as durable replies and Planner artifacts. Diff and merge actions now emit linked Planner outcome replies and Agent Monitor artifacts as well; acceptance and reviewer outcomes arrive from runner lifecycle events, and GitHub webhook outcomes arrive as source-attributed threaded replies with local Planner links.
- [x] Let Scheduler post prompts and results into channels; jobs can target a durable Chat conversation and emit redacted prompt/result thread messages with scheduler-run artifacts.
- [x] Add explicit message, human-reaction, schedule, GitHub webhook, and
  Behavior finding watcher rules for channels and groups; watcher event-type
  filters for message, reaction, schedule, webhook, and finding triggers are
  shipped. Richer expression/predicate filters remain queued for the automation slice.
- [ ] Add team profiles and bounded parallel activation with cost previews.
- [ ] Add agent-to-agent delegation with provenance and hop limits.
- [ ] Add cross-model review flows that preserve separate runs and evidence.

Exit criteria: chat can initiate and observe structured tasks without making the
board or scheduler redundant.

### Phase 7: External adapters and hardening

- [x] Add the authenticated inbound adapter bridge with external-ID deduplication
  and normal Chat watcher activation.
- [x] Add durable adapter-to-conversation mappings and a protected outbound
  message outbox for adapter workers, including leases, attempts, stale-claim
  recovery, and delivery receipts.
- [ ] Define the complete adapter interface for receive, send, react, typing, approval
  controls, threads, and delivery receipts.
- [x] Define the adapter-neutral attachment contract: bounded inbound metadata with
  `remote` status, external identity, no client-supplied storage paths, and
  server-derived local download routes only for cleared local files. Chat renders
  remote metadata as non-downloadable cards and exposes ready local files through
  the protected attachment route.
- [x] Add Telegram as the first adapter using the proven `nono-agent` interaction
  vocabulary for polling, allowlists, typing, inbound threads, and outbox sends.
- [x] Mirror Telegram emoji/custom-emoji reactions into the durable reaction
  stream with allowlist checks and idempotent updates.
- [x] Preserve inbound Telegram photo/document metadata as typed external-media
  context references without exposing credentials or remote file URLs.
- [x] Route Telegram chats and forum topics to separate local conversations and
  return agent replies to the originating external topic.
- [x] Download Telegram files into a bounded quarantine and deliver cleared durable attachments through the outbox.
- [x] Add local multipart composer uploads with filename normalization, size limits, secret markers, and thread-visible download cards.
- [x] Add Telegram inline approval buttons for approve-once, bounded 24-hour
  conversation grants, and deny, with callback authorization and idempotency.
- [x] Add external ID mapping, retry, deduplication, delivery state, and
  echo-loop prevention for the transport-neutral bridge.
- [x] Add Telegram adapter-specific inbound/outbound rate limits with retry-safe polling and outbox backpressure.
- [x] Define the local attachment quarantine interface: durable Clear/Reject decisions, membership checks, status-change events, and Chat controls now gate reuse and adapter delivery.
- [x] Define the complete cross-adapter attachment interface for metadata, remote
  identity, quarantine/clear state, protected local routes, and outbox delivery
  projection. Remaining work is adapter-specific upload/download implementation.
- [ ] Add export, backup, restore, retention, archive, and store-integrity tools.
- [ ] Benchmark 10k, 100k, and 1M events before adding materialized views.
- [ ] Add load tests for slow WebSocket clients, event replay, queued turns, and
  agent progress fan-out.
- [ ] Complete accessibility, keyboard navigation, reduced-motion, and WCAG 2.1
  AA review.

Exit criteria: external conversations behave consistently with the web UI and do
not weaken local authorization, audit, or causality guarantees.

## Verification Strategy

### Backend

- Table-driven unit tests for every state transition and policy decision.
- SQLite migration tests from an empty store and every previous schema version.
- `httptest` contracts for valid, invalid, unauthorized, and unavailable states.
- Race tests for concurrent messages, turn claims, approvals, and shutdown.
- Provider fixtures for Claude, Codex, Kimi, and failure output.
- Restart tests proving queued, running, and waiting-approval recovery behavior.

### Frontend

- Unit tests for event reduction, optimistic reconciliation, mention parsing,
  context serialization, drafts, and route restoration.
- Component tests for composer, message variants, approval block, context picker,
  active-turn row, and artifact blocks.
- Playwright tests for DM, group mention, multi-agent replies, stop/retry,
  approval, reload/reconnect, deep links, mobile drawers, and keyboard use.
- Screenshot checks at desktop and mobile sizes for long paths, long agent names,
  many context chips, errors, and simultaneous turns.

### Required quality gate

```text
go test ./...
go vet ./...
frontend lint
frontend unit tests
frontend production build
Playwright collaboration smoke suite
```

## Success Measures

- A new user can create an agent DM and receive a response without configuring a
  provider or model in the composer.
- A user can attach an existing finding or session in fewer than three actions.
- Every agent response can be traced to its triggering message and run.
- Every risky tool action has an explicit policy or approval decision.
- Navigating away or refreshing does not lose messages, progress, approvals, or
  agent responses.
- Three or more conversations and agent turns can remain active concurrently.
- Group channels do not create accidental agent loops or uncontrolled fan-out.
- The common conversation view remains readable without opening logs or Behavior.
- Advanced execution evidence remains available within one click.

## Recommended First Release

The first release should be deliberately complete rather than broad:

1. Local channels, threads, and one-agent DMs.
2. Stable Claude, Codex, and Kimi identities backed by current runner defaults.
3. Mention and DM activation with a durable agent-turn queue.
4. Eye acknowledgement, typing, compact progress, stop, retry, and normal agent
   replies in the thread.
5. Project, session, finding, trace, board-task, Inventory capability, and
   selected Memory or history context through the same fuzzy picker.
6. Approval for writes, network, GitHub mutations, and sensitive reads.
7. Links to Agent Monitor, Behavior, diff, cost, board task, and web terminal.
8. Responsive desktop and mobile UI with drafts, unread state, and reconnect.

Defer external adapters, teams, agent delegation, broad workflow rules, and signed
events until this flow feels dependable and effortless.

## Product Decision

VibeCockpit should adopt the useful principle from Buzz that humans and agents
share one durable communication surface, while keeping VibeCockpit's distinctive
strength: it can observe, resume, control, and explain agent work across existing
tools on local and remote machines.

The collaboration layer is therefore not a separate chat product. It is the
human-facing control and decision surface for the capabilities VibeCockpit
already has.
