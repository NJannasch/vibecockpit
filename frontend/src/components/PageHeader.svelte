<script>
  let { title, subtitle = "" } = $props();
</script>

<div class="page-bar">
  <h1 class="page-bar-title">{title}</h1>
  {#if subtitle}<span class="page-bar-subtitle">{subtitle}</span>{/if}
</div>
