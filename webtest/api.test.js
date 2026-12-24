import test from "node:test";
import assert from "node:assert/strict";
import { api } from "../web/js/api.js";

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
