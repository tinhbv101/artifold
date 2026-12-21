import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

const ctx = vm.createContext({ URL });
vm.runInContext(readFileSync(new URL("../lib.js", import.meta.url), "utf8"), ctx);
const { originOf, fitImage, safeResultURL, MAX_IMAGE_CHARS } = ctx.ArtifoldLib;

test("originOf accepts only plain http(s) origins", () => {
  assert.equal(originOf(" https://artifold.example.test/settings "), "https://artifold.example.test");
  assert.equal(originOf("http://localhost:8080"), "http://localhost:8080");
  assert.equal(originOf("http://127.0.0.1:18871/x"), "http://127.0.0.1:18871");
  for (const bad of ["", "artifold", "ftp://example.test", "javascript:alert(1)", "https://u:p@example.test", "file:///etc",
    "http://artifold.example.test", "http://192.168.1.5:8080", "http://localhost.example.test"]) {
    assert.equal(originOf(bad), null, bad);
  }
});

test("manifest asks for https hosts and plain http only on this machine", () => {
  const m = JSON.parse(readFileSync(new URL("../manifest.json", import.meta.url), "utf8"));
  assert.deepEqual(m.optional_host_permissions, ["https://*/*", "http://localhost/*", "http://127.0.0.1/*"]);
  assert.match(m.content_security_policy.extension_pages, /connect-src https: http:\/\/localhost:\* http:\/\/127\.0\.0\.1:\*;?/);
  assert.doesNotMatch(m.content_security_policy.extension_pages, /connect-src[^;]* http: /);
});

test("fitImage keeps the PNG when it fits, else shrinks to JPEG within the cap", async () => {
  const small = "data:image/png;base64,AAAA";
  const tried = [];
  assert.equal(await fitImage(async (s) => { tried.push(s); return small; }), small);
  assert.deepEqual(tried.map((s) => s.type), ["image/png"]);

  const sized = async ({ type, scale, quality }) => {
    const n = Math.round(1_000_000 * scale * scale * (type === "image/png" ? 1 : quality));
    return "data:" + type + ";base64," + "A".repeat(n);
  };
  const out = await fitImage(sized);
  assert.ok(out.startsWith("data:image/jpeg;base64,"));
  assert.ok(out.length <= MAX_IMAGE_CHARS);
  assert.equal(await fitImage(async () => "data:image/png;base64," + "A".repeat(MAX_IMAGE_CHARS)), null);
});

test("safeResultURL only links back into the configured origin", () => {
  const o = "https://artifold.example.test";
  assert.equal(safeResultURL(o, o + "/a/abc"), o + "/a/abc");
  assert.equal(safeResultURL(o, "https://evil.example.test/a/abc"), null);
  assert.equal(safeResultURL(o, "javascript:alert(1)"), null);
  assert.equal(safeResultURL(o, o + ".evil.example.test/a"), null);
});

test("hostPattern matches the host on any port", () => {
  assert.equal(ctx.ArtifoldLib.hostPattern("http://localhost:8080"), "http://localhost/*");
  assert.equal(ctx.ArtifoldLib.hostPattern("https://artifold.example.test"), "https://artifold.example.test/*");
});
