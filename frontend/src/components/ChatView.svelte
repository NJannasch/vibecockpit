<script>
  import { onMount, onDestroy } from "svelte";
  import { modelsForTool as pickModels } from "../lib/models.js";
  import { requestJSON, JSON_HEADERS } from "../lib/api/request.js";

  let chats = $state([]);
  let durableConversations = $state([]);
  let discoverableChats = $state([]);
  let collaborationProfiles = $state([]);
  let adapterStatuses = $state([]);
  let durableConversationIDs = $state(new Set());
  let durableMode = $state(false);
  let activeChat = $state(null);
  let sending = $state(false);
  let messageInput = $state("");
  let msgTool = $state("");
  let msgModel = $state("");
  let resumeSessionID = $state("");
  let chatFiles = $state([]);
  let showFiles = $state(false);
  let viewingFile = $state(null);
  let showNewChat = $state(false);
  let newChatForm = $state({ name: "", kind: "dm", visibility: "private", tool: "claude", model: "", project: "", topic: "", mcpServers: "vibecockpit" });
  let linkedAgentTools = $state([]);
  let knownProjects = $state([]);
  let modelsByProvider = $state({});
  let allModels = $state([]);
  let runnableTools = $state([]);
  let messagesEnd = $state();
  let turnPollTimer = $state(null);
  let contextOpen = $state(false);
  let contextQuery = $state("");
  let pendingContext = $state(null);
  let contextCandidates = $state([]);
  let threadBacklinks = $state([]);
  let attachedContext = $state([]);
  let selectedFiles = $state([]);
  let attachmentInput = $state();
  let replyTo = $state(null);
  let activeThreadID = $state("");
  let contextSearching = $state(false);
  let approvalReason = $state("");
  let requestedCapabilities = $state([]);
  let policyOpen = $state(false);
  let policyBusy = $state(false);
  let policyError = $state("");
  let boardOptions = $state([]);
  let taskOpen = $state(false);
  let taskBusy = $state(false);
  let taskError = $state("");
  let taskForm = $state({ board: "", title: "", priority: "medium", description: "", tool: "", model: "" });
  let approvalBusy = $state({});
  let attachmentBusy = $state({});
  let editingMessage = $state(null);
  let mentionQuery = $state(null);
  let memberPickerOpen = $state(false);
  let memberBusy = $state(false);
  let memberError = $state("");
  let editInput = $state("");
  let lifecycleBusy = $state({});
  let revisionsByMessage = $state({});
  let draftSaveTimer = $state(null);
  let collaborationSocket = $state(null);
  let collaborationReconnectTimer = $state(null);
  let collaborationStreamID = $state("");
  let collaborationLastSequence = $state(0);
  let collaborationConnection = $state("offline");
  let chatSearchQuery = $state("");
  let chatSearchResults = $state([]);
  let mobileSidebarOpen = $state(false);
  let chatSearchSearching = $state(false);
  let chatSearchTimer = $state(null);
  let channelChats = $derived(chats.filter(chat => chat.kind === "channel"));
  let groupChats = $derived(chats.filter(chat => chat.kind === "group"));
  let directChats = $derived(chats.filter(chat => chat.kind !== "channel" && chat.kind !== "group"));

  async function loadTools() {
    try {
      runnableTools = await requestJSON("/api/tools", {}, "Tool list is unavailable");
    } catch { /* ignored */ }
  }

  function isDurableChat(id) {
    return durableConversationIDs.has(id);
  }

  function availableAgents() {
    if (collaborationProfiles.length) {
      return collaborationProfiles.filter(p => p.available !== false).map(p => ({ id: p.id, name: p.id, installed: p.available !== false }));
    }
    return runnableTools.filter(t => t.installed).map(t => ({ id: t.id, name: t.name, installed: true }));
  }

  function agentCount(chat) {
    return chat.agentCount ?? chat.agentTools?.length ?? 1;
  }

  function messageCount(chat) {
    return chat.messageCount ?? chat.messages?.length ?? 0;
  }

  function visibilityLabel(chat) {
    if (chat?.kind === "dm") return "private";
    return chat?.visibility === "open" ? "open" : "private";
  }

  function approvalLabel(approval) {
    if (approval?.state === "pending") return "Approval needed";
    if (approval?.state === "approved" && approval?.resumeState === "starting") return "Approved - resuming";
    if (approval?.state === "approved" && approval?.resumeState === "resumed") return "Approved - agent resumed";
    if (approval?.state === "approved" && approval?.resumeState === "failed") return "Approved - resume failed";
    return `Approval ${approval?.state || "unknown"}`;
  }

  function approvalCanRetry(approval) {
    return approval?.state === "approved" && approval?.resumeState === "failed";
  }

  function approvalScopeLabel(scope) {
    return scope === "conversation" ? "conversation access · 24h" : "this request only";
  }

  function approvalActionLabel(approval) {
    const parts = [];
    if (approval?.tool) parts.push(approval.tool);
    if (approval?.model) parts.push(approval.model);
    if (approval?.tools?.length) parts.push(approval.tools.join(" + "));
    return parts.length ? `execution: ${parts.join(" · ")}` : "execution profile not specified";
  }

  function grantActionLabel(grant) {
    return grant?.actionKey ? "exact execution profile" : "legacy capability scope";
  }

  function visibilityIcon(chat) {
    if (chat?.kind === "dm") return "@";
    if (chat?.visibility === "open") return chat.kind === "group" ? "◉" : "#";
    return "🔒";
  }

  function messageActorLabel(message, fallback = "Agent") {
    if (!message) return "You";
    if (message.externalSource && !["github", "review", "planner", "scheduler", "finding", "reaction"].includes(String(message.externalSource).toLowerCase())) {
      return messageSourceLabel(message);
    }
    if (message.role === "user") return "You";
    if (message.externalSource === "github") return "GitHub";
    if (message.externalSource === "review") return "Reviewer";
    if (message.externalSource === "planner") return "Planner";
    if (message.externalSource === "scheduler") return "Scheduler";
    if (message.externalSource === "finding") return "Behavior";
    if (message.externalSource === "reaction") return "Reaction";
    if (message.externalSource === "finding") return "Behavior";
    if (message.externalSource === "reaction") return "Reaction";
    return message.tool || fallback || "Agent";
  }

  function messageSourceLabel(message) {
    const source = String(message?.externalSource || "").toLowerCase();
    if (source === "github") return "GitHub";
    if (source === "review") return "Reviewer";
    if (source === "planner") return "Planner";
    if (source === "scheduler") return "Scheduler";
    if (source === "finding") return "Behavior";
    if (source === "reaction") return "Reaction";
    return source ? source.replace(/[-_]+/g, " ") : "";
  }

  function normalizeDurable(data) {
    const conversation = data.conversation || {};
    const turns = data.turns || [];
    const manifests = data.contextManifests || [];
    const artifacts = data.artifacts || [];
    const artifactsByMessage = new Map();
    for (const artifact of artifacts) {
      const current = artifactsByMessage.get(artifact.messageId) || [];
      artifactsByMessage.set(artifact.messageId, [...current, artifact]);
    }
    const manifestsByMessage = new Map();
    for (const manifest of manifests) {
      const current = manifestsByMessage.get(manifest.messageId) || [];
      manifestsByMessage.set(manifest.messageId, [...current, manifest]);
    }
    const turnByMessage = new Map(turns.map(turn => [turn.messageId, turn]));
    const turnByID = new Map(turns.map(turn => [turn.id, turn]));
    const agentTools = [...new Set((data.members || []).filter(member => member.actorId?.startsWith("agent-")).map(member => member.actorId.slice(6)))];
    const messages = (data.messages || []).map(message => {
      const turn = turnByID.get(message.agentTurnId) || turnByMessage.get(message.id);
      const isAgent = message.actorKind === "agent" || message.actorKind === "system";
      const receivedContext = (manifestsByMessage.get(message.id) || []).flatMap(manifest => (manifest.items || []).map(item => ({ ...item, agent: turnByID.get(manifest.turnId)?.provider || "agent" })));
      return { ...message, role: isAgent ? "assistant" : "user", timestamp: message.createdAt, tool: turn?.provider || (isAgent ? (message.actorKind === "system" ? "Scheduler" : message.actorId?.replace(/^agent-/, "")) : ""), model: turn?.model || "", receivedContext, artifacts: artifactsByMessage.get(message.id) || [] };
    });
    return { ...conversation, source: "collaboration", messages, members: data.members || [], approvals: data.approvals || [], approvalGrants: data.approvalGrants || [], contextManifests: manifests, artifacts, agentTools, tool: agentTools[0] || "claude", model: turns[0]?.model || "", activeTurns: turns.map(turn => ({ ...turn, tool: turn.provider })), mcpServers: ["vibecockpit"] };
  }

  async function loadDurable() {
    try {
      collaborationProfiles = await requestJSON("/api/collaboration/profiles", {}, "Agent profiles are unavailable");
      durableConversations = await requestJSON("/api/collaboration/conversations", {}, "Conversation list is unavailable");
      discoverableChats = await requestJSON("/api/collaboration/discoverable", {}, "Discoverable channels are unavailable");
      try { adapterStatuses = await requestJSON("/api/collaboration/adapters", {}, "Adapter status is unavailable"); } catch { adapterStatuses = []; }
      durableConversationIDs = new Set(durableConversations.map(c => c.id));
    } catch {
      collaborationProfiles = [];
      durableConversations = [];
      discoverableChats = [];
      durableConversationIDs = new Set();
    }
  }

  async function loadSessionData() {
    try {
      const sessions = await requestJSON("/api/sessions", {}, "Session list is unavailable");
      const seen = new Map();
      const provModels = {};
      const allM = new Set();
      for (const s of sessions) {
        if (s.projectPath && !seen.has(s.projectPath)) seen.set(s.projectPath, s.projectName || s.projectPath.split("/").pop());
        if (s.model && s.provider) {
          if (!provModels[s.provider]) provModels[s.provider] = new Set();
          provModels[s.provider].add(s.model);
          allM.add(s.model);
        }
      }
      knownProjects = [...seen.entries()].map(([path, name]) => ({ path, name })).sort((a, b) => a.name.localeCompare(b.name));
      modelsByProvider = Object.fromEntries(Object.entries(provModels).map(([k, v]) => [k, [...v].sort()]));
      allModels = [...allM].sort();
    } catch { /* ignore */ }
  }

  function modelsForTool(tool) {
    return pickModels(modelsByProvider, allModels, tool);
  }

  function contextKey(ref) {
    return `${ref.kind}:${ref.id || ref.label}`;
  }

  function attachContext(ref) {
    if (!ref || attachedContext.some(existing => contextKey(existing) === contextKey(ref))) return;
    attachedContext = [...attachedContext, ref];
  }

  function threadRootID(threadID) {
    if (!threadID) return "";
    return activeChat?.threads?.find(thread => thread.id === threadID)?.rootMessageId || threadID;
  }

  function threadIDFor(message) {
    return message?.threadId || message?.id || "";
  }

  function threadRootMessage(threadID = activeThreadID) {
    const rootID = threadRootID(threadID);
    return activeChat?.messages?.find(message => message.id === rootID) || null;
  }

  function threadReplies(threadID = activeThreadID) {
    if (!threadID) return [];
    return (activeChat?.messages || []).filter(message => message.threadId === threadID).sort((a, b) => String(a.createdAt || a.timestamp).localeCompare(String(b.createdAt || b.timestamp)));
  }

  function threadReplyCount(message) {
    const threadID = threadIDFor(message);
    return threadID ? threadReplies(threadID).length : 0;
  }

  function isMainMessage(message) {
    if (!message.threadId) return true;
    return message.id === threadRootID(message.threadId);
  }

  async function loadThreadBacklinks(threadID) {
    if (!durableMode || !activeChat || !threadID) {
      threadBacklinks = [];
      return;
    }
    const root = activeChat.messages?.find(message => message.id === threadRootID(threadID));
    const refs = (root?.context || []).filter(ref => ref.kind && (ref.entityId || ref.id));
    if (!refs.length) {
      threadBacklinks = [];
      return;
    }
    const responses = await Promise.all(refs.map(async ref => {
      const entityID = ref.entityId || ref.id;
      try {
        const data = await requestJSON("/api/collaboration/backlinks?kind=" + encodeURIComponent(ref.kind) + "&id=" + encodeURIComponent(entityID) + "&limit=12", {}, "Backlinks are unavailable");
        return data.backlinks || [];
      } catch {
        return [];
      }
    }));
    const seen = new Set();
    threadBacklinks = responses.flat().filter(backlink => {
      if (seen.has(backlink.id)) return false;
      seen.add(backlink.id);
      return true;
    }).slice(0, 24);
  }

  async function openBacklink(backlink) {
    if (!backlink?.conversationId) return;
    if (activeChat?.id !== backlink.conversationId) {
      await selectChat(backlink.conversationId);
    }
    activeThreadID = backlink.threadId || backlink.messageId || "";
    await loadThreadBacklinks(activeThreadID);
  }

  function openThread(message) {
    const threadID = threadIDFor(message);
    if (!threadID) return;
    activeThreadID = threadID;
    void loadThreadBacklinks(threadID);
  }

  function setReplyTo(message) {
    replyTo = message;
    activeThreadID = threadIDFor(message);
    void loadThreadBacklinks(activeThreadID);
    setTimeout(() => document.querySelector(".chat-input")?.focus(), 0);
  }

  function closeThread() {
    activeThreadID = "";
    replyTo = null;
    threadBacklinks = [];
  }

  function clearReply() {
    replyTo = null;
  }

  function removeContext(ref) {
    const key = contextKey(ref);
    attachedContext = attachedContext.filter(existing => contextKey(existing) !== key);
  }
  function openArtifact(artifact) {
    openContextRef({ route: artifact?.route });
  }

  async function openTaskCreator() {
    const root = threadRootMessage();
    if (!durableMode || !root) return;
    taskError = "";
    try {
      boardOptions = await requestJSON("/api/boards", {}, "Boards are unavailable");
      if (!taskForm.board && boardOptions.length) taskForm = { ...taskForm, board: boardOptions[0].name };
      taskForm = { ...taskForm, title: taskForm.title || (root.content || "").split("\n")[0].slice(0, 120), description: taskForm.description || root.content || "" };
      taskOpen = true;
    } catch (error) {
      taskError = error.message;
    }
  }

  async function createTaskFromThread() {
    const root = threadRootMessage();
    if (!root || taskBusy || !taskForm.board || !taskForm.title.trim()) return;
    taskBusy = true;
    taskError = "";
    try {
      const endpoint = "/api/collaboration/conversations/" + encodeURIComponent(activeChat.id) + "/messages/" + encodeURIComponent(root.id) + "/task";
      await requestJSON(endpoint, { method: "POST", headers: JSON_HEADERS, body: JSON.stringify(taskForm) }, "Task could not be created");
      taskOpen = false;
      taskForm = { ...taskForm, title: "", description: "" };
      activeChat = await fetchChat(activeChat.id);
    } catch (error) {
      taskError = error.message;
    } finally {
      taskBusy = false;
    }
  }

  function openContextRef(ref) {
    const route = String(ref?.route || "");
    if (!route.startsWith("/") || route.startsWith("//")) return;
    history.pushState({}, "", route);
    window.dispatchEvent(new PopStateEvent("popstate"));
  }

  async function searchContext() {
    const query = contextQuery.trim();
    contextSearching = true;
    try {
      const data = await requestJSON(`/api/collaboration/context/search?q=${encodeURIComponent(query)}&limit=24`, {}, "Context search is unavailable");
      contextCandidates = (data.results || []).map(ref => ({
        ...ref,
        id: ref.id || ref.entityId,
        entityId: ref.entityId || ref.id,
      }));
    } catch {
      contextCandidates = [];
    } finally {
      contextSearching = false;
    }
  }

  async function attachInventory() {
    try {
      const inv = await requestJSON("/api/inventory", {}, "Inventory is unavailable");
      attachContext({
        kind: "inventory", id: "current", label: "Current inventory", route: "/inventory",
        snapshot: `${inv.tools?.length || 0} tools, ${inv.models?.length || 0} models, ${inv.mcpServers?.length || 0} MCP servers, ${inv.sensitiveFiles?.length || 0} sensitive files detected.`,
      });
    } catch { /* keep the picker open */ }
  }

  async function attachBehavior() {
    try {
      const summary = await requestJSON("/api/behavior/summary", {}, "Behavior analysis is unavailable");
      attachContext({
        kind: "behavior", id: "summary", label: "Behavior analysis", route: "/behavior",
        snapshot: `${summary.sessions || 0} sessions, ${summary.toolCalls || 0} tool calls, ${summary.uniqueTools || 0} tools, ${summary.findings || 0} findings, ${summary.errors || 0} errors.`,
      });
    } catch { /* keep the picker open */ }
  }

  async function searchHistory() {
    const query = contextQuery.trim();
    if (!query) return;
    contextSearching = true;
    try {
      const hits = await requestJSON(`/api/collaboration/search?q=${encodeURIComponent(query)}&limit=12`, {}, "Conversation history is unavailable");
      contextCandidates = hits.map(hit => ({
        kind: "conversation", id: hit.id, label: `Conversation · ${hit.conversationId?.slice(0, 12) || "room"}`,
        route: `/chat?conversation=${encodeURIComponent(hit.conversationId || "")}`, snapshot: hit.content || "",
      }));
    } catch {
      contextCandidates = [];
    } finally {
      contextSearching = false;
    }
  }

  async function loadChats() {
    try {
      const legacyChats = await requestJSON("/api/chats", {}, "Chat list is unavailable");
      await loadDurable();
      const durableChats = durableConversations.map(c => ({ ...c, source: "collaboration", messages: [], agentTools: [] }));
      chats = [...durableChats, ...legacyChats.filter(c => !isDurableChat(c.id))];
    } catch { /* ignore */ }
      const params = new URLSearchParams(window.location.search);
      const conversationID = params.get("conversation") || "";
      if (conversationID && durableConversationIDs.has(conversationID)) {
        await selectChat(conversationID);
      }
  }

  async function fetchChat(id) {
    if (isDurableChat(id)) {
      const data = await requestJSON(`/api/collaboration/conversations/${encodeURIComponent(id)}`, {}, "Conversation is unavailable");
      return normalizeDurable(data);
    }
    return requestJSON(`/api/chats/${encodeURIComponent(id)}`, {}, "Chat is unavailable");
  }
  function scheduleChatSearch() {
    if (chatSearchTimer) clearTimeout(chatSearchTimer);
    const query = chatSearchQuery.trim();
    if (!query) {
      chatSearchResults = [];
      chatSearchSearching = false;
      return;
    }
    chatSearchSearching = true;
    chatSearchTimer = setTimeout(() => {
      chatSearchTimer = null;
      void searchChats(query);
    }, 180);
  }

  async function searchChats(query = chatSearchQuery.trim()) {
    if (!query) return;
    try {
      const results = await requestJSON(`/api/collaboration/search?q=${encodeURIComponent(query)}&limit=24`, {}, "Conversation search is unavailable");
      if (chatSearchQuery.trim() === query) chatSearchResults = results || [];
    } catch {
      if (chatSearchQuery.trim() === query) chatSearchResults = [];
    } finally {
      if (chatSearchQuery.trim() === query) chatSearchSearching = false;
    }
  }

  async function openSearchResult(result) {
    if (!result?.conversationId) return;
    await selectChat(result.conversationId);
    const target = activeChat?.messages?.find(message => message.id === result.id);
    if (target) openThread(target);
    else {
      activeThreadID = result.threadId || result.id || "";
      void loadThreadBacklinks(activeThreadID);
    }
    chatSearchQuery = "";
    chatSearchResults = [];
  }

  async function selectChat(id) {
    contextOpen = false;
    if (activeChat?.id && isDurableChat(activeChat.id)) await persistDraft(activeChat.id);
    stopTurnWatch();
    closeCollaborationStream();
    collaborationLastSequence = 0;
    messageInput = "";
    attachedContext = [];
    replyTo = null;
    mobileSidebarOpen = false;
    memberPickerOpen = false;
    memberError = "";
    activeThreadID = "";
    threadBacklinks = [];
    approvalReason = "";
    mentionQuery = null;
    requestedCapabilities = [];
    try {
      durableMode = isDurableChat(id);
      activeChat = await fetchChat(id);
    } catch { /* ignore */ }
    viewingFile = null;
    if (durableMode) {
      chatFiles = [];
    } else {
      loadFiles(id);
    }
    if (durableMode) {
      await loadDurableDraft(id);
      await markConversationRead(activeChat?.latestSequence || 0, activeChat?.messages?.at(-1)?.id || "", id);
    }
    if (pendingContext) {
      attachContext(pendingContext);
      pendingContext = null;
      contextOpen = true;
    }
    if (durableMode && activeChat?.id === id) openCollaborationStream(id);
    if (hasActiveTurns(activeChat)) watchTurns(id);
    scrollToBottom();
  }

  async function loadDurableDraft(id) {
    try {
      const draft = await requestJSON(`/api/collaboration/conversations/${encodeURIComponent(id)}/draft`, {}, "Draft is unavailable");
      messageInput = draft.content || "";
      attachedContext = (draft.context || []).map(ref => ({ ...ref, id: ref.id || ref.entityId }));
      replyTo = draft.replyToId ? activeChat?.messages?.find(message => message.id === draft.replyToId) || null : null;
    } catch { /* a missing draft is equivalent to an empty composer */ }
  }

  async function persistDraft(id = activeChat?.id) {
    if (!id || !isDurableChat(id)) return;
    if (draftSaveTimer) {
      clearTimeout(draftSaveTimer);
      draftSaveTimer = null;
    }
    const refs = attachedContext.map(ref => ({ ...ref, entityId: ref.entityId || ref.id }));
    try {
      await requestJSON(`/api/collaboration/conversations/${encodeURIComponent(id)}/draft`, {
        method: "PUT", headers: JSON_HEADERS,
        body: JSON.stringify({ content: messageInput, threadId: replyTo?.threadId || replyTo?.id || "", replyToId: replyTo?.id || "", context: refs }),
      }, "Draft could not be saved");
    } catch { /* drafts are best effort and never block sending */ }
  }

  function scheduleDraftSave() {
    if (!activeChat || !durableMode) return;
    if (draftSaveTimer) clearTimeout(draftSaveTimer);
    draftSaveTimer = setTimeout(() => { draftSaveTimer = null; void persistDraft(activeChat.id); }, 350);
  }

  async function clearDurableDraft(id) {
    if (!id || !isDurableChat(id)) return;
    try {
      await requestJSON(`/api/collaboration/conversations/${encodeURIComponent(id)}/draft`, { method: "DELETE" }, "Draft could not be cleared");
    } catch { /* keep the sent message usable */ }
  }

  async function markConversationRead(sequence, messageID, id = activeChat?.id) {
    if (!id || !isDurableChat(id) || !sequence) return;
    try {
      await requestJSON(`/api/collaboration/conversations/${encodeURIComponent(id)}/read`, {
        method: "PUT", headers: JSON_HEADERS,
        body: JSON.stringify({ lastSequence: sequence, messageId: messageID }),
      }, "Read state could not be saved");
    } catch { /* unread state will reconcile on the next open */ }
  }

  function closeCollaborationStream() {
    if (collaborationReconnectTimer) {
      clearTimeout(collaborationReconnectTimer);
      collaborationReconnectTimer = null;
    }
    collaborationStreamID = "";
    collaborationConnection = "offline";
    if (collaborationSocket) {
      collaborationSocket.onclose = null;
      collaborationSocket.close();
      collaborationSocket = null;
    }
  }

  function collaborationStreamURL(id) {
    const protocol = location.protocol === "https:" ? "wss:" : "ws:";
    const params = new URLSearchParams({ conversationId: id });
    if (collaborationLastSequence > 0) params.set("after", String(collaborationLastSequence));
    return `${protocol}//${location.host}/api/collaboration/stream?${params}`;
  }

  async function applyCollaborationEvent(event, id) {
    if (!event || event.kind === "collaboration.error") return;
    if (Number.isFinite(event.sequence)) {
      if (event.sequence <= collaborationLastSequence) return;
      collaborationLastSequence = event.sequence;
      void markConversationRead(event.sequence, "", id);
    }
    if (event.conversationId !== id || !isDurableChat(id)) return;
    try {
      const latest = await fetchChat(id);
      if (activeChat?.id === id) {
        activeChat = latest;
        scrollToBottom();
      }
      await loadChats();
    } catch { /* reconnect or polling will reconcile the snapshot */ }
  }

  function openCollaborationStream(id) {
    if (!id || !durableMode || typeof WebSocket === "undefined") return;
    collaborationStreamID = id;
    collaborationConnection = "connecting";
    const socket = new WebSocket(collaborationStreamURL(id));
    collaborationSocket = socket;
    socket.onopen = () => {
      if (collaborationSocket === socket) collaborationConnection = "live";
    };
    socket.onmessage = (event) => {
      try {
        void applyCollaborationEvent(JSON.parse(event.data), id);
      } catch { /* ignore malformed live frames; replay remains authoritative */ }
    };
    socket.onerror = () => {
      if (collaborationSocket === socket) collaborationConnection = "offline";
    };
    socket.onclose = () => {
      if (collaborationSocket !== socket || collaborationStreamID !== id) return;
      collaborationSocket = null;
      collaborationConnection = "reconnecting";
      if (!collaborationReconnectTimer) {
        collaborationReconnectTimer = setTimeout(() => {
          collaborationReconnectTimer = null;
          if (activeChat?.id === id && durableMode) openCollaborationStream(id);
        }, 1000);
      }
    };
  }

  function messageTurn(message) {
    return activeChat?.activeTurns?.find(turn => turn.id === message?.agentTurnId) || null;
  }

  function hasActiveTurns(chat) {
    return (chat?.activeTurns || []).some(t => t.status === "queued" || t.status === "running");
  }

  function stopTurnWatch() {
    if (turnPollTimer) {
      clearInterval(turnPollTimer);
      turnPollTimer = null;
    }
  }

  function watchTurns(id) {
    stopTurnWatch();
    turnPollTimer = setInterval(async () => {
      try {
        const latest = await fetchChat(id);
        if (activeChat?.id === id) {
          activeChat = latest;
          scrollToBottom();
        }
        if (!hasActiveTurns(latest)) {
          stopTurnWatch();
          await loadChats();
        }
      } catch { /* keep the next poll alive */ }
    }, 800);
  }

  async function cancelTurn(turn) {
    try {
      await requestJSON(`/api/chats/${encodeURIComponent(activeChat.id)}/turns/${encodeURIComponent(turn.id)}/cancel`, { method: "POST" }, "Could not cancel turn");
      watchTurns(activeChat.id);
    } catch { /* keep polling so the terminal status is visible */ }
  }

  async function loadFiles(id) {
    if (isDurableChat(id)) { chatFiles = []; return; }
    try {
      chatFiles = await requestJSON(`/api/chats/${encodeURIComponent(id)}/files`, {}, "Chat files are unavailable");
    } catch { chatFiles = []; }
  }

  async function openFile(name) {
    if (!activeChat) return;
    try {
      viewingFile = await requestJSON(`/api/chats/${encodeURIComponent(activeChat.id)}/files/${encodeURIComponent(name)}`, {}, "Chat file is unavailable");
    } catch { /* ignore */ }
  }

  function formatSize(bytes) {
    if (bytes < 1024) return bytes + " B";
    if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(1) + " KB";
    return (bytes / (1024 * 1024)).toFixed(1) + " MB";
  }

  function attachmentHref(attachment) {
    return attachment?.route || undefined;
  }

  function attachmentStatusLabel(attachment) {
    if (attachment?.status === "quarantined") return "quarantined · inspect before reuse";
    if (attachment?.status === "rejected") return "blocked";
    if (attachment?.status === "ready") return "cleared for reuse";
    if (attachment?.status === "remote") return "remote metadata · adapter file";
    return attachment?.status || "available";
  }

  async function decideAttachment(attachment, status) {
    if (!durableMode || !attachment?.id || attachmentBusy[attachment.id]) return;
    attachmentBusy = { ...attachmentBusy, [attachment.id]: true };
    try {
      await requestJSON(`/api/collaboration/attachments/${encodeURIComponent(attachment.id)}`, {
        method: "PATCH", headers: JSON_HEADERS, body: JSON.stringify({ status }),
      }, "Attachment decision failed");
      if (activeChat?.id) activeChat = await fetchChat(activeChat.id);
    } catch (error) {
      policyError = error?.message || "Attachment decision failed";
    } finally {
      const next = { ...attachmentBusy };
      delete next[attachment.id];
      attachmentBusy = next;
    }
  }

  function chooseFiles(event) {
    const incoming = Array.from(event.currentTarget.files || []);
    const available = Math.max(0, 8 - selectedFiles.length);
    selectedFiles = [...selectedFiles, ...incoming.slice(0, available)];
    event.currentTarget.value = "";
  }

  function removeSelectedFile(index) {
    selectedFiles = selectedFiles.filter((_, fileIndex) => fileIndex !== index);
  }



  function turnDuration(turn) {
    const started = Date.parse(turn?.startedAt || turn?.createdAt || "");
    const ended = Date.parse(turn?.completedAt || "");
    if (!Number.isFinite(started)) return "";
    const seconds = Math.max(0, ((Number.isFinite(ended) ? ended : Date.now()) - started) / 1000);
    if (seconds < 60) return Math.round(seconds) + "s";
    return Math.floor(seconds / 60) + "m " + Math.round(seconds % 60) + "s";
  }

  function openAgentMonitor() {
    openContextRef({ route: "/agents" });
  }

  function openTurnSession(turn) {
    if (!turn?.sessionId) return;
    openContextRef({ route: `/sessions?q=${encodeURIComponent(turn.sessionId)}` });
  }

  function openTurnTerminal(turn) {
    if (!turn?.sessionId) return;
    const provider = turn.provider || turn.tool || "";
    openContextRef({ route: `/terminal?session=${encodeURIComponent(turn.sessionId)}${provider ? `&provider=${encodeURIComponent(provider)}` : ""}` });
  }

  async function joinConversation(id) {
    if (!id) return;
    try {
      await requestJSON(`/api/collaboration/conversations/${encodeURIComponent(id)}/join`, { method: "POST", headers: JSON_HEADERS }, "Could not join channel");
      await loadChats();
      await selectChat(id);
    } catch (err) {
      alert(err?.message || "Could not join channel");
    }
  }

  async function createChat() {
    if (!newChatForm.name.trim()) return;
    try {
      const body = {
        name: newChatForm.name,
        kind: newChatForm.kind,
        visibility: newChatForm.visibility,
        topic: newChatForm.topic,
        tool: newChatForm.tool,
        model: newChatForm.model,
        project: newChatForm.project,
        mcpServers: newChatForm.mcpServers.split(',').map(s => s.trim()).filter(Boolean),
        agentIds: linkedAgentTools.length ? linkedAgentTools : [newChatForm.tool],
      };
      const created = await requestJSON("/api/collaboration/conversations", { method: "POST", headers: JSON_HEADERS, body: JSON.stringify(body) }, "Could not create conversation");
      const c = created.conversation || created;
      showNewChat = false;
      newChatForm = { name: "", kind: "dm", visibility: "private", tool: "claude", model: "", project: "", topic: "", mcpServers: "vibecockpit" };
      linkedAgentTools = [];
      await loadChats();
      await selectChat(c.id);
    } catch { /* ignore */ }
  }

  async function deleteChat(id) {
    try {
      const endpoint = isDurableChat(id) ? `/api/collaboration/conversations/${encodeURIComponent(id)}` : `/api/chats/${encodeURIComponent(id)}`;
      await requestJSON(endpoint, { method: "DELETE" }, "Could not delete conversation");
      if (activeChat?.id === id) activeChat = null;
      await loadChats();
    } catch { /* ignore */ }
  }

  async function toggleReaction(message, kind = "like") {
    if (!durableMode || !message?.id) return;
    const mine = (message.reactions || []).some(reaction => reaction.actorId === "local-user" && reaction.kind === kind);
    try {
      const base = `/api/collaboration/messages/${encodeURIComponent(message.id)}/reactions`;
      if (mine) {
        await requestJSON(`${base}?kind=${encodeURIComponent(kind)}`, { method: "DELETE" }, "Could not remove reaction");
      } else {
        await requestJSON(base, { method: "POST", headers: JSON_HEADERS, body: JSON.stringify({ kind }) }, "Could not add reaction");
      }
      activeChat = await fetchChat(activeChat.id);
    } catch { /* keep the message view usable */ }
  }

  function startEdit(message) {
    if (!durableMode || !message?.id || message.actorId !== "local-user" || message.deletedAt) return;
    editingMessage = message;
    editInput = message.content || "";
    setTimeout(() => document.querySelector(".chat-msg-edit textarea")?.focus(), 0);
  }

  function cancelEdit() {
    editingMessage = null;
    editInput = "";
  }

  async function saveEdit(message) {
    const content = editInput.trim();
    if (!content || !message?.id || lifecycleBusy[message.id]) return;
    lifecycleBusy = { ...lifecycleBusy, [message.id]: true };
    try {
      await requestJSON(`/api/collaboration/messages/${encodeURIComponent(message.id)}`, {
        method: "PATCH", headers: JSON_HEADERS, body: JSON.stringify({ content }),
      }, "Could not edit message");
      cancelEdit();
      activeChat = await fetchChat(activeChat.id);
    } catch { /* keep the editor open so the user can retry */ }
    finally {
      const next = { ...lifecycleBusy };
      delete next[message.id];
      lifecycleBusy = next;
    }
  }

  async function deleteMessage(message) {
    if (!durableMode || !message?.id || message.actorId !== "local-user" || message.deletedAt || lifecycleBusy[message.id]) return;
    if (!window.confirm("Delete this message? Its text will be removed from the conversation and search.")) return;
    lifecycleBusy = { ...lifecycleBusy, [message.id]: true };
    try {
      await requestJSON(`/api/collaboration/messages/${encodeURIComponent(message.id)}`, { method: "DELETE" }, "Could not delete message");
      if (editingMessage?.id === message.id) cancelEdit();
      activeChat = await fetchChat(activeChat.id);
    } catch { /* live state remains unchanged on failure */ }
    finally {
      const next = { ...lifecycleBusy };
      delete next[message.id];
      lifecycleBusy = next;
    }
  }

  async function toggleRevisions(message) {
    if (!durableMode || !message?.id) return;
    if (revisionsByMessage[message.id]) {
      const next = { ...revisionsByMessage };
      delete next[message.id];
      revisionsByMessage = next;
      return;
    }
    try {
      const revisions = await requestJSON(`/api/collaboration/messages/${encodeURIComponent(message.id)}/revisions`, {}, "Message history is unavailable");
      revisionsByMessage = { ...revisionsByMessage, [message.id]: revisions };
    } catch { /* keep history collapsed */ }
  }

  function toggleCapability(capability) {
    requestedCapabilities = requestedCapabilities.includes(capability)
      ? requestedCapabilities.filter(value => value !== capability)
      : [...requestedCapabilities, capability];
  }

  const capabilityLabels = { write: "Write files", network: "Network / API", github: "GitHub changes", "sensitive-read": "Sensitive reads", terminal: "Terminal access", destructive: "Destructive actions" };
  const capabilityNames = Object.keys(capabilityLabels);
  const watcherEventLabels = { message: "Messages", reaction: "Reactions", schedule: "Schedules", webhook: "GitHub / webhook", finding: "Behavior findings" };
  const watcherEventNames = Object.keys(watcherEventLabels);

  function policyList(kind) {
    return activeChat?.policy?.[kind] || [];
  }

  async function saveConversationPolicy(nextPolicy) {
    if (!durableMode || !activeChat || policyBusy) return;
    policyBusy = true;
    policyError = "";
    try {
      const endpoint = "/api/collaboration/conversations/" + encodeURIComponent(activeChat.id) + "/policy";
      const result = await requestJSON(endpoint, { method: "PATCH", headers: JSON_HEADERS, body: JSON.stringify(nextPolicy) }, "Conversation policy could not be saved");
      activeChat = { ...activeChat, policy: result.policy || nextPolicy };
    } catch (error) {
      policyError = error.message;
    } finally {
      policyBusy = false;
    }
  }

  function toggleConversationPolicy(kind, capability) {
    const current = policyList(kind);
    const next = current.includes(capability) ? current.filter(value => value !== capability) : [...current, capability];
    const otherKind = kind === "requireApproval" ? "denied" : "requireApproval";
    const other = policyList(otherKind).filter(value => value !== capability);
    void saveConversationPolicy({ requireApproval: kind === "requireApproval" ? next : other, denied: kind === "requireApproval" ? other : next, watchers: policyList("watchers"), watcherEvents: policyList("watcherEvents") });
  }

  function toggleConversationWatcher(agent) {
    const current = policyList("watchers");
    const next = current.includes(agent) ? current.filter(value => value !== agent) : [...current, agent];
    void saveConversationPolicy({ requireApproval: policyList("requireApproval"), denied: policyList("denied"), watchers: next, watcherEvents: policyList("watcherEvents") });
  }

  function watcherEventEnabled(event) {
    const current = policyList("watcherEvents");
    return current.length === 0 || current.includes(event);
  }

  function toggleWatcherEvent(event) {
    const current = policyList("watcherEvents");
    const selected = current.length === 0 ? [...watcherEventNames] : [...current];
    if (selected.includes(event)) {
      if (selected.length === 1) return;
      selected.splice(selected.indexOf(event), 1);
    } else {
      selected.push(event);
    }
    selected.sort();
    const next = selected.length === watcherEventNames.length ? [] : selected;
    void saveConversationPolicy({ requireApproval: policyList("requireApproval"), denied: policyList("denied"), watchers: policyList("watchers"), watcherEvents: next });
  }

  async function revokeApprovalGrant(grant) {
    if (!grant?.id || policyBusy) return;
    policyBusy = true;
    try {
      await requestJSON(`/api/collaboration/approval-grants/${encodeURIComponent(grant.id)}`, { method: "DELETE", headers: JSON_HEADERS }, "Temporary approval could not be revoked");
      if (activeChat?.id) activeChat = await fetchChat(activeChat.id);
    } catch (error) {
      policyError = error.message;
    } finally {
      policyBusy = false;
    }
  }

  async function decideApproval(approval, decision, scope = "once") {
    if (!approval?.id || approvalBusy[approval.id]) return;
    approvalBusy = { ...approvalBusy, [approval.id]: true };
    try {
      await requestJSON(`/api/collaboration/approvals/${encodeURIComponent(approval.id)}/decision`, {
        method: "POST", headers: JSON_HEADERS, body: JSON.stringify({ decision, ...(decision === "approved" ? { scope } : {}) }),
      }, "Approval decision failed");
      if (activeChat?.id) {
        activeChat = await fetchChat(activeChat.id);
        if (hasActiveTurns(activeChat)) watchTurns(activeChat.id);
      }
    } catch { /* the live stream or next refresh will reconcile the decision */ }
    finally {
      const next = { ...approvalBusy };
      delete next[approval.id];
      approvalBusy = next;
    }
  }

  async function sendMessage() {
    if ((!messageInput.trim() && selectedFiles.length === 0) || !activeChat || sending) return;
    const files = durableMode ? [...selectedFiles] : [];
    const content = messageInput.trim() || "Please inspect the attached file(s).";
    const tool = msgTool || activeChat.tool;
    const openThreadRoot = threadRootMessage();
    const threadTargetID = replyTo?.id || openThreadRoot?.id || "";
    const threadTargetIDForPayload = replyTo?.threadId || activeThreadID || (threadTargetID && (replyTo || activeThreadID) ? threadTargetID : "");
    const model = msgModel || activeChat.model;
    messageInput = "";
    selectedFiles = [];
    if (attachmentInput) attachmentInput.value = "";
    sending = true;
    const context = [...attachedContext];
    const optimistic = { role: "user", content, timestamp: new Date().toISOString(), tool, model, authorKind: "human", status: "sending", context, attachments: files.map((file, index) => ({ id: `pending-${Date.now()}-${index}`, name: file.name, sizeBytes: file.size, mediaType: file.type, status: "uploading" })), threadId: threadTargetIDForPayload, replyToId: replyTo?.id || (activeThreadID ? openThreadRoot?.id : "") };
    activeChat.messages = [...activeChat.messages, optimistic];
    scrollToBottom();
    try {
      const body = { content };
      if (msgTool) body.tool = msgTool;
      if (msgModel) body.model = msgModel;
      if (resumeSessionID) {
        body.sessionId = resumeSessionID;
        body.tools = [msgTool || tool];
      }
      if (durableMode && requestedCapabilities.length) body.capabilities = [...requestedCapabilities];
      if (durableMode && approvalReason.trim()) body.reason = approvalReason.trim();
      if (threadTargetIDForPayload) {
        body.threadId = threadTargetIDForPayload;
        body.replyToId = replyTo?.id || openThreadRoot?.id || "";
      }
      if (context.length) body.context = durableMode ? context.map(ref => ({ ...ref, entityId: ref.entityId || ref.id })) : context;
      const endpoint = durableMode ? `/api/collaboration/conversations/${encodeURIComponent(activeChat.id)}/messages` : `/api/chats/${encodeURIComponent(activeChat.id)}/message`;
      const idempotencyKey = durableMode ? (globalThis.crypto?.randomUUID?.() || `msg-${Date.now()}-${Math.random().toString(36).slice(2)}`) : "";
      let headers = durableMode ? { ...JSON_HEADERS, "Idempotency-Key": idempotencyKey } : JSON_HEADERS;
      let requestBody = JSON.stringify(body);
      if (durableMode && files.length) {
        const form = new FormData();
        form.append("content", body.content);
        for (const [key, value] of Object.entries(body)) {
          if (key === "content" || value === undefined || value === "") continue;
          form.append(key, Array.isArray(value) || typeof value === "object" ? JSON.stringify(value) : String(value));
        }
        for (const file of files) form.append("files", file, file.name);
        headers = { "Idempotency-Key": idempotencyKey };
        requestBody = form;
      }
      const result = await requestJSON(endpoint, { method: "POST", headers, body: requestBody }, "Chat request failed");
      const shouldOpenAgentThread = durableMode && !threadTargetIDForPayload && (result.turn || result.approval || activeChat.agentTools?.length);
      if (durableMode) {
        activeChat = await fetchChat(activeChat.id);
        await clearDurableDraft(activeChat.id);
        if (shouldOpenAgentThread && result.message?.id) {
          activeThreadID = result.message.id;
          void loadThreadBacklinks(activeThreadID);
        }
      } else {
        const queued = result.message || result;
        activeChat.messages = activeChat.messages.map((m, index) => index === activeChat.messages.length - 1 ? queued : m);
      }
      if (result.turn) watchTurns(activeChat.id);
      attachedContext = [];
      replyTo = null;
      approvalReason = "";
      requestedCapabilities = [];
      resumeSessionID = "";
    } catch (e) {
      activeChat.messages = [...activeChat.messages, { role: "assistant", content: "Error: " + e.message, timestamp: new Date().toISOString(), status: "failed" }];
    }
    sending = false;
    scrollToBottom();
    if (activeChat && !durableMode) loadFiles(activeChat.id);
  }

  function scrollToBottom() {
    setTimeout(() => { messagesEnd?.scrollIntoView({ behavior: "smooth" }); }, 50);
  }
  function prepareRetry(turn) {
    if (!activeChat || !turn?.messageId) return;
    const original = activeChat.messages?.find(message => message.id === turn.messageId);
    if (!original || original.deletedAt) return;
    messageInput = original.content || "";
    attachedContext = [...(original.context || [])];
    resumeSessionID = turn.sessionId || "";
    msgTool = turn.provider || turn.tool || msgTool;
    msgModel = turn.model || msgModel;
    activeThreadID = original.threadId || original.id || "";
    replyTo = original;
    contextOpen = false;
    setTimeout(() => document.querySelector(".chat-input")?.focus(), 0);
  }
  function updateMentionQuery() {
    scheduleDraftSave();
    const match = messageInput.match(/(?:^|\s)@([a-z0-9_-]*)$/i);
    mentionQuery = match ? match[1].toLowerCase() : null;
  }

  let mentionCandidates = $derived.by(() => {
    const linked = activeChat?.agentTools || [];
    const query = mentionQuery || "";
    return linked.filter(agent => agent.toLowerCase().includes(query));
  });

  let memberCandidates = $derived.by(() => {
    const linked = new Set(activeChat?.agentTools || []);
    return collaborationProfiles.filter(profile => profile.available !== false && !linked.has(profile.id));
  });

  async function updateAgentMembership(agentID, remove = false) {
    if (!activeChat || !durableMode || memberBusy) return;
    memberBusy = true;
    memberError = "";
    try {
      const encodedConversation = encodeURIComponent(activeChat.id);
      const encodedAgent = encodeURIComponent("agent-" + agentID);
      const endpoint = remove
        ? "/api/collaboration/conversations/" + encodedConversation + "/members/" + encodedAgent
        : "/api/collaboration/conversations/" + encodedConversation + "/members";
      const options = { method: remove ? "DELETE" : "POST", headers: JSON_HEADERS };
      if (!remove) options.body = JSON.stringify({ agentId: agentID });
      await requestJSON(endpoint, options, remove ? "Could not remove agent" : "Could not add agent");
      activeChat = await fetchChat(activeChat.id);
      await loadChats();
    } catch (error) {
      memberError = error.message || "Membership update failed";
    } finally {
      memberBusy = false;
    }
  }

  function insertMention(agent) {
    const next = messageInput.replace(/(?:^|\s)@[a-z0-9_-]*$/i, match => `${match.startsWith(" ") ? " " : ""}@${agent} `);
    messageInput = next;
    mentionQuery = null;
    scheduleDraftSave();
    setTimeout(() => document.querySelector(".chat-input")?.focus(), 0);
  }

  function renderMarkdown(text) {
    let html = text
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;");
    html = html.replace(/```(\w*)\n([\s\S]*?)```/g, '<pre class="chat-code"><code>$2</code></pre>');
    html = html.replace(/`([^`]+)`/g, '<code class="chat-inline-code">$1</code>');
    html = html.replace(/\*\*(.+?)\*\*/g, '<strong>$1</strong>');
    html = html.replace(/^### (.+)$/gm, '<strong class="chat-h3">$1</strong>');
    html = html.replace(/^## (.+)$/gm, '<strong class="chat-h2">$1</strong>');
    html = html.replace(/^# (.+)$/gm, '<strong class="chat-h1">$1</strong>');
    html = html.replace(/^- (.+)$/gm, '<span class="chat-li">• $1</span>');
    html = html.replace(/\n/g, '<br>');
    return html;
  }

  function handleKey(e) {
    if (mentionQuery !== null && mentionCandidates.length > 0) {
      if (e.key === "Escape") { e.preventDefault(); mentionQuery = null; return; }
      if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); insertMention(mentionCandidates[0]); return; }
    }
    if (e.key === "Enter" && !e.shiftKey) {
      e.preventDefault();
      sendMessage();
    }
  }

  onMount(() => {
    const params = new URLSearchParams(window.location.search);
    const contextKind = params.get("contextKind");
    const contextID = params.get("contextId");
    if (contextKind && contextID) {
      pendingContext = {
        kind: contextKind,
        id: contextID,
        entityId: contextID,
        label: params.get("contextLabel") || contextID,
        route: params.get("contextRoute") || "",
        snapshot: params.get("contextSnapshot") || "",
      };
      contextOpen = true;
    }
    loadChats();
    loadSessionData();
    loadTools();
  });

  onDestroy(() => { stopTurnWatch(); closeCollaborationStream(); });
</script>

<div class="chat-page" class:chat-sidebar-open={mobileSidebarOpen}>
  <div id="chat-sidebar" class="chat-sidebar">
    <button class="chat-new-btn" onclick={() => { showNewChat = true; }}>+ New Chat</button>
    <div class="chat-sidebar-search">
      <input class="chat-sidebar-search-input" bind:value={chatSearchQuery} oninput={scheduleChatSearch} onkeydown={(e) => e.key === "Enter" && searchChats()} placeholder="Search conversations" aria-label="Search conversations" />
      {#if chatSearchQuery}<button class="chat-sidebar-search-clear" onclick={() => { chatSearchQuery = ""; chatSearchResults = []; }} aria-label="Clear conversation search" title="Clear search">×</button>{/if}
    </div>
    {#if chatSearchQuery.trim()}
      <div class="chat-search-results" aria-label="Conversation search results">
        {#if chatSearchSearching}
          <div class="chat-search-empty">Searching…</div>
        {:else if chatSearchResults.length === 0}
          <div class="chat-search-empty">No messages found</div>
        {:else}
          {#each chatSearchResults as result (result.id)}
            {@const conversation = durableConversations.find(item => item.id === result.conversationId)}
            <button class="chat-search-result" onclick={() => openSearchResult(result)}>
              <span class="chat-search-result-title">{conversation?.name || "Conversation"}{result.threadId ? " · thread" : ""}</span>
              <span class="chat-search-result-content">{result.content}</span>
              <span class="chat-search-result-meta">{result.actorKind === "agent" ? "Agent" : "You"} · {new Date(result.createdAt).toLocaleString()}</span>
            </button>
          {/each}
        {/if}
      </div>
    {/if}

    {#if chats.length === 0 && !showNewChat}
      <div class="chat-sidebar-empty">No chats yet</div>
    {/if}

    {#if channelChats.length}
      <div class="chat-sidebar-section">Channels</div>
      {#each channelChats as c (c.id)}
        <button class="chat-item" class:chat-item-active={activeChat?.id === c.id} onclick={() => selectChat(c.id)}>
          <div class="chat-item-name"><span class="chat-item-prefix">{visibilityIcon(c)}</span>{c.name}</div>
          <div class="chat-item-meta">
            <span>{c.source === "collaboration" ? "durable · " : ""}{c.kind || "channel"} · {visibilityLabel(c)} · {agentCount(c)} agent{agentCount(c) !== 1 ? "s" : ""} · {messageCount(c)} msgs</span>
            {#if c.unreadCount > 0}<span class="chat-item-unread">{c.unreadCount}</span>{/if}
          </div>
        </button>
      {/each}
    {/if}
    {#if discoverableChats.length}
      <div class="chat-sidebar-section chat-sidebar-section-discover">Discover channels</div>
      {#each discoverableChats as c (c.id)}
        <div class="chat-discover-item">
          <div class="chat-discover-copy">
            <div class="chat-item-name"><span class="chat-item-prefix">{visibilityIcon(c)}</span>{c.name}</div>
            <div class="chat-item-meta">{c.topic || "Open workspace channel"} · {agentCount(c)} agent{agentCount(c) !== 1 ? "s" : ""}</div>
          </div>
          <button class="chat-join-btn" onclick={() => joinConversation(c.id)} title={`Join ${c.name}`}>Join</button>
        </div>
      {/each}
    {/if}
    {#if groupChats.length}
      <div class="chat-sidebar-section">Groups</div>
      {#each groupChats as c (c.id)}
        <button class="chat-item" class:chat-item-active={activeChat?.id === c.id} onclick={() => selectChat(c.id)}>
          <div class="chat-item-name"><span class="chat-item-prefix">{visibilityIcon(c)}</span>{c.name}</div>
          <div class="chat-item-meta">
            <span>{c.source === "collaboration" ? "durable · " : ""}{c.kind || "group"} · {visibilityLabel(c)} · {agentCount(c)} agent{agentCount(c) !== 1 ? "s" : ""} · {messageCount(c)} msgs</span>
            {#if c.unreadCount > 0}<span class="chat-item-unread">{c.unreadCount}</span>{/if}
          </div>
        </button>
      {/each}
    {/if}
    {#if directChats.length}
      <div class="chat-sidebar-section">Direct messages</div>
      {#each directChats as c (c.id)}
        <button class="chat-item" class:chat-item-active={activeChat?.id === c.id} onclick={() => selectChat(c.id)}>
          <div class="chat-item-name"><span class="chat-item-prefix">{visibilityIcon(c)}</span>{c.name}</div>
          <div class="chat-item-meta">
            <span>{c.source === "collaboration" ? "durable · " : ""}{c.kind || "dm"} · {visibilityLabel(c)} · {agentCount(c)} agent{agentCount(c) !== 1 ? "s" : ""} · {messageCount(c)} msgs</span>
            {#if c.unreadCount > 0}<span class="chat-item-unread">{c.unreadCount}</span>{/if}
          </div>
        </button>
      {/each}
    {/if}
  </div>

  <div class="chat-main">
    <div class="chat-mobile-bar">
      <button class="chat-mobile-sidebar-toggle" onclick={() => { mobileSidebarOpen = !mobileSidebarOpen; }} aria-expanded={mobileSidebarOpen} aria-controls="chat-sidebar">☰ Channels</button>
    </div>
    {#if showNewChat}
      <div class="chat-new-form">
        <h3>New Chat</h3>
        <div class="chat-form-field">
          <label for="chat-name">Name</label>
          <input id="chat-name" type="text" bind:value={newChatForm.name} placeholder="e.g. Project planning" />
        </div>
        <div class="chat-form-field">
          <label for="chat-topic">Topic (optional)</label>
          <input id="chat-topic" type="text" bind:value={newChatForm.topic} placeholder="e.g. Release readiness" />
        </div>
        <div class="chat-form-field">
          <label for="chat-kind">Conversation type</label>
          <select id="chat-kind" bind:value={newChatForm.kind}>
            <option value="dm">Direct chat</option>
            <option value="group">Agent group</option>
            <option value="channel">Project channel</option>
          </select>
        </div>
        <div class="chat-form-field">
            <label for="chat-visibility">Visibility</label>
            <select id="chat-visibility" bind:value={newChatForm.visibility} disabled={newChatForm.kind === "dm"}>
              <option value="private">Private · invited members</option>
              <option value="open">Open · members can discover and join</option>
            </select>
            <span class="chat-form-hint">Direct chats are always private.</span>
          </div>
        <div class="chat-form-row">
          <div class="chat-form-field">
            <label for="chat-tool">Tool</label>
            <select id="chat-tool" bind:value={newChatForm.tool} onchange={() => { newChatForm.model = ''; }}>
              {#each availableAgents() as t (t.id)}
                <option value={t.id}>{t.name}</option>
              {/each}
              {#if !availableAgents().length}
                <option value="claude">Claude</option>
              {/if}
            </select>
          </div>
          <div class="chat-form-field">
            <label for="chat-model">Model</label>
            <select id="chat-model" bind:value={newChatForm.model}>
              <option value="">Default</option>
              {#each modelsForTool(newChatForm.tool) as m (m)}
                <option value={m}>{m}</option>
              {/each}
            </select>
          </div>
        </div>
        <div class="chat-form-field">
          <span class="chat-form-label">Linked agents</span>
          <div class="chat-agent-options">
            {#each availableAgents() as t (t.id)}
              <label class="chat-agent-option">
                <input type="checkbox" checked={linkedAgentTools.includes(t.id)} onchange={() => { linkedAgentTools = linkedAgentTools.includes(t.id) ? linkedAgentTools.filter(id => id !== t.id) : [...linkedAgentTools, t.id]; }} />
                <span>{t.name}</span>
              </label>
            {/each}
            {#if !availableAgents().length}
              <span class="chat-form-hint">No installed harness tools detected yet.</span>
            {/if}
          </div>
          <span class="chat-form-hint">Every selected agent receives the message and replies in this conversation.</span>
        </div>
        <div class="chat-form-field">
          <label for="chat-project">Project (optional)</label>
          <select id="chat-project" bind:value={newChatForm.project}>
            <option value="">None — general chat</option>
            {#each knownProjects as p (p.path)}
              <option value={p.path}>{p.name} — {p.path}</option>
            {/each}
          </select>
        </div>
        <div class="chat-form-field">
          <label for="chat-mcp">MCP Servers</label>
          <input id="chat-mcp" type="text" bind:value={newChatForm.mcpServers} placeholder="vibecockpit, postgres" />
          <span class="chat-form-hint">Comma-separated. vibecockpit is always included.</span>
        </div>
        <div class="chat-form-actions">
          <button class="btn-secondary" onclick={() => { showNewChat = false; }}>Cancel</button>
          <button class="btn-primary" onclick={createChat} disabled={!newChatForm.name.trim()}>Create</button>
        </div>
      </div>
    {:else if activeChat}
      <div class="chat-header">
        <div>
          <span class="chat-header-name">{activeChat.name}</span>
          {#if durableMode}<span class="chat-durable-badge">Durable</span>{/if}
          {#if durableMode}
            <span class="chat-live-status chat-live-{collaborationConnection}" title="Collaboration updates">
              {collaborationConnection === "live" ? "Live" : collaborationConnection === "reconnecting" ? "Reconnecting" : "Offline"}
            </span>
          {/if}
          {#each adapterStatuses.filter(adapter => adapter.enabled || adapter.state === "misconfigured") as adapter (adapter.adapter)}
            <span class={"chat-adapter-status chat-adapter-" + (adapter.state || "unknown")} title={adapter.error || (adapter.adapter + " delivery")}>{adapter.adapter} · {adapter.state}{adapter.conversationCount > 1 ? ` · ${adapter.conversationCount} routes` : ""}</span>
          {/each}
          <span class="chat-header-meta">{activeChat.kind || "dm"} · {visibilityLabel(activeChat)}{activeChat.project ? " · " + activeChat.project.split('/').pop() : ""}</span>
          {#if activeChat.topic}<span class="chat-header-topic">{activeChat.topic}</span>{/if}
        </div>
        <div class="chat-header-actions">
          {#if chatFiles.length > 0}
            <button class="chat-files-toggle" onclick={() => { showFiles = !showFiles; }} title="Files ({chatFiles.length})">
              {chatFiles.length} file{chatFiles.length !== 1 ? 's' : ''}
            </button>
          {/if}
          {#if durableMode}
            <button class="chat-policy-toggle" onclick={() => { policyOpen = !policyOpen; policyError = ""; }} aria-expanded={policyOpen} title="Conversation agent policy">Policy</button>
          {/if}
          <button class="chat-delete-btn" onclick={() => deleteChat(activeChat.id)} title="Delete chat">&#128465;</button>
        </div>
      </div>
      {#if durableMode || activeChat.agentTools?.length}
        {#if durableMode && policyOpen}
        <div class="chat-policy-panel">
          <div class="chat-policy-heading"><strong>Agent policy</strong><span>Risky actions pause for approval unless you explicitly allow them.</span></div>
          <div class="chat-policy-columns">
            <div><span class="chat-policy-label">Require approval</span>{#each capabilityNames as capability (capability)}<label><input type="checkbox" checked={policyList("requireApproval").includes(capability)} onchange={() => toggleConversationPolicy("requireApproval", capability)} disabled={policyBusy || policyList("denied").includes(capability)} /> {capabilityLabels[capability]}</label>{/each}</div>
            <div><span class="chat-policy-label">Deny completely</span>{#each capabilityNames as capability (capability)}<label><input type="checkbox" checked={policyList("denied").includes(capability)} onchange={() => toggleConversationPolicy("denied", capability)} disabled={policyBusy || policyList("requireApproval").includes(capability)} /> {capabilityLabels[capability]}</label>{/each}</div>
            <div><span class="chat-policy-label">Always watch</span><span class="chat-policy-help">Choose which linked agents may respond automatically.</span>{#each (activeChat.agentTools || []) as agent (agent)}<label><input type="checkbox" checked={policyList("watchers").includes(agent)} onchange={() => toggleConversationWatcher(agent)} disabled={policyBusy} /> {agent}</label>{/each}{#if !(activeChat.agentTools || []).length}<span class="chat-policy-empty">Link an agent to enable watching.</span>{/if}<span class="chat-policy-label chat-policy-events-label">Trigger on</span><span class="chat-policy-help">Empty selection means every event.</span><div class="chat-policy-events">{#each watcherEventNames as event (event)}<label><input type="checkbox" checked={watcherEventEnabled(event)} onchange={() => toggleWatcherEvent(event)} disabled={policyBusy || !(activeChat.agentTools || []).length} /> {watcherEventLabels[event]}</label>{/each}</div></div>
          </div>
          {#if activeChat.approvalGrants?.length}
            <div class="chat-policy-grants"><span class="chat-policy-label">Temporary approvals</span>{#each activeChat.approvalGrants as grant (grant.id)}<div class="chat-policy-grant"><span><strong>{grant.capabilities?.join(" / ")}</strong><small class="chat-policy-grant-scope">{grantActionLabel(grant)}</small></span><span class="chat-policy-grant-actions"><time>until {new Date(grant.expiresAt).toLocaleString()}</time><button onclick={() => revokeApprovalGrant(grant)} disabled={policyBusy} title="Revoke temporary approval">Revoke</button></span></div>{/each}</div>
          {/if}
          {#if policyError}<p class="chat-policy-error" role="alert">{policyError}</p>{/if}
        </div>
      {/if}
      <div class="chat-participants" aria-label="Linked agents">
          <span class="chat-participants-label">Agents</span>
          {#if activeChat.agentTools?.length}
            {#each activeChat.agentTools as agent (agent)}
              <span class="chat-participant">{agent}{#if durableMode}<button class="chat-participant-remove" onclick={() => updateAgentMembership(agent, true)} disabled={memberBusy} aria-label={"Remove " + agent} title={"Remove " + agent}>×</button>{/if}</span>
            {/each}
          {:else}
            <span class="chat-participants-empty">No agents linked</span>
          {/if}
          {#if durableMode}
            <button class="chat-members-toggle" onclick={() => { memberPickerOpen = !memberPickerOpen; memberError = ""; }} aria-expanded={memberPickerOpen}>
              {memberPickerOpen ? "Done" : "Manage"}
            </button>
          {/if}
        </div>
        {#if durableMode && memberPickerOpen}
          <div class="chat-members-panel">
            <div>
              <strong>Linked agents</strong>
              <span>Add or remove who can be mentioned in this conversation.</span>
            </div>
            {#if memberCandidates.length}
              <div class="chat-member-options">
                {#each memberCandidates as profile (profile.id)}
                  <button class="chat-member-option" onclick={() => updateAgentMembership(profile.id)} disabled={memberBusy}>
                    <span class="chat-member-avatar">{profile.id.slice(0, 1).toUpperCase()}</span>
                    <span><strong>{profile.id}</strong><small>{profile.provider}{profile.role ? " · " + profile.role : ""}</small></span>
                    <b>+</b>
                  </button>
                {/each}
              </div>
            {:else}
              <span class="chat-participants-empty">All available agents are already linked.</span>
            {/if}
            {#if memberError}<p class="chat-member-error" role="alert">{memberError}</p>{/if}
          </div>
        {/if}
      {/if}

  {#if hasActiveTurns(activeChat)}
        <div class="chat-turn-banner" role="status">
          <span class="chat-turn-pulse" aria-hidden="true"></span>
          <div>
            <strong>Agent work in progress</strong>
            <span class="chat-turn-detail">
              {#each activeChat.activeTurns.filter(t => t.status === "queued" || t.status === "running") as turn (turn.id)}
                <span>{turn.status === "queued" ? "Queued" : "Working"} · {turn.tool}{turn.model ? " / " + turn.model : ""}</span>{#if turn.progress}<small class="chat-turn-progress">{turn.progress}</small>{/if}
                <button class="chat-turn-cancel" onclick={() => cancelTurn(turn)} title={`Stop ${turn.tool}`}>Stop</button>
              {/each}
            </span>
          </div>
          <span class="chat-turn-hint">You can send a follow-up while it runs.</span>
        </div>
      {/if}

      {#if durableMode && activeChat.approvals?.length && !activeThreadID}
        <div class="chat-approvals" aria-label="Approval requests">
          {#each activeChat.approvals as approval (approval.id)}
            <div class="chat-approval" class:chat-approval-pending={approval.state === "pending"}>
              <div class="chat-approval-main">
                <strong>{approvalLabel(approval)}</strong>
                <span>{approval.capabilities?.join(" / ")}</span>
                <small class="chat-approval-scope">{approvalActionLabel(approval)}</small>
                <small class="chat-approval-scope">{approvalScopeLabel(approval.scope)}</small>
                {#if approval.reason}<small>{approval.reason}</small>{/if}
                {#if approval.resumeError}<small class="chat-approval-error">{approval.resumeError}</small>{/if}
              </div>
              {#if approval.state === "pending"}
                <div class="chat-approval-actions">
                  <button class="chat-approval-approve" onclick={() => decideApproval(approval, "approved", "once")} disabled={approvalBusy[approval.id]} title="Resume this request only">Approve once</button>
                  <button class="chat-approval-remember" onclick={() => decideApproval(approval, "approved", "conversation")} disabled={approvalBusy[approval.id]} title="Allow these capabilities in this conversation for 24 hours">Allow 24h</button>
                  <button class="chat-approval-deny" onclick={() => decideApproval(approval, "denied")} disabled={approvalBusy[approval.id]}>Deny</button>
                </div>
              {:else if approvalCanRetry(approval)}
                <button class="chat-approval-approve" onclick={() => decideApproval(approval, "approved")} disabled={approvalBusy[approval.id]}>Retry resume</button>
              {:else if approval.decidedAt}
                <time>{new Date(approval.decidedAt).toLocaleString()}</time>
              {/if}
            </div>
          {/each}

        </div>
      {/if}

      {#if showFiles && chatFiles.length > 0}
        <div class="chat-files-panel">
          {#if viewingFile}
            <div class="chat-file-viewer">
              <div class="chat-file-viewer-header">
                <span class="chat-file-viewer-name">{viewingFile.name}</span>
                <button class="chat-file-close" onclick={() => { viewingFile = null; }}>Close</button>
              </div>
              <pre class="chat-file-content">{viewingFile.content}</pre>
            </div>
          {:else}
            <div class="chat-file-list">
              {#each chatFiles as f (f.name)}
                <button class="chat-file-item" onclick={() => openFile(f.name)}>
                  <span class="chat-file-icon">{f.isDir ? '📁' : '📄'}</span>
                  <span class="chat-file-name">{f.name}</span>
                  <span class="chat-file-size">{formatSize(f.size)}</span>
                </button>
              {/each}
            </div>
          {/if}
        </div>
      {/if}

      <div class="chat-workspace">
      <div class="chat-messages">
        {#if activeChat.messages.length === 0}
          <div class="chat-empty-msg">Start the conversation. The agent has access to VibeCockpit MCP — ask it to create tasks, schedule jobs, check costs, etc.</div>
        {/if}
        {#each activeChat.messages.filter(isMainMessage) as msg, i (msg.id || i)}
          {@const msgTurn = messageTurn(msg)}
          <div class="chat-msg chat-msg-{msg.role}">
            <div class="chat-msg-role">
              {messageActorLabel(msg, activeChat.tool)}
              {#if msg.externalSource}<span class="chat-msg-source">{messageSourceLabel(msg)}</span>{/if}
              {#if msg.status && msg.status !== "sent" && msg.status !== "responded"}
                <span class="chat-msg-status">{msg.status}</span>
              {/if}
              {#if msg.model && msg.role === 'assistant'}
                <span class="chat-msg-model">{msg.model}</span>
              {/if}
            </div>
            {#if msg.replyToId}
              <div class="chat-msg-thread-ref">In thread · {msg.replyToId.slice(0, 10)}</div>
            {/if}
            {#if msg.deletedAt || msg.status === "deleted"}
              <div class="chat-msg-deleted">Message deleted</div>
            {:else if editingMessage?.id === msg.id}
              <div class="chat-msg-edit">
                <textarea bind:value={editInput} rows="3" aria-label="Edit message" onkeydown={(event) => { if ((event.metaKey || event.ctrlKey) && event.key === "Enter") { event.preventDefault(); saveEdit(msg); } }}></textarea>
                <div class="chat-msg-edit-actions">
                  <button onclick={() => saveEdit(msg)} disabled={lifecycleBusy[msg.id] || !editInput.trim()}>Save</button>
                  <button onclick={cancelEdit} disabled={lifecycleBusy[msg.id]}>Cancel</button>
                </div>
              </div>
            {:else if msg.role === "assistant"}
              <div class="chat-msg-content">{@html renderMarkdown(msg.content)}</div><!-- eslint-disable-line svelte/no-at-html-tags -->
            {:else}
              <div class="chat-msg-content">{msg.content}</div>
            {/if}
            {#if msg.editedAt && !msg.deletedAt}
              <span class="chat-msg-edited">edited</span>
            {/if}
            {#if msg.context?.length}
              <div class="chat-msg-context">
                {#each msg.context as ref (contextKey(ref))}
                  {#if ref.route}<button class="chat-msg-context-ref" class:chat-context-unavailable={ref.resolved && !ref.authorized} onclick={() => openContextRef(ref)} title="Open attached context">{ref.kind} · {ref.label} ↗</button>
                  {:else if ref.resolved && !ref.authorized}<span class="chat-context-unavailable">{ref.kind} · {ref.label} · unavailable</span>
                  {:else}<span>{ref.kind} · {ref.label}</span>{/if}
                {/each}
              </div>
            {/if}
{#if msg.attachments?.length}
              <div class="chat-attachments" aria-label="Message attachments">
                {#each msg.attachments as attachment (attachment.id)}
                  <div class="chat-attachment-row">
                    <a class="chat-attachment" class:chat-attachment-unavailable={!attachment.route} href={attachmentHref(attachment)} download={attachment.route ? attachment.name : undefined} target="_blank" rel="noreferrer" title={attachment.route ? "Download attachment" : "Remote attachment metadata; file is not stored locally"}>
                      <span class="chat-attachment-icon" aria-hidden="true">{attachment.mediaType?.startsWith("image/") ? "▧" : "□"}</span>
                      <span class="chat-attachment-main"><strong>{attachment.name}</strong><small>{formatSize(attachment.sizeBytes || 0)} · {attachmentStatusLabel(attachment)}{#if attachment.sensitivity === "sensitive"} · sensitive{/if}</small></span>
                      <span aria-hidden="true">{attachment.route ? "↓" : "•"}</span>
                    </a>
                    {#if durableMode && attachment.status === "quarantined"}
                      <span class="chat-attachment-actions">
                        <button onclick={(event) => { event.preventDefault(); event.stopPropagation(); decideAttachment(attachment, "ready"); }} disabled={attachmentBusy[attachment.id]} title="Clear this file for agent and adapter use">Clear</button>
                        <button onclick={(event) => { event.preventDefault(); event.stopPropagation(); decideAttachment(attachment, "rejected"); }} disabled={attachmentBusy[attachment.id]} title="Reject and block this file">Reject</button>
                      </span>
                    {/if}
                  </div>
                {/each}
              </div>
            {/if}
            {#if msg.receivedContext?.length}
              <details class="chat-received-context">
                <summary>What the agent received · {msg.receivedContext.length} items</summary>
                <div class="chat-received-context-list">
                  {#each msg.receivedContext as item (item.agent + item.kind + item.entityId + item.source)}
                    <div class="chat-received-context-item">
                      <span class="chat-context-kind">{item.agent} · {item.kind}</span><strong>{item.label}</strong>
                      {#if item.sensitive}<em>Sensitive redacted</em>{/if}{#if item.authorized === false}<em class="chat-context-unavailable">Unavailable or not authorized</em>{/if}
                      {#if item.truncated}<em>Truncated</em>{/if}
                      {#if item.snapshot}<small>{item.snapshot}</small>{/if}
                    </div>
                  {/each}
                </div>
              </details>
            {/if}
            {#if msg.artifacts?.length}
              <div class="chat-artifacts" aria-label="Linked artifacts">
                {#each msg.artifacts as artifact (artifact.id)}
                  <button class="chat-artifact" onclick={() => openArtifact(artifact)} disabled={!artifact.route} title={artifact.route ? "Open linked cockpit item" : "Artifact has no local route"}>
                    <span class="chat-artifact-kind">{artifact.kind}</span>
                    <span class="chat-artifact-main"><strong>{artifact.title}</strong>{#if artifact.kind === "causality"}<span class="chat-causality-chain" aria-label="Causality chain">{#each artifact.summary.split(" → ") as node, nodeIndex (nodeIndex)}<span class="chat-causality-node">{node}</span>{#if nodeIndex < artifact.summary.split(" → ").length - 1}<span class="chat-causality-arrow" aria-hidden="true">→</span>{/if}{/each}</span>{:else if artifact.summary}<small>{artifact.summary}</small>{/if}{#if artifact.sensitivity === "sensitive"}<small class="chat-artifact-sensitive">Sensitive evidence</small>{/if}</span>
                    <span class="chat-artifact-open" aria-hidden="true">{artifact.route ? "↗" : "·"}</span>
                  </button>
                {/each}
              </div>
            {/if}
            {#if msg.reactions?.length}
              <div class="chat-msg-reactions" aria-label="Message reactions">
                {#each msg.reactions as reaction (reaction.actorId + reaction.kind)}
                  <span class="chat-reaction" title={reaction.actorId}>{reaction.kind}</span>
                {/each}
              </div>
            {/if}
            {#if msgTurn && ["failed", "cancelled", "interrupted"].includes(msgTurn.status)}
              <button class="chat-retry" onclick={() => prepareRetry(msgTurn)} title={msgTurn.sessionId ? "Continue the correlated provider session" : "Review and retry this request"}>{msgTurn.sessionId ? "Continue session" : "Retry"}</button>
            {/if}
            {#if durableMode}
              <button class="chat-thread-button" onclick={() => openThread(msg)} aria-label="Open message thread">{threadReplyCount(msg) ? `${threadReplyCount(msg)} repl${threadReplyCount(msg) === 1 ? 'y' : 'ies'}` : "Reply in thread"}</button>
              <button class="chat-reaction-add" onclick={() => toggleReaction(msg)} aria-label="React to message" title="React to message">+</button>
            {/if}
            <div class="chat-msg-actions">
              <button class="chat-msg-reply" onclick={() => setReplyTo(msg)} aria-label="Reply to message" title="Reply to message">↩</button>
              {#if durableMode && msg.actorId === "local-user" && !msg.deletedAt}
                <button class="chat-msg-action" onclick={() => startEdit(msg)} aria-label="Edit message" title="Edit message">✎</button>
                <button class="chat-msg-action chat-msg-delete" onclick={() => deleteMessage(msg)} aria-label="Delete message" title="Delete message">×</button>
              {/if}
              {#if durableMode && msg.id && (msg.editedAt || msg.deletedAt)}
                <button class="chat-msg-action" onclick={() => toggleRevisions(msg)} aria-label="Show message history" title="Show message history">↺</button>
              {/if}
            </div>
            {#if revisionsByMessage[msg.id]}
              <div class="chat-msg-revisions">
                <strong>Message history</strong>
                {#each revisionsByMessage[msg.id] as revision (revision.id)}
                  <div class="chat-msg-revision"><span>{revision.kind}</span><small>{new Date(revision.createdAt).toLocaleString()}</small><p>{revision.content}</p></div>
                {/each}
              </div>
            {/if}
          </div>
        {/each}
        {#if sending}
          <div class="chat-msg chat-msg-assistant">
            <div class="chat-msg-role">{activeChat.tool}</div>
            <div class="chat-msg-content chat-typing">Thinking...</div>
          </div>
        {/if}
        <div bind:this={messagesEnd}></div>
      </div>

      {#if activeThreadID}
        <aside class="chat-thread-panel" aria-label="Message thread">
          <div class="chat-thread-header">
            <div><strong>Thread</strong><small>{threadReplyCount(threadRootMessage())} replies</small></div>
            <button class="chat-thread-task" onclick={openTaskCreator} title="Create a Planner task from this thread">Task</button>
            <button class="chat-thread-close" onclick={closeThread} aria-label="Close thread" title="Close thread">×</button>
          </div>
          {#if threadRootMessage()}
            {@const root = threadRootMessage()}
            <article class="chat-thread-root">
              <div class="chat-thread-author">{messageActorLabel(root, activeChat.tool)}
                {#if root.externalSource}<span class="chat-thread-source">{messageSourceLabel(root)}</span>{/if}
                {#if root.status && root.status !== "sent" && root.status !== "responded"}<span class="chat-thread-status">{root.status}</span>{/if}
                <time>{new Date(root.createdAt || root.timestamp).toLocaleString()}</time></div>
              {#if root.role === "assistant"}<div class="chat-thread-content">{@html renderMarkdown(root.content)}</div><!-- eslint-disable-line svelte/no-at-html-tags -->{:else}<div class="chat-thread-content">{root.content}</div>{/if}
              {#if root.context?.length}
                <div class="chat-msg-context chat-thread-context">
                  {#each root.context as ref (contextKey(ref))}
                    {#if ref.route}<button class="chat-msg-context-ref" class:chat-context-unavailable={ref.resolved && !ref.authorized} onclick={() => openContextRef(ref)} title="Open attached context">{ref.kind} · {ref.label} ↗</button>
                    {:else if ref.resolved && !ref.authorized}<span class="chat-context-unavailable">{ref.kind} · {ref.label} · unavailable</span>
                    {:else}<span>{ref.kind} · {ref.label}</span>{/if}
                  {/each}
                </div>
              {/if}
{#if root.attachments?.length}
              <div class="chat-attachments" aria-label="Root attachments">
                {#each root.attachments as attachment (attachment.id)}
                  <div class="chat-attachment-row">
                    <a class="chat-attachment" class:chat-attachment-unavailable={!attachment.route} href={attachmentHref(attachment)} download={attachment.route ? attachment.name : undefined} target="_blank" rel="noreferrer" title={attachment.route ? "Download attachment" : "Remote attachment metadata; file is not stored locally"}>
                      <span class="chat-attachment-icon" aria-hidden="true">{attachment.mediaType?.startsWith("image/") ? "▧" : "□"}</span>
                      <span class="chat-attachment-main"><strong>{attachment.name}</strong><small>{formatSize(attachment.sizeBytes || 0)} · {attachmentStatusLabel(attachment)}{#if attachment.sensitivity === "sensitive"} · sensitive{/if}</small></span>
                      <span aria-hidden="true">{attachment.route ? "↓" : "•"}</span>
                    </a>
                    {#if durableMode && attachment.status === "quarantined"}
                      <span class="chat-attachment-actions">
                        <button onclick={(event) => { event.preventDefault(); event.stopPropagation(); decideAttachment(attachment, "ready"); }} disabled={attachmentBusy[attachment.id]} title="Clear this file for agent and adapter use">Clear</button>
                        <button onclick={(event) => { event.preventDefault(); event.stopPropagation(); decideAttachment(attachment, "rejected"); }} disabled={attachmentBusy[attachment.id]} title="Reject and block this file">Reject</button>
                      </span>
                    {/if}
                  </div>
                {/each}
              </div>
            {/if}
              {#if root.receivedContext?.length}
                <details class="chat-received-context chat-thread-received-context">
                  <summary>What the agent received · {root.receivedContext.length} items</summary>
                  <div class="chat-received-context-list">
                    {#each root.receivedContext as item (item.agent + item.kind + item.entityId + item.source)}
                      <div class="chat-received-context-item">
                        <span class="chat-context-kind">{item.agent} · {item.kind}</span><strong>{item.label}</strong>
                        {#if item.sensitive}<em>Sensitive redacted</em>{/if}{#if item.authorized === false}<em class="chat-context-unavailable">Unavailable or not authorized</em>{/if}
                        {#if item.truncated}<em>Truncated</em>{/if}{#if item.snapshot}<small>{item.snapshot}</small>{/if}
                      </div>
                    {/each}
                  </div>
                </details>
              {/if}
              {#if root.artifacts?.length}
                <div class="chat-artifacts chat-thread-root-artifacts" aria-label="Linked artifacts">
                  {#each root.artifacts as artifact (artifact.id)}
                    <button class="chat-artifact" onclick={() => openArtifact(artifact)} disabled={!artifact.route} title={artifact.route ? "Open linked cockpit item" : "Artifact has no local route"}>
                      <span class="chat-artifact-kind">{artifact.kind}</span>
                      <span class="chat-artifact-main"><strong>{artifact.title}</strong>{#if artifact.kind === "causality"}<span class="chat-causality-chain" aria-label="Causality chain">{#each artifact.summary.split(" → ") as node, nodeIndex (nodeIndex)}<span class="chat-causality-node">{node}</span>{#if nodeIndex < artifact.summary.split(" → ").length - 1}<span class="chat-causality-arrow" aria-hidden="true">→</span>{/if}{/each}</span>{:else if artifact.summary}<small>{artifact.summary}</small>{/if}{#if artifact.sensitivity === "sensitive"}<small class="chat-artifact-sensitive">Sensitive evidence</small>{/if}</span>
                      <span class="chat-artifact-open" aria-hidden="true">{artifact.route ? "↗" : "·"}</span>
                    </button>
                  {/each}
                </div>
              {/if}
            </article>
            {@const threadTurns = (activeChat.activeTurns || []).filter(turn => (turn.status === "queued" || turn.status === "running") && turn.messageId === root.id)}
            {@const threadHistory = (activeChat.activeTurns || []).filter(turn => turn.messageId === root.id).sort((a, b) => String(a.createdAt || "").localeCompare(String(b.createdAt || "")))}
            {#if threadHistory.length > 0}
              <details class="chat-thread-turn-history" open>
                <summary>Agent activity · {threadHistory.length} turn{threadHistory.length === 1 ? "" : "s"}</summary>
                <div class="chat-thread-turn-list">
                  {#each threadHistory as turn (turn.id)}
                    <div class="chat-thread-turn-row">
                      <span class:chat-turn-state-active={turn.status === "running" || turn.status === "queued"} class:chat-turn-state-failed={turn.status === "failed" || turn.status === "interrupted"} class="chat-turn-state">{turn.status}</span>
                      <span class="chat-thread-turn-main"><strong>{turn.tool}{turn.model ? ` / ${turn.model}` : ""}</strong>{#if turn.totalTokens > 0}<small class="chat-thread-turn-usage">{turn.totalTokens.toLocaleString()} observed session tokens</small>{/if}{#if turn.costUsd > 0}<small class="chat-thread-turn-cost">~${turn.costUsd.toFixed(2)} session estimate</small>{/if}{#if turn.progress}<small class="chat-thread-turn-progress">{turn.progress}</small>{/if}{#if turn.error}<small class="chat-thread-turn-error">{turn.error}</small>{/if}</span>
                      <span class="chat-thread-turn-duration">{turnDuration(turn)}</span>
                      {#if ["failed", "cancelled", "interrupted"].includes(turn.status)}
                        <button class="chat-thread-turn-action" onclick={() => prepareRetry(turn)}>{turn.sessionId ? "Continue" : "Retry"}</button>
                      {/if}
                      {#if turn.sessionId}<button class="chat-thread-turn-action" onclick={() => openTurnSession(turn)} title="Open correlated provider session">Session</button><button class="chat-thread-turn-action" onclick={() => openTurnTerminal(turn)} title="Resume this session in a web terminal">Terminal</button>{/if}
                      <button class="chat-thread-turn-action" onclick={openAgentMonitor} title="Open Agent Monitor">Monitor</button>
                    </div>
                  {/each}
                </div>
              </details>
            {/if}
            {#if threadTurns.length > 0}
              <div class="chat-thread-activity" role="status">
                <span class="chat-turn-pulse" aria-hidden="true"></span>
                <span>Agent {threadTurns.some(turn => turn.status === "running") ? "working" : "queued"}</span>
                {#each threadTurns as turn (turn.id)}
                  <span class="chat-thread-activity-detail">{turn.tool}{turn.model ? ` / ${turn.model}` : ""}</span>{#if turn.progress}<small class="chat-turn-progress">{turn.progress}</small>{/if}
                  <button class="chat-turn-cancel" onclick={() => cancelTurn(turn)} title={`Stop ${turn.tool}`}>Stop</button>
                {/each}
              </div>
            {/if}
            {#each (activeChat.approvals || []).filter(approval => approval.threadId === activeThreadID) as approval (approval.id)}
              <div class="chat-thread-approval" class:chat-approval-pending={approval.state === "pending"}>
                <div><strong>{approvalLabel(approval)}</strong><small>{approval.capabilities?.join(" / ")}</small><small class="chat-approval-scope">{approvalActionLabel(approval)}</small><small class="chat-approval-scope">{approvalScopeLabel(approval.scope)}</small>{#if approval.reason}<small>{approval.reason}</small>{/if}{#if approval.resumeError}<small class="chat-approval-error">{approval.resumeError}</small>{/if}</div>
                {#if approval.state === "pending"}
                  <span class="chat-approval-actions">
                    <button class="chat-approval-approve" onclick={() => decideApproval(approval, "approved", "once")} disabled={approvalBusy[approval.id]} title="Resume this request only">Approve once</button>
                    <button class="chat-approval-remember" onclick={() => decideApproval(approval, "approved", "conversation")} disabled={approvalBusy[approval.id]} title="Allow these capabilities in this conversation for 24 hours">Allow 24h</button>
                    <button class="chat-approval-deny" onclick={() => decideApproval(approval, "denied")} disabled={approvalBusy[approval.id]}>Deny</button>
                  </span>
                {:else if approvalCanRetry(approval)}
                  <button class="chat-approval-approve" onclick={() => decideApproval(approval, "approved")} disabled={approvalBusy[approval.id]}>Retry resume</button>
                {:else if approval.decidedAt}<time>{new Date(approval.decidedAt).toLocaleString()}</time>{/if}
              </div>
            {/each}
          {/if}
            {#if threadBacklinks.length}
              <details class="chat-thread-backlinks" open>
                <summary>Related work · {threadBacklinks.length}</summary>
                <div class="chat-thread-backlink-list">
                  {#each threadBacklinks as backlink (backlink.id)}
                    <button class="chat-thread-backlink" onclick={() => openBacklink(backlink)}>
                      <span class="chat-context-kind">{backlink.kind}</span>
                      <span><strong>{backlink.label}</strong><small>{backlink.conversationId === activeChat.id ? "This conversation" : backlink.conversationId}</small></span>
                      <span aria-hidden="true">↗</span>
                    </button>
                  {/each}
                </div>
              </details>
            {/if}
          <div class="chat-thread-replies">
            {#if threadReplies().length === 0}
              <div class="chat-thread-empty">No replies yet. Send a message below to start this thread.</div>
            {:else}
              {#each threadReplies() as reply (reply.id)}
                {@const replyTurn = messageTurn(reply)}
                <article class="chat-thread-message" class:chat-thread-tool-call={reply.status === "tool_call"}>
                  <div class="chat-thread-author">{messageActorLabel(reply, activeChat.tool)}
                    {#if reply.externalSource}<span class="chat-thread-source">{messageSourceLabel(reply)}</span>{/if}
                    {#if reply.status && reply.status !== "sent" && reply.status !== "responded"}<span class="chat-thread-status">{reply.status}</span>{/if}
                    <time>{new Date(reply.createdAt || reply.timestamp).toLocaleString()}</time></div>
                  {#if reply.deletedAt || reply.status === "deleted"}<div class="chat-thread-content chat-msg-deleted">Message deleted</div>{:else if reply.status === "tool_call"}<div class="chat-thread-content chat-tool-call-content"><span class="chat-tool-call-glyph" aria-hidden="true">↳</span>{reply.content}</div>{:else if reply.role === "assistant"}<div class="chat-thread-content">{@html renderMarkdown(reply.content)}</div><!-- eslint-disable-line svelte/no-at-html-tags -->{:else}<div class="chat-thread-content">{reply.content}</div>{/if}
{#if reply.attachments?.length}
              <div class="chat-attachments" aria-label="Reply attachments">
                {#each reply.attachments as attachment (attachment.id)}
                  <div class="chat-attachment-row">
                    <a class="chat-attachment" class:chat-attachment-unavailable={!attachment.route} href={attachmentHref(attachment)} download={attachment.route ? attachment.name : undefined} target="_blank" rel="noreferrer" title={attachment.route ? "Download attachment" : "Remote attachment metadata; file is not stored locally"}>
                      <span class="chat-attachment-icon" aria-hidden="true">{attachment.mediaType?.startsWith("image/") ? "▧" : "□"}</span>
                      <span class="chat-attachment-main"><strong>{attachment.name}</strong><small>{formatSize(attachment.sizeBytes || 0)} · {attachmentStatusLabel(attachment)}{#if attachment.sensitivity === "sensitive"} · sensitive{/if}</small></span>
                      <span aria-hidden="true">{attachment.route ? "↓" : "•"}</span>
                    </a>
                    {#if durableMode && attachment.status === "quarantined"}
                      <span class="chat-attachment-actions">
                        <button onclick={(event) => { event.preventDefault(); event.stopPropagation(); decideAttachment(attachment, "ready"); }} disabled={attachmentBusy[attachment.id]} title="Clear this file for agent and adapter use">Clear</button>
                        <button onclick={(event) => { event.preventDefault(); event.stopPropagation(); decideAttachment(attachment, "rejected"); }} disabled={attachmentBusy[attachment.id]} title="Reject and block this file">Reject</button>
                      </span>
                    {/if}
                  </div>
                {/each}
              </div>
            {/if}
                  {#if reply.artifacts?.length}
                    <div class="chat-artifacts chat-artifacts-thread" aria-label="Linked artifacts">
                      {#each reply.artifacts as artifact (artifact.id)}
                        <button class="chat-artifact" onclick={() => openArtifact(artifact)} disabled={!artifact.route} title={artifact.route ? "Open linked cockpit item" : "Artifact has no local route"}>
                          <span class="chat-artifact-kind">{artifact.kind}</span>
                          <span class="chat-artifact-main"><strong>{artifact.title}</strong>{#if artifact.kind === "causality"}<span class="chat-causality-chain" aria-label="Causality chain">{#each artifact.summary.split(" → ") as node, nodeIndex (nodeIndex)}<span class="chat-causality-node">{node}</span>{#if nodeIndex < artifact.summary.split(" → ").length - 1}<span class="chat-causality-arrow" aria-hidden="true">→</span>{/if}{/each}</span>{:else if artifact.summary}<small>{artifact.summary}</small>{/if}{#if artifact.sensitivity === "sensitive"}<small class="chat-artifact-sensitive">Sensitive evidence</small>{/if}</span>
                          <span class="chat-artifact-open" aria-hidden="true">{artifact.route ? "↗" : "·"}</span>
                        </button>
                      {/each}
                    </div>
                  {/if}
                  {#if replyTurn && ["failed", "cancelled", "interrupted"].includes(replyTurn.status)}
                    <button class="chat-retry" onclick={() => prepareRetry(replyTurn)} title={replyTurn.sessionId ? "Continue the correlated provider session" : "Review and retry this request"}>{replyTurn.sessionId ? "Continue session" : "Retry"}</button>
                  {/if}
                  <button class="chat-thread-reply" onclick={() => setReplyTo(reply)}>Reply</button>
                </article>
              {/each}
            {/if}
          </div>
        </aside>
      {/if}
      {#if taskOpen}
        <div class="chat-task-overlay" role="presentation">
          <div class="chat-task-dialog" role="dialog" aria-modal="true" aria-labelledby="chat-task-title">
            <div class="chat-task-dialog-header"><div><strong id="chat-task-title">Create Planner task</strong><small>From this thread · {threadRootMessage()?.context?.length || 0} context refs</small></div><button class="chat-thread-close" onclick={() => { taskOpen = false; }} aria-label="Close task dialog">×</button></div>
            {#if boardOptions.length === 0}
              <p class="chat-task-empty">No boards are available. Create one in Planner first.</p>
            {/if}
            {#if boardOptions.length > 0}
              <label class="chat-task-field">Board<select bind:value={taskForm.board}>{#each boardOptions as board (board.name)}<option value={board.name}>{board.name}{board.project ? " · " + board.project : ""}</option>{/each}</select></label>
              <label class="chat-task-field">Title<input bind:value={taskForm.title} maxlength="120" /></label>
              <label class="chat-task-field">Priority<select bind:value={taskForm.priority}><option value="low">Low</option><option value="medium">Medium</option><option value="high">High</option><option value="urgent">Urgent</option></select></label>
              <label class="chat-task-field">Description<textarea rows="5" bind:value={taskForm.description}></textarea></label>
              {#if taskError}<p class="chat-policy-error" role="alert">{taskError}</p>{/if}
              <div class="chat-task-dialog-actions"><button class="btn-secondary" onclick={() => { taskOpen = false; }}>Cancel</button><button class="btn-primary" onclick={createTaskFromThread} disabled={taskBusy || !taskForm.board || !taskForm.title.trim()}>{taskBusy ? "Creating..." : "Create task"}</button></div>
            {/if}
          </div>
        </div>
      {/if}
      </div>
      <div class="chat-input-area">
        {#if replyTo || activeThreadID}
          <div class="chat-reply-banner">
            <span>{replyTo ? `Replying to ${replyTo.tool || replyTo.role || "message"} in thread` : "Replying in thread"}</span>
            <button onclick={() => replyTo ? clearReply() : closeThread()} aria-label="Clear reply target" title="Clear reply target">×</button>
          </div>
        {/if}
        {#if resumeSessionID}
          <div class="chat-resume-banner" role="status">
            <span>Continuing {msgTool || activeChat.tool} session · {resumeSessionID.slice(0, 12)}…</span>
            <button onclick={() => { resumeSessionID = ""; }} aria-label="Start a fresh retry" title="Start a fresh retry">Fresh retry</button>
          </div>
        {/if}
        {#if attachedContext.length > 0}
          <div class="chat-context-chips" aria-label="Attached context">
            {#each attachedContext as ref (contextKey(ref))}
              <span class="chat-context-chip-wrap">
                <button class="chat-context-chip" class:chat-context-unavailable={ref.resolved && !ref.authorized} onclick={() => removeContext(ref)} title="Remove context"><span>{ref.kind}</span> {ref.label} <b aria-hidden="true">×</b></button>
                {#if ref.route}<button class="chat-context-chip-open" onclick={() => openContextRef(ref)} title="Open context source" aria-label={`Open ${ref.label}`}>↗</button>{/if}
              </span>
            {/each}
          </div>
        {/if}
        {#if durableMode && selectedFiles.length > 0}
          <div class="chat-selected-files" aria-label="Files ready to attach">
            {#each selectedFiles as file, index (file.name + file.lastModified + index)}
              <span class="chat-selected-file"><span>{file.name}</span><small>{formatSize(file.size)}</small><button onclick={() => removeSelectedFile(index)} aria-label={`Remove ${file.name}`} title="Remove file">×</button></span>
            {/each}
          </div>
        {/if}
        {#if durableMode}<input bind:this={attachmentInput} class="chat-file-input" type="file" multiple onchange={chooseFiles} aria-label="Choose files to attach" />{/if}
        <div class="chat-context-toolbar">
          {#if durableMode}<button class="chat-attach-button" onclick={() => attachmentInput?.click()} disabled={sending} title="Attach files">Attach</button>{/if}
          <button class="chat-context-toggle" onclick={() => { contextOpen = !contextOpen; if (contextOpen) searchContext(); }} aria-expanded={contextOpen}>
            + Context
          </button>
          {#if attachedContext.length > 0}
            <span class="chat-context-count">{attachedContext.length} attached</span>
          {/if}
        </div>
        {#if contextOpen}
          <div class="chat-context-picker">
            <div class="chat-context-search-row">
              <input class="chat-context-search" bind:value={contextQuery} oninput={searchContext} onkeydown={(e) => e.key === "Enter" && searchContext()} placeholder="Search sessions, findings, tools, tasks..." aria-label="Search context" />
              <button class="chat-context-inventory" onclick={attachInventory}>Inventory</button>
              <button class="chat-context-inventory" onclick={attachBehavior}>Behavior</button>
              <button class="chat-context-inventory" onclick={searchHistory} disabled={!contextQuery.trim()}>History</button>
            </div>
            {#if contextSearching}
              <div class="chat-context-empty">Searching context...</div>
            {:else if contextCandidates.length === 0}
              <div class="chat-context-empty">No context matches yet.</div>
            {:else}
              <div class="chat-context-results">
                {#each contextCandidates as ref (contextKey(ref))}
                  <button class="chat-context-result" onclick={() => attachContext(ref)}>
                    <span class="chat-context-kind">{ref.kind}</span>
                    <span class="chat-context-result-main"><strong>{ref.label}</strong><small>{ref.snapshot}</small>{#if ref.availability}<small>{ref.availability}</small>{/if}{#if ref.sensitive}<em>Approval required</em>{/if}</span>
                    <span class="chat-context-add">+</span>
                  </button>
                {/each}
              </div>
            {/if}
          </div>
        {/if}
        {#if durableMode}
          <details class="chat-approval-options">
            <summary>
              <span>Preflight capabilities</span>
              {#if requestedCapabilities.length}<b>{requestedCapabilities.length} selected</b>{/if}
            </summary>
            <p>Selected capabilities pause the request for your approval before an agent starts.</p>
            <input class="chat-approval-reason" bind:value={approvalReason} placeholder="Why should this agent perform the selected actions?" aria-label="Approval reason" />
            <div class="chat-capability-grid">
              <label><input type="checkbox" checked={requestedCapabilities.includes("write")} onchange={() => toggleCapability("write")} /> Write files</label>
              <label><input type="checkbox" checked={requestedCapabilities.includes("network")} onchange={() => toggleCapability("network")} /> Network / API</label>
              <label><input type="checkbox" checked={requestedCapabilities.includes("github")} onchange={() => toggleCapability("github")} /> GitHub changes</label>
              <label><input type="checkbox" checked={requestedCapabilities.includes("sensitive-read")} onchange={() => toggleCapability("sensitive-read")} /> Sensitive reads</label>
              <label><input type="checkbox" checked={requestedCapabilities.includes("terminal")} onchange={() => toggleCapability("terminal")} /> Terminal access</label>
              <label><input type="checkbox" checked={requestedCapabilities.includes("destructive")} onchange={() => toggleCapability("destructive")} /> Destructive actions</label>
            </div>
          </details>
        {/if}
        {#if mentionQuery !== null && mentionCandidates.length > 0}
          <div class="chat-mention-menu" role="listbox" aria-label="Mention an agent">
            <span class="chat-mention-hint">Mention an agent</span>
            {#each mentionCandidates as agent (agent)}
              <button class="chat-mention-option" onclick={() => insertMention(agent)} role="option" aria-selected="false">
                <span class="chat-mention-avatar">{agent.slice(0, 1).toUpperCase()}</span><span>@{agent}</span>
              </button>
            {/each}
          </div>
        {/if}
        <div class="chat-input-row">
          <textarea
            class="chat-input"
            bind:value={messageInput} oninput={updateMentionQuery}
            onkeydown={handleKey}
            placeholder={activeThreadID ? "Reply in thread... (Enter to send, Shift+Enter for newline)" : "Type a message... (Enter to send, Shift+Enter for newline)"}
            rows="2"
            disabled={sending}
          ></textarea>
          <button class="chat-send-btn" onclick={sendMessage} disabled={(!messageInput.trim() && selectedFiles.length === 0) || sending}>
            {sending ? '...' : 'Send'}
          </button>
        </div>
        <div class="chat-input-opts">
          <select class="chat-opt-select" bind:value={msgTool} title="Tool for this message">
            <option value="">{activeChat.tool}</option>
            {#each runnableTools.filter(t => t.installed && t.id !== activeChat.tool) as t (t.id)}
              <option value={t.id}>{t.name}</option>
            {/each}
          </select>
          <select class="chat-opt-select" bind:value={msgModel} title="Model for this message">
            <option value="">{activeChat.model || 'default'}</option>
            {#each modelsForTool(msgTool || activeChat.tool) as m (m)}
              <option value={m}>{m}</option>
            {/each}
          </select>
          <span class="chat-opt-hint">Override per message</span>
          {#if durableMode && activeChat.kind !== "dm"}
            <span class="chat-activation-hint">Use @agent to activate</span>
          {/if}
        </div>
      </div>
    {:else}
      <div class="chat-placeholder">
        <p>Select a chat or create a new one.</p>
        <p class="chat-placeholder-hint">Chats have VibeCockpit MCP — ask the agent to create tickets, schedule jobs, check session costs, or work on files in a project.</p>
      </div>
    {/if}
  </div>
</div>

<style>
  .chat-page { display: flex; height: calc(100vh - 110px); min-height: 0; overflow: hidden; }
  .chat-mobile-bar { display: none; }
  .chat-mobile-sidebar-toggle { border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--surface); color: var(--text); padding: .35rem .55rem; font: inherit; font-size: .72rem; cursor: pointer; }

  .chat-sidebar {
    width: 220px; flex-shrink: 0; border-right: 1px solid var(--border);
    padding: .5rem; overflow-y: auto; background: var(--bg);
  }
  .chat-new-btn {
    width: 100%; padding: .5rem; border: 1px dashed var(--border); border-radius: var(--radius-sm);
    background: none; color: var(--primary); font-family: inherit; font-size: .82rem;
    font-weight: 600; cursor: pointer; margin-bottom: .5rem;
  }
  .chat-new-btn:hover { background: var(--primary-glow, rgba(99,102,241,.06)); }
  .chat-sidebar-search { position: relative; margin: 0 0 .55rem; }
  .chat-sidebar-search-input { width: 100%; box-sizing: border-box; padding: .42rem 1.7rem .42rem .55rem; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--surface); color: var(--text); font: inherit; font-size: .72rem; }
  .chat-sidebar-search-input:focus { outline: none; border-color: var(--primary); }
  .chat-sidebar-search-clear { position: absolute; right: .25rem; top: 50%; transform: translateY(-50%); border: 0; background: none; color: var(--text-muted); cursor: pointer; font-size: .95rem; line-height: 1; }
  .chat-search-results { margin: -.2rem 0 .55rem; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--surface); overflow: hidden; }
  .chat-search-empty { padding: .65rem .55rem; color: var(--text-muted); font-size: .68rem; }
  .chat-search-result { display: flex; flex-direction: column; gap: .16rem; width: 100%; padding: .5rem .55rem; border: 0; border-bottom: 1px solid var(--border); background: transparent; color: var(--text); text-align: left; cursor: pointer; font: inherit; }
  .chat-search-result:last-child { border-bottom: 0; }
  .chat-search-result:hover { background: var(--primary-glow, rgba(99,102,241,.06)); }
  .chat-search-result-title { font-size: .7rem; font-weight: 650; }
  .chat-search-result-content { display: -webkit-box; overflow: hidden; color: var(--text-muted); font-size: .68rem; line-height: 1.35; -webkit-box-orient: vertical; -webkit-line-clamp: 2; }
  .chat-search-result-meta { color: var(--text-muted); font-size: .6rem; }
  .chat-sidebar-empty { text-align: center; padding: 1rem; font-size: .8rem; color: var(--text-muted); }
  .chat-sidebar-section { margin: .75rem .35rem .3rem; color: var(--text-muted); font-size: .62rem; font-weight: 700; letter-spacing: .08em; text-transform: uppercase; }
  .chat-item-prefix { display: inline-block; width: 1rem; color: var(--text-muted); font-weight: 500; }

  .chat-sidebar-section-discover { color: var(--primary); }
  .chat-discover-item { display: flex; align-items: center; gap: .35rem; padding: .34rem .5rem; border: 1px dashed var(--border); margin: .15rem .35rem; border-radius: var(--radius-sm); }
  .chat-discover-copy { min-width: 0; flex: 1; }
  .chat-discover-copy .chat-item-name { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .chat-join-btn { flex-shrink: 0; border: 1px solid var(--primary); border-radius: var(--radius-sm); background: transparent; color: var(--primary); padding: .18rem .42rem; font: inherit; font-size: .68rem; cursor: pointer; }
  .chat-item {
    width: 100%; padding: .5rem .6rem; border: 1px solid var(--border); border-radius: var(--radius-sm);
    background: var(--surface); cursor: pointer; font-family: inherit; color: var(--text);
    text-align: left; margin-bottom: .3rem; transition: border-color .15s;
  }
  .chat-item:hover { border-color: var(--primary); }
  .chat-item-active { border-color: var(--primary); background: var(--primary-glow, rgba(99,102,241,.06)); }
  .chat-item-name { font-size: .82rem; font-weight: 600; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .chat-item-meta { font-size: .68rem; color: var(--text-muted); }
  .chat-item-meta { display: flex; align-items: center; gap: .35rem; }
  .chat-item-unread { min-width: 1rem; padding: .05rem .25rem; border-radius: 999px; background: var(--primary); color: white; font-size: .6rem; font-weight: 700; text-align: center; }

  .chat-main { flex: 1; display: flex; flex-direction: column; min-width: 0; min-height: 0; overflow: hidden; }
  .chat-workspace { position: relative; flex: 1; min-height: 0; display: flex; overflow: hidden; }

  .chat-header {
    display: flex; justify-content: space-between; align-items: center;
    padding: .6rem 1rem; border-bottom: 1px solid var(--border); background: var(--surface);
  }
  .chat-header-name { font-weight: 600; font-size: .9rem; }
  .chat-live-status { display: inline-flex; align-items: center; gap: .22rem; margin-left: .4rem; font-size: .62rem; font-weight: 700; text-transform: uppercase; letter-spacing: .03em; color: var(--text-muted); }
  .chat-live-status::before { content: ""; width: .38rem; height: .38rem; border-radius: 50%; background: currentColor; }
  .chat-live-live { color: var(--success, #22c55e); }
  .chat-live-connecting, .chat-live-reconnecting { color: var(--warning, #f59e0b); }
  .chat-live-offline { color: var(--text-muted); }
  .chat-durable-badge { display: inline-flex; margin-left: .35rem; padding: .12rem .35rem; border: 1px solid var(--primary); border-radius: 999px; color: var(--primary); font-size: .62rem; font-weight: 700; text-transform: uppercase; letter-spacing: .04em; vertical-align: middle; }
  .chat-adapter-status { display: inline-flex; align-items: center; margin-left: .35rem; padding: .12rem .32rem; border: 1px solid var(--border); border-radius: 999px; color: var(--text-muted); font-size: .6rem; font-weight: 700; text-transform: uppercase; letter-spacing: .035em; }
  .chat-adapter-connected { border-color: color-mix(in srgb, var(--success, #16a34a) 45%, var(--border)); color: var(--success, #16a34a); }
  .chat-adapter-degraded, .chat-adapter-error, .chat-adapter-misconfigured { border-color: color-mix(in srgb, var(--warning, #f59e0b) 55%, var(--border)); color: var(--warning, #b45309); }
  .chat-adapter-stopped { color: var(--text-muted); }
  .chat-header-meta { font-size: .75rem; color: var(--text-muted); margin-left: .5rem; }
  .chat-header-topic { display: block; margin-top: .18rem; max-width: min(60vw, 520px); overflow: hidden; color: var(--text-muted); font-size: .68rem; text-overflow: ellipsis; white-space: nowrap; }
  .chat-header-actions { display: flex; align-items: center; gap: .4rem; }
  .chat-thread-task { margin-left: auto; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--surface); color: var(--text-muted); padding: .2rem .45rem; font: inherit; font-size: .65rem; cursor: pointer; }
  .chat-thread-task:hover { border-color: var(--primary); color: var(--primary); }
  .chat-policy-toggle { background: var(--bg); border: 1px solid var(--border); border-radius: var(--radius-sm); padding: .25rem .5rem; font: inherit; font-size: .7rem; cursor: pointer; color: var(--text); }
  .chat-policy-toggle:hover { border-color: var(--primary); color: var(--primary); }
  .chat-files-toggle {
    background: var(--bg); border: 1px solid var(--border); border-radius: var(--radius-sm);
    padding: .25rem .5rem; font-size: .72rem; cursor: pointer; color: var(--text); font-family: inherit;
  }
  .chat-files-toggle:hover { border-color: var(--primary); color: var(--primary); }
  .chat-delete-btn { background: none; border: none; cursor: pointer; font-size: 1rem; opacity: .5; }
  .chat-delete-btn:hover { opacity: 1; }

  .chat-turn-banner {
    display: flex; align-items: center; gap: .55rem; padding: .55rem 1rem;
    border-bottom: 1px solid var(--border); background: color-mix(in srgb, var(--primary) 7%, var(--surface));
    font-size: .78rem; color: var(--text);
  }
  .chat-turn-pulse {
    width: .55rem; height: .55rem; flex: 0 0 auto; border-radius: 50%;
    background: var(--primary); box-shadow: 0 0 0 4px color-mix(in srgb, var(--primary) 16%, transparent);
    animation: chat-pulse 1.5s ease-in-out infinite;
  }
  .chat-turn-progress { display: block; max-width: 42rem; margin-top: .15rem; color: var(--text-muted); font-size: .66rem; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .chat-turn-detail { margin-left: .45rem; color: var(--text-muted); }
  .chat-turn-hint { margin-left: auto; color: var(--text-muted); font-size: .7rem; }
  .chat-turn-cancel { margin-left: .3rem; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--surface); color: var(--text-muted); padding: .12rem .3rem; font: inherit; font-size: .62rem; cursor: pointer; }
  .chat-turn-cancel:hover { border-color: var(--danger, #ef4444); color: var(--danger, #ef4444); }
  .chat-approvals { display: flex; flex-direction: column; gap: .35rem; padding: .55rem 1rem; border-bottom: 1px solid var(--border); background: color-mix(in srgb, var(--warning, #f59e0b) 7%, var(--surface)); }
  .chat-approval { display: flex; align-items: center; gap: .7rem; padding: .45rem .55rem; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--surface); font-size: .72rem; }
  .chat-approval-pending { border-color: color-mix(in srgb, var(--warning, #f59e0b) 55%, var(--border)); }
  .chat-approval-main { display: flex; flex-direction: column; gap: .12rem; min-width: 0; flex: 1; }
  .chat-approval-main span { color: var(--primary); font-size: .65rem; text-transform: uppercase; letter-spacing: .03em; }
  .chat-approval-main small, .chat-approval time { color: var(--text-muted); font-size: .65rem; }
  .chat-approval-error { color: var(--danger, #ef4444) !important; }
  .chat-approval-actions { display: flex; gap: .3rem; flex-shrink: 0; }
  .chat-approval-actions button { border: 1px solid var(--border); border-radius: var(--radius-sm); padding: .22rem .45rem; font: inherit; font-size: .68rem; cursor: pointer; }
  .chat-approval-approve { color: var(--success, #22c55e); background: color-mix(in srgb, var(--success, #22c55e) 8%, var(--surface)); }
  .chat-approval-remember { color: var(--primary); background: color-mix(in srgb, var(--primary) 8%, var(--surface)); }
  .chat-approval-scope { color: var(--text-muted); font-size: .62rem; }
  .chat-approval-deny { color: var(--danger, #ef4444); background: var(--surface); }
  .chat-approval-actions button:disabled { opacity: .5; cursor: wait; }
  .chat-msg-status { margin-left: .4rem; color: var(--primary); text-transform: none; font-weight: 500; }
  .chat-msg-source, .chat-thread-source { display: inline-flex; align-items: center; margin-left: .35rem; padding: .08rem .3rem; border: 1px solid var(--border); border-radius: 999px; color: var(--text-muted); font-size: .58rem; font-weight: 600; text-transform: none; letter-spacing: 0; }
  .chat-thread-status { color: var(--primary); font-size: .6rem; font-weight: 500; text-transform: none; }
  @keyframes chat-pulse {
    50% { opacity: .35; transform: scale(.85); }
  }
  .chat-msg-context { display: flex; flex-wrap: wrap; gap: .25rem; margin-top: .45rem; }
  .chat-msg-context-ref { border: 1px solid var(--border); border-radius: 999px; padding: .16rem .38rem; background: var(--bg); color: var(--text-muted); cursor: pointer; font: inherit; font-size: .65rem; }
  .chat-msg-context-ref:hover { border-color: var(--primary); color: var(--text); }
  .chat-context-unavailable { border-color: color-mix(in srgb, var(--warning, #f59e0b) 55%, var(--border)); color: var(--warning, #f59e0b) !important; }
  .chat-context-chip-wrap { display: inline-flex; align-items: stretch; }
  .chat-msg-context span, .chat-context-chip {
    border: 1px solid var(--border); border-radius: 999px; padding: .16rem .38rem;
    background: var(--bg); color: var(--text-muted); font-size: .65rem;
  }
  .chat-context-toolbar { display: flex; align-items: center; gap: .4rem; margin-bottom: .35rem; }
  .chat-context-toggle, .chat-context-inventory {
    border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--bg);
    color: var(--text); padding: .22rem .45rem; font: inherit; font-size: .7rem; cursor: pointer;
  }
  .chat-context-toggle:hover, .chat-context-inventory:hover { border-color: var(--primary); color: var(--primary); }
  .chat-context-count { color: var(--text-muted); font-size: .68rem; }
  .chat-context-chips { display: flex; flex-wrap: wrap; gap: .25rem; margin-bottom: .35rem; }
  .chat-context-chip { cursor: pointer; font-family: inherit; }
  .chat-context-chip:hover { border-color: var(--primary); color: var(--text); }
  .chat-context-chip span, .chat-context-kind { color: var(--primary); text-transform: uppercase; font-size: .58rem; font-weight: 700; }
  .chat-context-picker { border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--bg); margin-bottom: .45rem; padding: .45rem; }
  .chat-context-search-row { display: flex; gap: .35rem; }
  .chat-context-search { min-width: 0; flex: 1; padding: .35rem .45rem; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--surface); color: var(--text); font: inherit; font-size: .76rem; }
  .chat-context-search:focus { outline: none; border-color: var(--primary); }
.chat-file-input { position: absolute; width: 1px; height: 1px; overflow: hidden; opacity: 0; pointer-events: none; }
  .chat-selected-files { display: flex; align-items: center; gap: .3rem; flex-wrap: wrap; margin-bottom: .35rem; }
  .chat-selected-file { display: inline-flex; align-items: center; gap: .3rem; max-width: 100%; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--surface); padding: .2rem .3rem .2rem .4rem; font-size: .67rem; }
  .chat-selected-file > span { max-width: 13rem; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .chat-selected-file small { color: var(--text-muted); font-size: .6rem; }
  .chat-selected-file button { border: 0; background: transparent; color: var(--text-muted); cursor: pointer; font: inherit; line-height: 1; padding: 0 .1rem; }
  .chat-selected-file button:hover { color: var(--danger, #ef4444); }
  .chat-attach-button { border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--surface); color: var(--text-muted); cursor: pointer; font: inherit; font-size: .68rem; padding: .22rem .42rem; }
  .chat-attach-button:hover:not(:disabled) { border-color: var(--primary); color: var(--primary); }
  .chat-attach-button:disabled { cursor: wait; opacity: .6; }
  .chat-context-results { display: flex; flex-direction: column; gap: .2rem; margin-top: .4rem; max-height: 180px; overflow-y: auto; }
  .chat-context-result { display: flex; align-items: center; gap: .45rem; width: 100%; border: 1px solid transparent; border-radius: var(--radius-sm); background: transparent; color: var(--text); padding: .35rem; text-align: left; cursor: pointer; font: inherit; }
  .chat-context-result:hover { border-color: var(--border); background: var(--surface); }
  .chat-context-result-main { display: flex; flex-direction: column; min-width: 0; flex: 1; }
  .chat-context-result-main strong { font-size: .72rem; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .chat-context-result-main small { color: var(--text-muted); font-size: .65rem; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .chat-context-add { color: var(--primary); font-weight: 700; }
  .chat-context-empty { padding: .5rem .25rem .2rem; color: var(--text-muted); font-size: .7rem; }
  .chat-received-context { margin-top: .45rem; border-top: 1px solid var(--border); padding-top: .3rem; font-size: .65rem; }
  .chat-received-context summary { cursor: pointer; color: var(--text-muted); }
  .chat-received-context-list { display: flex; flex-direction: column; gap: .25rem; margin-top: .3rem; }
  .chat-received-context-item { display: flex; align-items: baseline; gap: .3rem; flex-wrap: wrap; color: var(--text-muted); }
  .chat-received-context-item strong { color: var(--text); font-size: .67rem; }

.chat-attachments { display: flex; flex-direction: column; gap: .25rem; margin-top: .45rem; max-width: 32rem; }
  .chat-attachment-row { display: flex; align-items: stretch; gap: .3rem; min-width: 0; }
  .chat-attachment { display: flex; align-items: center; gap: .45rem; min-width: 0; flex: 1; box-sizing: border-box; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--bg); color: var(--text); padding: .38rem .45rem; text-decoration: none; }
  .chat-attachment:hover { border-color: var(--primary); background: var(--surface); }
  .chat-attachment-unavailable { cursor: default; opacity: .78; }
  .chat-attachment-unavailable:hover { border-color: var(--border); background: var(--bg); }
  .chat-attachment-icon { display: inline-flex; align-items: center; justify-content: center; width: 1.35rem; height: 1.35rem; border: 1px solid var(--border); color: var(--primary); font-size: .85rem; }
  .chat-attachment-main { display: flex; flex-direction: column; min-width: 0; flex: 1; gap: .08rem; }
  .chat-attachment-main strong { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: .68rem; }
  .chat-attachment-main small { overflow: hidden; color: var(--text-muted); text-overflow: ellipsis; white-space: nowrap; font-size: .61rem; }
  .chat-attachment-actions { display: flex; flex-direction: column; gap: .2rem; justify-content: center; }
  .chat-attachment-actions button { border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--surface); color: var(--text-muted); padding: .15rem .3rem; font: inherit; font-size: .6rem; cursor: pointer; white-space: nowrap; }
  .chat-attachment-actions button:first-child { color: var(--success, #22c55e); }
  .chat-attachment-actions button:last-child { color: var(--danger, #ef4444); }
  .chat-attachment-actions button:hover:not(:disabled) { border-color: currentColor; }
  .chat-attachment-actions button:disabled { opacity: .55; cursor: wait; }
  .chat-artifacts { display: flex; flex-direction: column; gap: .25rem; margin-top: .45rem; max-width: 32rem; }
  .chat-causality-chain { display: flex; align-items: center; flex-wrap: wrap; gap: .2rem; margin-top: .2rem; color: var(--text-muted); font-size: .61rem; line-height: 1.3; }
  .chat-causality-node { padding: .12rem .24rem; border: 1px solid color-mix(in srgb, var(--primary) 28%, var(--border)); border-radius: 999px; background: color-mix(in srgb, var(--primary) 5%, var(--surface)); }
  .chat-causality-arrow { color: var(--primary); font-weight: 700; }
  .chat-artifacts-thread { margin-top: .45rem; }
  .chat-artifact { display: flex; align-items: center; gap: .45rem; width: 100%; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--bg); color: var(--text); padding: .35rem .45rem; text-align: left; cursor: pointer; font: inherit; }
  .chat-artifact:hover:not(:disabled) { border-color: var(--primary); background: var(--surface); }
  .chat-artifact:disabled { cursor: default; opacity: .72; }
  .chat-artifact-kind { flex: 0 0 auto; color: var(--primary); font-size: .58rem; font-weight: 700; text-transform: uppercase; }
  .chat-artifact-main { display: flex; flex-direction: column; min-width: 0; flex: 1; gap: .08rem; }
  .chat-artifact-main strong { overflow: hidden; font-size: .68rem; text-overflow: ellipsis; white-space: nowrap; }
  .chat-artifact-main small { overflow: hidden; color: var(--text-muted); font-size: .62rem; text-overflow: ellipsis; white-space: nowrap; }
  .chat-artifact-sensitive { color: var(--warning, #f59e0b) !important; font-weight: 650; }
  .chat-artifact-open { color: var(--text-muted); font-size: .75rem; }
  .chat-approval-reason { width: 100%; box-sizing: border-box; margin-bottom: .45rem; padding: .35rem .45rem; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--surface); color: var(--text); font: inherit; font-size: .7rem; }
  .chat-received-context-item small { width: 100%; color: var(--text-muted); white-space: pre-wrap; word-break: break-word; }
  .chat-received-context-item em { color: var(--warning, #f59e0b); font-style: normal; font-size: .58rem; }
  .chat-approval-options { margin-bottom: .45rem; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--bg); padding: .35rem .45rem; font-size: .7rem; }
  .chat-approval-options summary { display: flex; justify-content: space-between; cursor: pointer; color: var(--text); font-weight: 600; }
  .chat-approval-options summary b { color: var(--warning, #f59e0b); font-size: .65rem; }
  .chat-approval-options p { margin: .35rem 0; color: var(--text-muted); font-size: .65rem; }
  .chat-mention-menu { display: flex; align-items: center; gap: .25rem; flex-wrap: wrap; margin-bottom: .35rem; padding: .3rem .4rem; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--bg); }
  .chat-mention-hint { color: var(--text-muted); font-size: .65rem; margin-right: .15rem; }
  .chat-mention-option { display: inline-flex; align-items: center; gap: .25rem; border: 1px solid var(--border); border-radius: 999px; padding: .18rem .38rem; background: var(--surface); color: var(--text); cursor: pointer; font: inherit; font-size: .68rem; }
  .chat-mention-option:hover { border-color: var(--primary); color: var(--primary); }
  .chat-mention-avatar { display: inline-flex; align-items: center; justify-content: center; width: .9rem; height: .9rem; border-radius: 50%; background: var(--primary-glow, rgba(99,102,241,.12)); color: var(--primary); font-size: .58rem; font-weight: 700; }
  .chat-capability-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: .3rem; }
  .chat-capability-grid label { display: flex; align-items: center; gap: .25rem; color: var(--text-muted); font-size: .68rem; }

  .chat-task-overlay { position: absolute; inset: 0; z-index: 20; display: grid; place-items: center; padding: 1rem; background: color-mix(in srgb, var(--bg) 72%, transparent); }
  .chat-task-dialog { width: min(34rem, 100%); display: flex; flex-direction: column; gap: .6rem; padding: .85rem; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--surface); box-shadow: 0 16px 40px rgba(0,0,0,.2); }
  .chat-task-dialog-header { display: flex; align-items: flex-start; gap: .5rem; }
  .chat-task-dialog-header > div { display: flex; flex-direction: column; gap: .15rem; min-width: 0; flex: 1; }
  .chat-task-dialog-header strong { font-size: .82rem; }
  .chat-task-dialog-header small, .chat-task-empty { color: var(--text-muted); font-size: .67rem; }
  .chat-task-field { display: flex; flex-direction: column; gap: .2rem; color: var(--text-muted); font-size: .68rem; }
  .chat-task-field input, .chat-task-field select, .chat-task-field textarea { box-sizing: border-box; width: 100%; padding: .38rem .45rem; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--bg); color: var(--text); font: inherit; font-size: .72rem; }
  .chat-task-field textarea { resize: vertical; }
  .chat-task-dialog-actions { display: flex; justify-content: flex-end; gap: .4rem; }
  .chat-policy-panel { display: flex; flex-direction: column; gap: .45rem; padding: .55rem 1rem; border-bottom: 1px solid var(--border); background: color-mix(in srgb, var(--primary) 5%, var(--bg)); }
  .chat-policy-heading { display: flex; flex-direction: column; gap: .12rem; }
  .chat-policy-heading strong { font-size: .75rem; }
  .chat-policy-heading span { color: var(--text-muted); font-size: .65rem; }
  .chat-policy-columns { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: .8rem; }
  .chat-policy-columns > div { display: flex; flex-direction: column; gap: .2rem; }
  .chat-policy-columns label { color: var(--text-muted); font-size: .67rem; }
  .chat-policy-label { margin-bottom: .1rem; color: var(--text); font-size: .65rem; font-weight: 700; text-transform: uppercase; letter-spacing: .04em; }
  .chat-policy-empty { color: var(--text-muted); font-size: .67rem; }
  .chat-policy-help { color: var(--text-muted); font-size: .62rem; margin-bottom: .08rem; }
  .chat-policy-events-label { margin-top: .35rem; }
  .chat-policy-events { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: .2rem .5rem; }
  .chat-policy-error { margin: 0; color: var(--danger, #ef4444); font-size: .67rem; }
  .chat-policy-grants { margin-top: .55rem; padding-top: .45rem; border-top: 1px solid var(--border); }
  .chat-policy-grant { display: flex; justify-content: space-between; gap: .5rem; color: var(--text); font-size: .68rem; padding: .2rem 0; }
  .chat-policy-grant time { color: var(--text-muted); }
  .chat-policy-grant > span:first-child { display: inline-flex; flex-direction: column; gap: .08rem; min-width: 0; }
  .chat-policy-grant-scope { color: var(--text-muted); font-size: .61rem; }
  .chat-policy-grant-actions { display: inline-flex; align-items: center; gap: .35rem; }
  .chat-policy-grant-actions button { border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--surface); color: var(--danger, #ef4444); padding: .12rem .28rem; font: inherit; font-size: .61rem; cursor: pointer; }
  .chat-policy-grant-actions button:disabled { opacity: .5; cursor: wait; }
  .chat-participants { display: flex; align-items: center; flex-wrap: wrap; gap: .3rem; padding: .35rem 1rem; border-bottom: 1px solid var(--border); background: var(--bg); }
  .chat-participants-label { color: var(--text-muted); font-size: .65rem; text-transform: uppercase; font-weight: 700; }
  .chat-participant { display: inline-flex; align-items: center; gap: .2rem; padding: .16rem .35rem .16rem .42rem; border: 1px solid var(--border); border-radius: 999px; background: var(--surface); color: var(--text); font-size: .68rem; }
  .chat-participant-remove { border: 0; background: transparent; color: var(--text-muted); cursor: pointer; font: inherit; line-height: 1; padding: 0 .05rem; }
  .chat-participant-remove:hover { color: var(--danger, #ef4444); }
  .chat-participants-empty { color: var(--text-muted); font-size: .68rem; }
  .chat-members-toggle { margin-left: auto; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--surface); color: var(--text); cursor: pointer; font: inherit; font-size: .68rem; padding: .2rem .42rem; }
  .chat-members-toggle:hover { border-color: var(--primary); color: var(--primary); }
  .chat-members-panel { display: flex; flex-direction: column; gap: .45rem; padding: .55rem 1rem; border-bottom: 1px solid var(--border); background: var(--bg); }
  .chat-members-panel > div:first-child { display: flex; flex-direction: column; gap: .1rem; }
  .chat-members-panel strong { font-size: .72rem; }
  .chat-members-panel span { color: var(--text-muted); font-size: .65rem; }
  .chat-member-options { display: flex; flex-wrap: wrap; gap: .3rem; }
  .chat-member-option { display: inline-flex; align-items: center; gap: .35rem; border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--surface); color: var(--text); cursor: pointer; font: inherit; padding: .3rem .45rem; text-align: left; }
  .chat-member-option:hover { border-color: var(--primary); }
  .chat-member-option > span:nth-child(2) { display: flex; flex-direction: column; gap: .08rem; }
  .chat-member-option small { color: var(--text-muted); font-size: .6rem; }
  .chat-member-option b { color: var(--primary); font-size: .9rem; margin-left: .15rem; }
  .chat-member-avatar { display: inline-flex; align-items: center; justify-content: center; width: 1.1rem; height: 1.1rem; border-radius: 50%; background: var(--primary-glow, rgba(99,102,241,.12)); color: var(--primary) !important; font-size: .62rem !important; font-weight: 700; }
  .chat-member-error { margin: 0; color: var(--danger, #ef4444); font-size: .68rem; }
  .chat-thread-button { border: 0; background: transparent; color: var(--primary); cursor: pointer; font: inherit; font-size: .65rem; padding: .1rem 0; }
  .chat-thread-button:hover { text-decoration: underline; }
  .chat-thread-panel { width: min(360px, 38%); min-width: 280px; display: flex; flex-direction: column; min-height: 0; border-left: 1px solid var(--border); background: var(--surface); }
  .chat-thread-header { display: flex; align-items: center; justify-content: space-between; padding: .7rem .8rem; border-bottom: 1px solid var(--border); }
  .chat-thread-header div { display: flex; flex-direction: column; gap: .12rem; }
  .chat-thread-header strong { font-size: .82rem; }
  .chat-thread-header small { color: var(--text-muted); font-size: .65rem; }
  .chat-thread-close { border: 0; background: transparent; color: var(--text-muted); cursor: pointer; font-size: 1.1rem; padding: .1rem .25rem; }
  .chat-thread-close:hover { color: var(--text); }
  .chat-thread-root { margin: .7rem .7rem .35rem; padding: .65rem; border-left: 2px solid var(--primary); background: var(--bg); }
  .chat-thread-context { margin-top: .45rem; }
  .chat-thread-received-context { margin-top: .45rem; }
  .chat-thread-root-artifacts { margin-top: .45rem; }
  .chat-thread-activity { display: flex; align-items: center; flex-wrap: wrap; gap: .35rem; margin: .35rem .7rem; padding: .45rem .55rem; border: 1px solid var(--border); background: var(--bg); color: var(--text); font-size: .68rem; }
  .chat-thread-activity-detail { color: var(--text-muted); }
  .chat-thread-approval { display: flex; align-items: center; justify-content: space-between; gap: .5rem; margin: .35rem .7rem; padding: .5rem; border: 1px solid var(--border); background: var(--surface); font-size: .68rem; }
  .chat-thread-backlinks { margin: .35rem .7rem .55rem; border: 1px solid var(--border); background: var(--bg); }
  .chat-thread-backlinks summary { padding: .42rem .5rem; color: var(--text-muted); cursor: pointer; font-size: .68rem; font-weight: 700; }
  .chat-thread-backlink-list { display: flex; flex-direction: column; gap: .2rem; padding: 0 .35rem .35rem; }
  .chat-thread-backlink { display: flex; align-items: center; gap: .35rem; width: 100%; border: 1px solid transparent; border-radius: var(--radius-sm); background: transparent; color: var(--text); cursor: pointer; font: inherit; padding: .3rem .35rem; text-align: left; }
  .chat-thread-backlink:hover { border-color: var(--primary); background: var(--surface); }
  .chat-thread-backlink > span:nth-child(2) { display: flex; flex-direction: column; min-width: 0; flex: 1; gap: .08rem; }
  .chat-thread-backlink strong { overflow: hidden; font-size: .68rem; text-overflow: ellipsis; white-space: nowrap; }
  .chat-thread-backlink small { color: var(--text-muted); font-size: .6rem; }
  .chat-thread-replies { flex: 1; min-height: 0; overflow-y: auto; padding: .2rem .7rem .8rem; }
  .chat-thread-message { padding: .65rem 0; border-bottom: 1px solid var(--border); }
  .chat-thread-tool-call { padding: .42rem .45rem; margin: 0 -.45rem; border-left: 2px solid color-mix(in srgb, var(--primary) 55%, var(--border)); background: color-mix(in srgb, var(--primary) 4%, transparent); }
  .chat-tool-call-content { display: flex; align-items: baseline; gap: .35rem; color: var(--text-muted); font-family: var(--font-mono, ui-monospace, monospace); font-size: .7rem; }
  .chat-tool-call-glyph { color: var(--primary); font-weight: 700; }
  .chat-thread-author { display: flex; align-items: baseline; gap: .35rem; color: var(--text); font-size: .68rem; font-weight: 650; }
  .chat-thread-author time { margin-left: auto; color: var(--text-muted); font-size: .6rem; font-weight: 400; white-space: nowrap; }
  .chat-thread-content { margin-top: .3rem; color: var(--text); font-size: .78rem; line-height: 1.45; white-space: pre-wrap; overflow-wrap: anywhere; }
  .chat-thread-content :global(.chat-code) { display: block; overflow-x: auto; margin: .3rem 0; padding: .35rem; background: var(--bg); font-size: .7rem; white-space: pre; }

  .chat-thread-turn-history { margin: .35rem .7rem .55rem; border: 1px solid var(--border); background: var(--bg); }
  .chat-thread-turn-history summary { padding: .42rem .5rem; color: var(--text-muted); cursor: pointer; font-size: .68rem; font-weight: 700; }
  .chat-thread-turn-list { display: flex; flex-direction: column; gap: .2rem; padding: 0 .35rem .35rem; }
  .chat-thread-turn-row { display: flex; align-items: center; gap: .35rem; min-width: 0; padding: .3rem .35rem; border-top: 1px solid color-mix(in srgb, var(--border) 65%, transparent); font-size: .65rem; }
  .chat-turn-state { flex: 0 0 auto; color: var(--primary); font-size: .58rem; font-weight: 700; text-transform: uppercase; }
  .chat-turn-state-active { color: var(--primary); }
  .chat-turn-state-failed { color: var(--danger, #ef4444); }
  .chat-thread-turn-main { display: flex; flex-direction: column; min-width: 0; flex: 1; gap: .08rem; }
  .chat-thread-turn-main strong { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .chat-thread-turn-main small { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .chat-thread-turn-progress { color: var(--text-muted); }
  .chat-thread-turn-cost { color: var(--warning, #f59e0b); font-size: .65rem; }
  .chat-thread-turn-usage { color: var(--text-muted); font-size: .65rem; }
  .chat-thread-turn-error { color: var(--danger, #ef4444); }
  .chat-thread-turn-duration { color: var(--text-muted); white-space: nowrap; }
  .chat-thread-turn-action { border: 1px solid var(--border); border-radius: var(--radius-sm); background: var(--surface); color: var(--text-muted); padding: .15rem .3rem; cursor: pointer; font: inherit; font-size: .6rem; }
  .chat-thread-turn-action:hover { border-color: var(--primary); color: var(--primary); }
  .chat-thread-reply { margin-top: .3rem; border: 0; background: transparent; color: var(--text-muted); cursor: pointer; font: inherit; font-size: .65rem; padding: 0; }
  .chat-thread-reply:hover { color: var(--primary); }
  .chat-thread-empty { padding: 1rem .2rem; color: var(--text-muted); font-size: .72rem; }
  .chat-participant { border: 1px solid var(--border); border-radius: 999px; padding: .14rem .35rem; font-size: .65rem; color: var(--primary); background: var(--surface); }
  .chat-form-label { display: block; font-size: .75rem; font-weight: 600; color: var(--text-muted); margin-bottom: .2rem; }
  .chat-agent-options { display: flex; flex-wrap: wrap; gap: .35rem; }
  .chat-agent-option { display: inline-flex; align-items: center; gap: .25rem; border: 1px solid var(--border); border-radius: var(--radius-sm); padding: .25rem .4rem; font-size: .72rem; cursor: pointer; }
  .chat-agent-option:has(input:checked) { border-color: var(--primary); color: var(--primary); }

  .chat-files-panel {
    border-bottom: 1px solid var(--border); background: var(--bg); max-height: 250px; overflow-y: auto;
  }
  .chat-file-list { padding: .4rem .6rem; }
  .chat-file-item {
    display: flex; align-items: center; gap: .4rem; width: 100%; padding: .3rem .4rem;
    background: none; border: none; border-radius: var(--radius-sm); cursor: pointer;
    font-family: inherit; font-size: .8rem; color: var(--text); text-align: left;
  }
  .chat-file-item:hover { background: var(--surface); }
  .chat-file-icon { font-size: .75rem; }
  .chat-file-name { flex: 1; font-family: monospace; font-size: .78rem; }
  .chat-file-size { font-size: .68rem; color: var(--text-muted); }

  .chat-file-viewer { padding: .4rem .6rem; }
  .chat-file-viewer-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: .3rem; }
  .chat-file-viewer-name { font-family: monospace; font-size: .8rem; font-weight: 600; }
  .chat-file-close {
    background: none; border: 1px solid var(--border); border-radius: var(--radius-sm);
    padding: .15rem .4rem; font-size: .7rem; cursor: pointer; color: var(--text);
  }
  .chat-file-content {
    font-family: monospace; font-size: .75rem; background: var(--surface); border: 1px solid var(--border);
    border-radius: var(--radius-sm); padding: .5rem .6rem; margin: 0; max-height: 180px;
    overflow: auto; white-space: pre-wrap; word-break: break-all;
  }

  .chat-messages {
    flex: 1; overflow-y: auto; padding: 1rem; display: flex; flex-direction: column; gap: .6rem;
  }
  .chat-empty-msg {
    text-align: center; color: var(--text-muted); font-size: .85rem;
  .chat-retry { margin-left: .35rem; border: 1px solid var(--border); border-radius: var(--radius-sm); padding: .12rem .35rem; background: var(--surface); color: var(--primary); cursor: pointer; font: inherit; font-size: .65rem; }
    padding: 2rem 1rem; max-width: 400px; margin: auto;
  }

  .chat-msg { max-width: 80%; padding: .6rem .8rem; border-radius: 10px; font-size: .85rem; line-height: 1.5; }
  .chat-msg-user { align-self: flex-end; background: var(--primary); color: white; border-bottom-right-radius: 2px; }
  .chat-msg-assistant { align-self: flex-start; background: var(--surface); border: 1px solid var(--border); border-bottom-left-radius: 2px; }
  .chat-msg-role { font-size: .65rem; font-weight: 600; opacity: .7; margin-bottom: .2rem; text-transform: uppercase; letter-spacing: .3px; }
  .chat-msg-content { white-space: pre-wrap; word-break: break-word; }
  .chat-msg-deleted { color: var(--text-muted); font-style: italic; }
  .chat-msg-edited { display: inline-block; margin-top: .2rem; color: var(--text-muted); font-size: .62rem; font-style: italic; }
  .chat-msg-edit { min-width: min(360px, 70vw); }
  .chat-msg-edit textarea { width: 100%; min-height: 4rem; box-sizing: border-box; resize: vertical; border: 1px solid var(--primary); border-radius: var(--radius-sm); padding: .4rem; font: inherit; color: var(--text); background: var(--bg); }
  .chat-msg-edit-actions { display: flex; gap: .35rem; justify-content: flex-end; margin-top: .35rem; }
  .chat-msg-edit-actions button { border: 1px solid var(--border); border-radius: var(--radius-sm); padding: .2rem .45rem; background: var(--surface); color: var(--text); cursor: pointer; font-size: .7rem; }
  .chat-msg-edit-actions button:first-child { border-color: var(--primary); color: var(--primary); }
  .chat-msg-edit-actions button:disabled { opacity: .5; cursor: default; }
  .chat-msg-thread-ref { font-size: .65rem; color: var(--text-muted); margin-bottom: .25rem; }
  .chat-msg-reactions { display: flex; flex-wrap: wrap; gap: .25rem; margin-top: .3rem; }
  .chat-reaction { border: 1px solid var(--border); border-radius: 999px; padding: .08rem .3rem; color: var(--text-muted); font-size: .62rem; }
  .chat-reaction-add { border: 0; background: transparent; color: var(--text-muted); cursor: pointer; font-size: .75rem; padding: 0; }
  .chat-reaction-add:hover { color: var(--primary); }
  .chat-msg-actions { display: flex; justify-content: flex-end; margin-top: .25rem; }
  .chat-msg-reply { border: 0; background: transparent; color: var(--text-muted); cursor: pointer; padding: .05rem .2rem; font-size: .85rem; opacity: .7; }
  .chat-msg-reply:hover { color: var(--primary); opacity: 1; }
  @media (max-width: 900px) { .chat-thread-panel { width: min(330px, 44%); min-width: 250px; } }
  @media (max-width: 700px) {
    .chat-page { position: relative; }
    .chat-sidebar { display: none; }
    .chat-page.chat-sidebar-open .chat-sidebar { display: block; position: absolute; inset: 0 auto 0 0; width: min(86vw, 280px); z-index: 4; box-shadow: 10px 0 24px color-mix(in srgb, var(--text) 12%, transparent); }
    .chat-mobile-bar { display: flex; align-items: center; padding: .35rem .6rem; border-bottom: 1px solid var(--border); background: var(--surface); }
    .chat-thread-panel { position: absolute; inset: 0 0 0 auto; width: min(100%, 360px); min-width: 0; z-index: 3; box-shadow: -10px 0 24px color-mix(in srgb, var(--text) 12%, transparent); }
    .chat-messages { padding: .75rem; }
    .chat-msg { max-width: 92%; }
    .chat-policy-columns { grid-template-columns: 1fr; gap: .55rem; }
  }
  .chat-msg-action { border: 0; background: transparent; color: var(--text-muted); cursor: pointer; padding: .05rem .2rem; font-size: .8rem; opacity: .7; }
  .chat-msg-action:hover { color: var(--primary); opacity: 1; }
  .chat-msg-delete:hover { color: var(--danger, #d14); }
  .chat-msg-revisions { margin-top: .35rem; padding: .4rem; border-top: 1px solid var(--border); font-size: .68rem; color: var(--text-muted); }
  .chat-msg-revision { margin-top: .3rem; padding-top: .25rem; border-top: 1px solid var(--border); }
  .chat-msg-revision span { color: var(--primary); text-transform: uppercase; margin-right: .35rem; font-size: .58rem; }
  .chat-msg-revision p { margin: .15rem 0 0; white-space: pre-wrap; word-break: break-word; color: var(--text); }
  .chat-msg-content :global(.chat-code) { background: var(--bg); padding: .4rem .6rem; border-radius: 4px; font-size: .78rem; overflow-x: auto; display: block; margin: .3rem 0; white-space: pre; }
  .chat-msg-content :global(.chat-inline-code) { background: var(--bg); padding: .1rem .3rem; border-radius: 3px; font-size: .8rem; }
  .chat-msg-content :global(.chat-h1) { font-size: 1rem; display: block; margin: .4rem 0 .2rem; }
  .chat-msg-content :global(.chat-h2) { font-size: .9rem; display: block; margin: .3rem 0 .2rem; }
  .chat-msg-content :global(.chat-h3) { font-size: .85rem; display: block; margin: .2rem 0; }
  .chat-msg-content :global(.chat-li) { display: block; padding-left: .5rem; }
  .chat-typing { color: var(--text-muted); font-style: italic; }

  .chat-msg-model { font-weight: 400; opacity: .6; margin-left: .3rem; }
  .chat-form-hint { font-size: .7rem; color: var(--text-muted); margin-top: .2rem; display: block; }

  .chat-resume-banner { display: flex; align-items: center; justify-content: space-between; gap: .5rem; padding: .35rem .55rem; border: 1px solid color-mix(in srgb, var(--primary) 45%, var(--border)); border-radius: var(--radius-sm); background: color-mix(in srgb, var(--primary) 8%, var(--surface)); color: var(--text-muted); font-size: .68rem; }
  .chat-resume-banner button { border: 0; background: transparent; color: var(--primary); font: inherit; font-size: .67rem; cursor: pointer; }
  .chat-reply-banner { display: flex; align-items: center; justify-content: space-between; gap: .5rem; padding: .25rem .45rem; margin-bottom: .35rem; border-left: 2px solid var(--primary); background: var(--bg); color: var(--text-muted); font-size: .7rem; }
  .chat-reply-banner button { border: 0; background: transparent; color: var(--text-muted); cursor: pointer; font-size: .9rem; }

  .chat-input-area {
    padding: .6rem 1rem; border-top: 1px solid var(--border); background: var(--surface);
  }
  .chat-input-row { display: flex; gap: .4rem; }
  .chat-input {
    flex: 1; padding: .5rem .7rem; border: 1px solid var(--border); border-radius: var(--radius-sm);
    font-family: inherit; font-size: .85rem; resize: none; background: var(--bg); color: var(--text);
  }
  .chat-input:focus { outline: none; border-color: var(--primary); }
  .chat-send-btn {
    padding: .5rem 1rem; background: var(--primary); color: white; border: none;
    border-radius: var(--radius-sm); font-weight: 600; font-size: .82rem; cursor: pointer;
  }
  .chat-send-btn:disabled { opacity: .5; cursor: not-allowed; }

  .chat-input-opts {
    display: flex; gap: .4rem; align-items: center; margin-top: .3rem;
  }
  .chat-opt-select {
    padding: .2rem .4rem; border: 1px solid var(--border); border-radius: var(--radius-sm);
    font-size: .72rem; background: var(--bg); color: var(--text); cursor: pointer;
  }
  .chat-opt-hint { font-size: .65rem; color: var(--text-muted); margin-left: auto; }
  .chat-activation-hint { font-size: .65rem; color: var(--primary); }

  .chat-placeholder {
    flex: 1; display: flex; flex-direction: column; align-items: center; justify-content: center;
    color: var(--text-muted); text-align: center; padding: 2rem;
  }
  .chat-placeholder p { margin: .3rem 0; }
  .chat-placeholder-hint { font-size: .82rem; max-width: 400px; }

  .chat-new-form { padding: 1.5rem; max-width: 450px; margin: 2rem auto; }
  .chat-new-form h3 { margin: 0 0 1rem; font-size: 1.1rem; }
  .chat-form-field { margin-bottom: .8rem; }
  .chat-form-field label { display: block; font-size: .75rem; font-weight: 600; color: var(--text-muted); margin-bottom: .2rem; }
  .chat-form-field input, .chat-form-field select {
    width: 100%; padding: .5rem .6rem; border: 1px solid var(--border); border-radius: var(--radius-sm);
    font-size: .85rem; box-sizing: border-box; background: var(--surface); color: var(--text);
  }
  .chat-form-row { display: flex; gap: .6rem; }
  .chat-form-row .chat-form-field { flex: 1; }
  .chat-form-actions { display: flex; gap: .4rem; justify-content: flex-end; margin-top: 1rem; }

  .btn-primary { background: var(--primary); color: white; border: none; padding: .5rem 1rem; border-radius: var(--radius-sm); font-size: .82rem; cursor: pointer; font-weight: 600; }
  .btn-primary:disabled { opacity: .5; cursor: not-allowed; }
  .btn-secondary { background: var(--surface); color: var(--text); border: 1px solid var(--border); padding: .5rem 1rem; border-radius: var(--radius-sm); font-size: .82rem; cursor: pointer; }
</style>
