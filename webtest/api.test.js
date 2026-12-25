import test from "node:test";
import assert from "node:assert/strict";
import { api, OfflineError } from "../web/js/api.js";

test("ids are escaped in request paths", async (t) => {
  const paths = [];
  t.mock.method(globalThis, "fetch", async (path) => {
    paths.push(path);
    return new Response("{}");
  });
  // Generated ids are hex, but hand-written files may use any text.
  await api.update("set", "a/b?c#d%", { name: "x" });
  await api.remove("a/b?c#d%");
  assert.deepEqual(paths, ["/api/sets/a%2Fb%3Fc%23d%25", "/api/items/a%2Fb%3Fc%23d%25"]);
});

test("a refused or failed request rejects with the server's reason", async (t) => {
  const replies = [
    new Response(JSON.stringify({ error: "could not save: no space left on device" }), { status: 500 }),
    new Response("<html>proxy error</html>", { status: 502 }),
  ];
  t.mock.method(globalThis, "fetch", async () => replies.shift());
  await assert.rejects(api.create("set", { name: "x" }), { message: "could not save: no space left on device" });
  await assert.rejects(api.remove("x"), { message: "The request failed (502)." });
});

test("a stopped program rejects with OfflineError", async (t) => {
  t.mock.method(globalThis, "fetch", async () => {
    throw new TypeError("Failed to fetch");
  });
  await assert.rejects(api.state(), OfflineError);
});
