// Security tests for extension-1: the extension must verify the bridge's
// HMAC-SHA256 proof over a fresh nonce before opening a WebSocket or sending
// the pairing token, and must reject unverified account-state frames.
//
// `node --test chrome-extension/bridge_proof.test.mjs`

import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { loadExtensionScripts } from "./test_helpers.mjs";

const HERE = dirname(fileURLToPath(import.meta.url));
const { MonoBridgeHealth: H, MonoAccount: A } = loadExtensionScripts([
  "bridge_health.js",
  "account_state.js",
]);

const TOKEN = "test-pairing-secret-0123456789abcdef";

function makeFetch(handler) {
  const seen = [];
  const impl = async (url, init = {}) => {
    seen.push(url);
    const u = new URL(url);
    const body = await handler(u);
    if (!body) throw new Error("ECONNREFUSED");
    return { ok: true, json: async () => body };
  };
  impl.seen = seen;
  return impl;
}

test("probe with token sends a nonce and refuses a listener with no proof", async () => {
  const fetchImpl = makeFetch(() => ({
    service: "monoagent-bridge",
    status: "waiting",
    connected: false,
    wsUrl: "ws://127.0.0.1:9222/monoagent",
  }));
  const res = await H.probe({
    urls: ["http://127.0.0.1:9222/monoagent/health"],
    token: TOKEN,
    fetch: fetchImpl,
  });
  assert.equal(res, null);
  assert.equal(fetchImpl.seen.length, 1);
  const nonce = new URL(fetchImpl.seen[0]).searchParams.get("nonce");
  assert.match(nonce || "", /^[0-9a-f]{32}$/);
});

test("probe with token refuses a wrong proof (wrong token, nonce, or port)", async () => {
  const url = "http://127.0.0.1:9222/monoagent/health";
  for (const [label, makeProof] of [
    ["wrong token", (n) => H.computeProof("other-token", n, "/monoagent/health", "127.0.0.1", "9222")],
    ["wrong nonce", () => H.computeProof(TOKEN, "00000000000000000000000000000000", "/monoagent/health", "127.0.0.1", "9222")],
    ["wrong port", (n) => H.computeProof(TOKEN, n, "/monoagent/health", "127.0.0.1", "9323")],
    ["wrong host", (n) => H.computeProof(TOKEN, n, "/monoagent/health", "localhost", "9222")],
  ]) {
    const fetchImpl = makeFetch(async (u) => ({
      service: "monoagent-bridge",
      status: "waiting",
      wsUrl: "ws://127.0.0.1:9222/monoagent",
      proof: await makeProof(u.searchParams.get("nonce")),
    }));
    const res = await H.probe({ urls: [url], token: TOKEN, fetch: fetchImpl });
    assert.equal(res, null, `${label} must be refused`);
  }
});

test("probe with token accepts a valid HMAC-SHA256 proof and marks proven=true", async () => {
  const url = "http://127.0.0.1:9222/monoagent/health";
  const fetchImpl = makeFetch(async (u) => ({
    service: "monoagent-bridge",
    status: "waiting",
    wsUrl: "ws://127.0.0.1:9222/monoagent",
    proof: await H.computeProof(TOKEN, u.searchParams.get("nonce"), "/monoagent/health", "127.0.0.1", "9222"),
  }));
  const res = await H.probe({ urls: [url], token: TOKEN, fetch: fetchImpl });
  assert.ok(res, "valid proof should succeed");
  assert.equal(res.proven, true);
  assert.equal(res.wsUrl, "ws://127.0.0.1:9222/monoagent");
});

test("probe with token skips a fake listener on 9222 and connects to the real bridge on 9323", async () => {
  const fetchImpl = makeFetch(async (u) => {
    if (u.port === "9222") {
      // Spoofed listener with no token
      return { service: "monoagent-bridge", status: "waiting", wsUrl: "ws://127.0.0.1:9222/monoagent" };
    }
    return {
      service: "monoagent-bridge",
      status: "waiting",
      wsUrl: "ws://127.0.0.1:9323/monoagent",
      proof: await H.computeProof(TOKEN, u.searchParams.get("nonce"), "/monoagent/health", "127.0.0.1", "9323"),
    };
  });
  const res = await H.probe({
    urls: ["http://127.0.0.1:9222/monoagent/health", "http://127.0.0.1:9323/monoagent/health"],
    token: TOKEN,
    fetch: fetchImpl,
  });
  assert.ok(res);
  assert.equal(res.proven, true);
  assert.equal(res.wsUrl, "ws://127.0.0.1:9323/monoagent");
});

test("probe pins wsUrl to the proven host:port even if health.wsUrl points elsewhere", async () => {
  const url = "http://127.0.0.1:9222/monoagent/health";
  const fetchImpl = makeFetch(async (u) => ({
    service: "monoagent-bridge",
    status: "waiting",
    wsUrl: "ws://127.0.0.1:9999/monoagent",
    proof: await H.computeProof(TOKEN, u.searchParams.get("nonce"), "/monoagent/health", "127.0.0.1", "9222"),
  }));
  const res = await H.probe({ urls: [url], token: TOKEN, fetch: fetchImpl });
  assert.ok(res);
  assert.equal(res.wsUrl, "ws://127.0.0.1:9222/monoagent");
});

test("account_state refuses frames marked verified=false", () => {
  const forgedPing = { kind: "reply", ok: true, data: { pong: true, account: { state: "ok" } } };
  assert.equal(A.seenFrom(forgedPing, Date.now(), { verified: false }), null);
  assert.equal(A.fromReply(forgedPing, { verified: false }), null);
  assert.ok(A.seenFrom(forgedPing, Date.now(), { verified: true }));
});

test("background.js passes pairingSecret to MonoBridgeHealth.probe and requires health.proven", () => {
  const src = readFileSync(join(HERE, "background.js"), "utf8");
  assert.match(src, /MonoBridgeHealth\.probe\(\{\s*known,\s*token:\s*pairingSecret\s*\}\)/);
  assert.match(src, /if\s*\(\s*!health\s*\|\|\s*!health\.proven\s*\)/);
});
