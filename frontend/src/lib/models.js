/**
 * modelsForTool returns model suggestions for a tool. The lists are
 * built from session history, where provider-prefixed names
 * ("openai/gpt-5.5") leak in — those are only valid for opencode;
 * codex, claude and gemini reject them. Filter them out everywhere
 * else so a stale suggestion can't kill a run on its first API call.
 */
export function modelsForTool(modelsByProvider, allModels, tool) {
  const models = (tool && modelsByProvider[tool]) || allModels;
  if (tool === "opencode") return models;
  return models.filter((m) => !m.includes("/"));
}
