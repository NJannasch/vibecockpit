# VibeCockpit Collaboration Concept

Status: draft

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

The user can allow once, allow for this turn, allow for this channel policy, deny,
or edit the proposed scope. Approval resumes the same run. The decision and its
scope are audited and remain linked to the triggering message.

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

Approval scope options should be constrained and understandable:

- Allow once.
- Allow for this turn.
- Allow this exact action for this channel.
- Deny.
- Edit scope.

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

- [ ] Add `internal/collaboration` models, SQLite migrations, projections, event
  append, and transactional operations.
- [ ] Add actors, agent profiles, conversations, memberships, threads, messages,
  replies, reactions, context references, and read positions.
- [ ] Enable WAL, foreign keys, busy timeout, database integrity checks, and clean
  shutdown through the server-owned lifecycle.
- [ ] Add permission-aware conversation and message queries.
- [ ] Add FTS for messages and conversation metadata.
- [ ] Add unit tests for migrations, membership isolation, reply integrity,
  idempotency, edits, deletion, pagination, and FTS authorization.

Exit criteria: persistent conversations can be created, queried, searched, and
reopened after restart without running an agent.

### Phase 2: Live conversation UI

- [ ] Add collaboration HTTP handlers and the replayable WebSocket event stream.
- [ ] Build the conversation rail, channel header, message list, thread view,
  composer, unread state, and responsive drawers.
- [ ] Add channel, DM, and group-DM creation with agent member selection.
- [ ] Add mention completion, replies, reactions, editing, and soft deletion.
- [ ] Add optimistic message creation reconciled by event ID.
- [ ] Add reconnect, offline, empty, loading, unauthorized, and unavailable
  states without losing a draft.
- [ ] Persist per-conversation drafts and last-read position locally.
- [ ] Add component and Playwright tests for desktop and mobile workflows.

Exit criteria: two browser tabs remain synchronized, reload preserves position,
and the conversation UI is useful before agent execution is connected.

### Phase 3: Agent identity, activation, and replies

- [ ] Expose configured Claude, Codex, Kimi, and other runnable tools as stable
  agent profiles with availability and defaults.
- [ ] Implement DM, mention, reply, Ask agent, and team activation rules.
- [ ] Add durable `AgentTurn` queue and state transitions.
- [ ] Implement per-`(conversation, agent)` serialization, cancellation,
  idempotency, bounded concurrency, and loop prevention.
- [ ] Add the `TurnExecutor` adapter over the current Harness and runner.
- [ ] Translate tracker state, logs, costs, sessions, and completion into turn
  events and normal agent-authored response messages.
- [ ] Add eye/claimed reaction, typing, summarized progress, stop, retry, and Open
  in Agent Monitor actions.
- [ ] Remove the global synchronous lock from the current Chat request path.
- [ ] Add tests for simultaneous DMs, several agents in one channel, queued
  messages, provider failures, process crashes, cancellation, and restart recovery.

Exit criteria: a user can mention Claude, Codex, or Kimi, navigate away, and later
find its durable response and complete run evidence in the original thread.

### Phase 4: Typed context and cross-feature flow

- [ ] Add one fuzzy context picker with Recent, Search, Inventory, and History
  across projects, sessions, transcripts, traces, findings, paths, domains,
  tools, models, MCP servers, costs, tasks, jobs, runs, terminals, and artifacts.
- [ ] Add Attach to chat from Dashboard, Sessions, Behavior, Memory, Inventory,
  Agents, Harness, Boards, Scheduler, Costs, and Terminal where meaningful.
- [ ] Keep all existing views and routes independently usable; do not move their
  full workflows into the Chat inspector.
- [ ] Resolve context server-side and persist an inspectable context manifest for
  every turn.
- [ ] Enforce token budgets, sensitivity labels, authorization, truncation, and
  immutable display snapshots.
- [ ] Add backlinks from runs, findings, sessions, tasks, and terminals to their
  originating thread.
- [ ] Preserve route filters and return location when opening specialized views.
- [ ] Add tests for stale references, removed access, remote sessions, sensitive
  paths, private conversations, and context-budget overflow.

Exit criteria: investigation can move from a Behavior finding into a thread, into
an agent run, and back to the exact trace without copying identifiers manually.

### Phase 5: Approvals, policy, and causality

- [ ] Add agent and channel capability policies with conservative defaults.
- [ ] Add durable approval requests and resumable turn execution.
- [ ] Provide allow-once, allow-turn, exact channel rule, edit-scope, and deny
  decisions with expiry and audit records.
- [ ] Integrate write, network, GitHub, sensitive-read, secret-use, merge, push,
  terminal, and destructive-action gates.
- [ ] Connect trigger message, context manifest, run, provider session, tool calls,
  resources, external domains, artifacts, and response in Behavior.
- [ ] Add influence findings for external-input-to-sensitive-read and
  sensitive-read-to-external-output sequences, with confidence and evidence.
- [ ] Add approval timeout, server restart, stale decision, duplicate decision,
  and revoked-policy tests.

Exit criteria: risky work pauses and resumes reliably in the thread, and Behavior
can explain the complete chain from request to sensitive or external action.

### Phase 6: Structured work and automation

- [ ] Convert a message or thread into a board task with context and backlinks.
- [ ] Post board, acceptance, review, diff, merge, and GitHub outcomes into the
  originating thread.
- [ ] Let Scheduler post prompts and results into channels.
- [ ] Add explicit watcher rules for message, reaction, finding, schedule, and
  webhook triggers.
- [ ] Add team profiles and bounded parallel activation with cost previews.
- [ ] Add agent-to-agent delegation with provenance and hop limits.
- [ ] Add cross-model review flows that preserve separate runs and evidence.

Exit criteria: chat can initiate and observe structured tasks without making the
board or scheduler redundant.

### Phase 7: External adapters and hardening

- [ ] Define the adapter interface for receive, send, react, typing, approval
  controls, threads, attachments, and delivery receipts.
- [ ] Add Telegram as the first adapter using the proven `nono-agent` interaction
  vocabulary.
- [ ] Add external ID mapping, retry, deduplication, delivery state, rate limits,
  attachment quarantine, and echo-loop prevention.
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
