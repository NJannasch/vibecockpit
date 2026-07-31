export async function requestJSON(url, options = {}, failMessage = "Request failed") {
  const response = await fetch(url, options);
  let body = null;
  try { body = await response.json(); } catch { /* empty response */ }
  if (!response.ok) throw new Error(body?.error || failMessage + ": " + response.statusText);
  return body;
}


export const JSON_HEADERS = { "Content-Type": "application/json" };
