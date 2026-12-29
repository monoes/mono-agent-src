// Regression tests for browser automation / extension audit fixes.
// `node --test chrome-extension/audit_fixes.test.mjs`

import test from "node:test";
import assert from "node:assert/strict";
import { loadExtensionScripts } from "./test_helpers.mjs";

const env = loadExtensionScripts([
  "bridge_health.js",
  "autopair.js",
  "sidepanel_status.js",
  "signin.js",
  "capture_meta.js",
  "capture.js",
  "capture_outbox.js",
  "capture_queue.js",
]);

function fakeStorage(initial = {}) {
  const data = structuredClone(initial);
  return {
    async get(keys) {
      if (typeof keys === "string") return { [keys]: structuredClone(data[keys]) };
      if (Array.isArray(keys)) {
        const out = {};
        for (const k of keys) out[k] = structuredClone(data[k]);
        return out;
      }
      return structuredClone(data);
    },
    async set(obj) {
      for (const [k, v] of Object.entries(obj)) data[k] = structuredClone(v);
    },
  };
}

test("bridge_health.read preserves captureAck when advertised and verifyProof accepts sharedProof", async () => {
  const Health = env.MonoBridgeHealth;
  const doc = {
    service: "monoagent-bridge",
    status: "waiting",
    connected: false,
    wsUrl: "ws://127.0.0.1:9222/monoagent",
    addr: "127.0.0.1:9222",
    uptimeSec: 5,
    version: "1.0.0",
    capture_ack: true,
  };
  const read = Health.read(doc);
  assert.equal(read.captureAck, true);

  const nonce = "0123456789abcdef0123456789abcdef";
  const url = "http://127.0.0.1:9222/monoagent/health";
  const sharedProof = await Health.computeProof("shared-secret", nonce, "/monoagent/health", "127.0.0.1", "9222");
  const browserProof = await Health.computeProof("other-browser-hash", nonce, "/monoagent/health", "127.0.0.1", "9222");
  assert.equal(await Health.verifyProof({ proof: browserProof, sharedProof }, "shared-secret", nonce, url), true);
  assert.equal(await Health.verifyProof({ proof: browserProof, sharedProof }, "wrong-secret", nonce, url), false);
});

test("sidepanel_status.arbitrate never masks profile_not_allowed or bad_url with health waiting", () => {
  const S = env.MonoPanelStatus;
  const waiting = { status: "waiting", reason: "", wsUrl: "ws://127.0.0.1:9222/monoagent" };

  const pna = S.arbitrate({ status: "disconnected", reason: "profile_not_allowed", detail: "denied" }, waiting);
  assert.equal(pna.reason, "profile_not_allowed");
  assert.equal(S.describe(pna).key, "profile_not_allowed");

  const badUrl = S.arbitrate({ status: "disconnected", reason: "bad_url", detail: "non-loopback" }, waiting);
  assert.equal(badUrl.reason, "bad_url");
  assert.equal(S.describe(badUrl).key, "bad_url");
});

test("sidepanel_status.describe renders autopair reasons including pair_waiting code", () => {
  const S = env.MonoPanelStatus;
  const waiting = S.describe({
    status: "unpaired",
    reason: "pair_waiting",
    code: "ABC-123",
    claimId: "12345678abcdef",
  });
  assert.equal(waiting.key, "pair_waiting");
  assert.match(waiting.title, /ABC-123/);
  assert.equal(waiting.command, "monoagentcli extension approve 12345678 --code ABC-123");

  assert.equal(S.describe({ status: "unpaired", reason: "bridge_signed_out" }).key, "bridge_signed_out");
  assert.equal(S.describe({ status: "unpaired", reason: "bridge_outdated" }).key, "bridge_outdated");
  assert.equal(S.describe({ status: "unpaired", reason: "pair_denied" }).key, "pair_denied");
  assert.equal(S.describe({ status: "unpaired", reason: "pair_expired" }).key, "pair_expired");
});

test("signin.view reports profile_not_allowed, bad_url, and pairing command for autopair_off/auth_rejected", () => {
  const V = env.MonoSignIn.view;
  assert.equal(V({ status: "unpaired", reason: "autopair_off" }).command, "monoagentcli extension pair --open");
  assert.equal(V({ status: "unpaired", reason: "auth_rejected" }).command, "monoagentcli extension pair --open");

  const pna = V({
    status: "disconnected",
    reason: "profile_not_allowed",
    detail: "Run monoagentcli extension browsers allow br-1 work",
  });
  assert.equal(pna.command, "monoagentcli extension browsers allow br-1 work");
  assert.doesNotMatch(pna.state, /isn\u2019t running/);

  const bad = V({ status: "disconnected", reason: "bad_url" });
  assert.doesNotMatch(bad.state, /isn\u2019t running/);
});

test("autopair.bases preserves wss:// as https://", () => {
  const bases = env.MonoAutoPair.bases({ wsUrl: "wss://127.0.0.1:9443/monoagent" });
  assert.deepEqual(bases, ["https://127.0.0.1:9443"]);
});

test("capture_outbox.flushQueue skips in-flight ids and assigns id to legacy entries", async () => {
  const storage = fakeStorage({
    captureQueue: [
      { queuedAt: "2026-01-01T00:00:00Z", envelope: { id: "in-flight-1", meta: { url: "https://a.test" }, artifacts: [] } },
      { queuedAt: "2026-01-01T00:00:01Z", envelope: { meta: { url: "https://b.test" }, artifacts: [] } },
    ],
  });
  const sent = [];
  const skipIds = new Set(["in-flight-1"]);
  const res = await env.MonoCapture.flushQueue(storage, (e) => sent.push(e), null, { awaitAck: true, skipIds });
  assert.equal(res.flushed, 1);
  assert.equal(sent.length, 1);
  assert.equal(sent[0].id, "2026-01-01T00:00:01Z");
  assert.equal(skipIds.has("2026-01-01T00:00:01Z"), true);
});

test("capture_queue.retry does not clobber concurrent queueCapture arriving during prepare", async () => {
  const storage = fakeStorage();
  const env1 = { id: "c1", meta: { url: "https://a.test", title: "A" }, artifacts: [{ name: "readable.md", rawBytes: 5 }] };
  const env2 = { id: "c2", meta: { url: "https://b.test", title: "B" }, artifacts: [{ name: "readable.md", rawBytes: 5 }] };
  await env.MonoCapture.queueCapture(storage, env1);

  let releasePrepare;
  const prepareStarted = new Promise((r) => (releasePrepare = r));
  const sent = [];
  const deps = {
    isConnected: () => true,
    send: (e) => sent.push(e),
    prepare: async (e) => {
      await prepareStarted;
      return e;
    },
  };

  const retryP = env.MonoCaptureQueue.retry(deps, storage, "c1");
  // While retry is awaiting prepare(), another capture is queued concurrently.
  await env.MonoCapture.queueCapture(storage, env2);
  releasePrepare();
  const res = await retryP;

  assert.equal(res.ok, true);
  assert.equal(sent.length, 1);
  const after = await env.MonoCaptureQueue.pending(storage);
  assert.deepEqual(
    after.queued.map((q) => q.key),
    ["c2"],
    "concurrent capture queued during prepare must survive retry removal"
  );
});
