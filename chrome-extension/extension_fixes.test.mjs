import { describe, it } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import vm from "node:vm";
import { fileURLToPath } from "node:url";

const dir = path.dirname(fileURLToPath(import.meta.url));

function loadScripts(files, extra = {}) {
  const sandbox = {
    globalThis: null,
    TextEncoder,
    Date,
    Promise,
    Set,
    Map,
    WeakMap,
    Array,
    Object,
    JSON,
    String,
    Number,
    Boolean,
    RegExp,
    Error,
    Math,
    setTimeout,
    clearTimeout,
    console,
    ...extra,
  };
  sandbox.globalThis = sandbox;
  const ctx = vm.createContext(sandbox);
  for (const f of files) {
    const code = fs.readFileSync(path.join(dir, f), "utf8");
    vm.runInContext(code, ctx, { filename: f });
  }
  return sandbox;
}

function makeMemoryStorage({ maxBytes = Infinity } = {}) {
  const store = {};
  return {
    store,
    async get(key) {
      if (typeof key === "string") return { [key]: store[key] };
      return { ...store };
    },
    async set(obj) {
      const next = { ...store, ...obj };
      const size = new TextEncoder().encode(JSON.stringify(next)).length;
      if (size > maxBytes) {
        throw new Error("QUOTA_BYTES quota exceeded");
      }
      Object.assign(store, obj);
    },
  };
}

describe("extension-2: profile_not_allowed status framing", () => {
  it("renders profile_not_allowed with allow command instead of pairing loop", () => {
    const root = loadScripts(["sidepanel_status.js"]);
    const view = root.MonoPanelStatus.describe({
      status: "disconnected",
      reason: "profile_not_allowed",
      detail: "profile not allowed: p-x — run: monoagentcli extension browsers allow b-123 p-x",
    });
    assert.equal(view.key, "profile_not_allowed");
    assert.equal(view.tone, "warn");
    assert.equal(view.command, "monoagentcli extension browsers allow b-123 p-x");
  });
});

describe("extension-3: offline queue quota handling", () => {
  it("catches storage.set quota errors and returns queued:false without throwing", async () => {
    const root = loadScripts(["capture.js", "capture_outbox.js"]);
    const storage = makeMemoryStorage({ maxBytes: 500 });
    const env = {
      id: "cap-big",
      meta: { url: "https://example.com", title: "Big" },
      artifacts: [{ name: "page.html", content: "x".repeat(600) }],
    };
    const res = await root.MonoCapture.queueCapture(storage, env);
    assert.equal(res.queued, false);
    assert.match(res.reason, /quota/i);
  });
});

describe("extension-4: ack-gated capture queue", () => {
  it("keeps entries queued on awaitAck flush until ackCapture confirms or fails", async () => {
    const root = loadScripts(["capture.js", "capture_outbox.js", "capture_queue.js"]);
    const storage = makeMemoryStorage();
    const env1 = { id: "c-1", meta: { url: "https://example.com/1", title: "One" }, artifacts: [{ name: "a.md", rawBytes: 10 }] };
    const env2 = { id: "c-2", meta: { url: "https://example.com/2", title: "Two" }, artifacts: [{ name: "b.md", rawBytes: 10 }] };

    await root.MonoCapture.queueCapture(storage, env1);
    await root.MonoCapture.queueCapture(storage, env2);

    const sent = [];
    const flushRes = await root.MonoCapture.flushQueue(storage, (e) => sent.push(e.id), null, { awaitAck: true });
    assert.equal(flushRes.flushed, 2);
    assert.deepEqual(sent, ["c-1", "c-2"]);

    // Both must still be in captureQueue until ackCapture runs.
    let pending = await root.MonoCaptureQueue.pending(storage);
    assert.equal(pending.counts.queued, 2);
    assert.equal(pending.counts.failed, 0);

    // Ack c-1 as saved -> removed from queue.
    await root.MonoCapture.ackCapture(storage, "c-1", true, "");
    pending = await root.MonoCaptureQueue.pending(storage);
    assert.equal(pending.counts.queued, 1);
    assert.equal(pending.counts.failed, 0);

    // Ack c-2 as failed -> removed from queue and moved to captureFailures.
    await root.MonoCapture.ackCapture(storage, "c-2", false, "disk full");
    pending = await root.MonoCaptureQueue.pending(storage);
    assert.equal(pending.counts.queued, 0);
    assert.equal(pending.counts.failed, 1);
    assert.equal(pending.failed[0].reason, "disk full");
  });
});

describe("extension-7: capture bridge respects debuggerPinned before detaching", () => {
  it("guards MonoCaptureBridge.install detach with debuggerPinned.has(tabId)", () => {
    const src = fs.readFileSync(path.join(dir, "background.js"), "utf8");
    const start = src.indexOf("MonoCaptureBridge.install({");
    assert.ok(start >= 0, "MonoCaptureBridge.install call not found");
    const block = src.slice(start, start + 600);
    assert.match(block, /detach:\s*\(tabId\)\s*=>\s*\(debuggerPinned\.has\(tabId\)\s*\?\s*undefined\s*:\s*detachDebugger\(tabId\)\)/);
  });
});
