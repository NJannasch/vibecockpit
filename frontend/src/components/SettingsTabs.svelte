<script>
  let { active = "general", enableMcp = false, onchange, onmcp } = $props();
</script>

<div class="page-bar">
  <h1 class="page-bar-title">Settings</h1>
  <button class="settings-tab" class:active={active === "general"} onclick={() => onchange?.("general")}>General</button>
  <button class="settings-tab" class:active={active === "agent"} onclick={() => onchange?.("agent")}>Agent</button>
  {#if enableMcp}
    <button class="settings-tab" class:active={active === "mcp"} onclick={() => { onchange?.("mcp"); onmcp?.(); }}>MCP</button>
  {/if}
</div>
