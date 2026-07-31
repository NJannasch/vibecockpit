<script>
  let {
    searchVal = "",
    currentViewVal = "list",
    groupByVal = "none",
    sortByVal = "modified",
    filterData = { filtered: [], activeCount: 0 },
    chipData = { providers: [], models: [], activeCount: 0 },
    activeFiltersVal = {},
    sessionList = [],
    isAllActive = true,
    onSearchInput,
    setView,
    onGroupChange,
    onSortChange,
    toggleChip,
  } = $props();
</script>

<div class="search-wrap">
  <div class="search-box">
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round">
      <circle cx="11" cy="11" r="8" />
      <line x1="21" y1="21" x2="16.65" y2="16.65" />
    </svg>
    <input type="text" placeholder="Search sessions...  ( / )" autocomplete="off" value={searchVal} oninput={onSearchInput} />
  </div>
  <div class="search-right">
    <div class="view-toggle">
      <button class="view-btn" class:active={currentViewVal === "list"} onclick={() => setView("list")}>List</button>
      <button class="view-btn" class:active={currentViewVal === "tree"} onclick={() => setView("tree")}>Tree</button>
    </div>
    <select class="sort-select" value={groupByVal} onchange={onGroupChange}>
      <option value="none">No grouping</option>
      <option value="provider">Group by tool</option>
      <option value="project">Group by project</option>
      <option value="date">Group by date</option>
    </select>
    <select class="sort-select" value={sortByVal} onchange={onSortChange}>
      <option value="modified">Recently modified</option>
      <option value="created">Recently created</option>
      <option value="name">Project name A-Z</option>
      <option value="messages">Most messages</option>
    </select>
    <div class="stats">
      {#if filterData.filtered.length > 0}
        <b>{filterData.filtered.length}</b> sessions
        {#if filterData.activeCount > 0}&middot; <b style="color:var(--success)">{filterData.activeCount}</b> active{/if}
      {/if}
    </div>
  </div>
</div>

<div class="filter-bar">
  <div class="filter-chips">
    <button class="chip chip-all" class:on={isAllActive} onclick={() => toggleChip("all")}>All</button>
    {#if chipData.activeCount > 0}
      <button class="chip chip-active" class:on={activeFiltersVal.active === true} onclick={() => toggleChip("active")}>Active <span style="opacity:.6">({chipData.activeCount})</span></button>
    {/if}
    {#if chipData.providers.length > 1}
      <div class="chip-sep"></div>
      {#each chipData.providers as p (p)}
        {@const cnt = sessionList.filter((s) => s.provider === p).length}
        <button class="chip chip-provider" class:on={activeFiltersVal.provider === p} onclick={() => toggleChip("provider", p)}>{p} <span style="opacity:.6">({cnt})</span></button>
      {/each}
    {/if}
    {#if chipData.models.length > 1}
      <div class="chip-sep"></div>
      {#each chipData.models as m (m)}
        <button class="chip chip-model" class:on={activeFiltersVal.model === m} onclick={() => toggleChip("model", m)}>{m}</button>
      {/each}
    {/if}
  </div>
  <div class="filter-hint">Tip: type <b>model:</b>opus or <b>branch:</b>main in search</div>
</div>
