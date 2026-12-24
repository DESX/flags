// Thin wrapper around the REST API. Every call rejects with an Error whose
// message can be shown to the user.

export class OfflineError extends Error {}

async function call(method, path, body) {
  let response;
  try {
    response = await fetch(`/api/${path}`, {
      method,
      headers: body === undefined ? {} : { "Content-Type": "application/json" },
      body: body === undefined || typeof body === "string" ? body : JSON.stringify(body),
    });
  } catch {
    throw new OfflineError("flags is no longer running. Start it again, then reload this page.");
  }
  const result = await response.json().catch(() => ({}));
  if (!response.ok) throw new Error(result.error ?? `The request failed (${response.status}).`);
  return result;
}

const collection = { folder: "folders", set: "sets", flag: "flags" };

export const api = {
  state: () => call("GET", "state"),
  create: (kind, fields) => call("POST", collection[kind], fields),
  update: (kind, id, fields) => call("PATCH", `${collection[kind]}/${encodeURIComponent(id)}`, fields),
  remove: (id) => call("DELETE", `items/${encodeURIComponent(id)}`),
  restore: (items) => call("POST", "restore", items),
  /** json is text or a document; mode is "merge" or "replace". */
  import: (json, mode) => call("POST", `import?mode=${mode}`, json),
};
