/**
 * MonoAgent Bridge — the offline capture queue (CLIP-08)
 *
 * Nothing captured is ever silently lost: a capture taken while the bridge
 * is down is queued in chrome.storage.local and flushed when it is back.
 * Loaded after capture.js, whose MonoCapture it adds queueCapture and
 * flushQueue to.
 */

(function (root) {
  "use strict";

  const MB = 1024 * 1024;
  const mb = (bytes) => `${(bytes / MB).toFixed(1)}MB`;
  const utf8Bytes = (text) => root.MonoCapture.utf8Bytes(text);

  const QUEUE_KEY = "captureQueue";
  const QUEUE_MAX_ENTRIES = 20;
  // chrome.storage.local is a ~10MB bucket shared with recordings and tasks;
  // cap both each entry and the combined queue so storage.set stays in quota.
  const QUEUE_MAX_ENTRY_BYTES = 4 * MB;
  const QUEUE_MAX_TOTAL_BYTES = 7 * MB;

  // Every read-then-write of the queue runs behind the one before it, per
  // storage area: two captures taken together each read the queue before
  // either wrote, and the second write dropped the first.
  const writes = new WeakMap();
  function locked(storage, fn) {
    const run = (writes.get(storage) || Promise.resolve()).then(fn);
    const done = run.catch(() => {});
    writes.set(storage, done);
    done.then(() => {
      if (writes.get(storage) === done) writes.delete(storage);
    });
    return run;
  }

  async function queueCapture(storage, envelope) {
    const size = utf8Bytes(JSON.stringify(envelope));
    if (size > QUEUE_MAX_ENTRY_BYTES) {
      return { queued: false, reason: `capture too large to queue offline (${mb(size)})` };
    }
    return locked(storage, async () => {
      const current = (await storage.get(QUEUE_KEY))[QUEUE_KEY] || [];
      // Never drop what is already waiting to make room: a capture the person
      // was told is queued has to still be there when the bridge is back.
      if (current.length >= QUEUE_MAX_ENTRIES) {
        return { queued: false, reason: `${QUEUE_MAX_ENTRIES} captures are already waiting to sync` };
      }
      const currentBytes = utf8Bytes(JSON.stringify(current));
      if (currentBytes + size > QUEUE_MAX_TOTAL_BYTES) {
        return {
          queued: false,
          reason: `offline capture queue full (${mb(currentBytes + size)} exceeds ${mb(QUEUE_MAX_TOTAL_BYTES)} quota)`,
        };
      }
      const next = current.concat([{ queuedAt: new Date().toISOString(), envelope }]);
      try {
        await storage.set({ [QUEUE_KEY]: next });
      } catch (err) {
        return {
          queued: false,
          reason: (err && err.message) || "browser storage quota exceeded",
        };
      }
      return { queued: true, depth: next.length };
    });
  }

  /**
   * flushQueue sends what was queued, oldest first. `prepare(envelope)`, when
   * given, files an envelope that names no profile (D2: there is no
   * Unassigned pile) and answers null for one that has no profile to go to:
   * that one stays queued, as it was, until a later flush can file it.
   *
   * One flush runs at a time (#862): ws.onopen and a reconnect can both
   * start one, and two that each read the queue before sending would each
   * send all of it. A call made while one runs waits for it, then flushes
   * what is left.
   */
  function flushQueue(storage, send, prepare, opts) {
    const ahead = flushing.get(storage) || Promise.resolve();
    const run = ahead.then(() => flushOnce(storage, send, prepare, opts));
    const done = run.catch(() => {});
    flushing.set(storage, done);
    done.then(() => {
      if (flushing.get(storage) === done) flushing.delete(storage);
    });
    return run;
  }

  // The flush running for each storage area, which a later one waits on.
  const flushing = new WeakMap();

  async function flushOnce(storage, send, prepare, opts) {
    const awaitAck = !!(opts && opts.awaitAck);
    const skipIds = opts && opts.skipIds;
    const queued = (await storage.get(QUEUE_KEY))[QUEUE_KEY] || [];
    if (!queued.length) return { flushed: 0 };

    // The queue is emptied AFTER the sending, never before. When the bridge
    // supports capture_ack (awaitAck), entries stay queued until the bridge
    // confirms durable storage (ackCapture), so a crash or disk-full error
    // never drops a capture. Older bridges fall back to removing after send.
    let flushed = 0;
    let held = 0;
    let reason = null;
    const sent = new Set();
    for (const entry of queued) {
      const key = entryKey(entry);
      if (awaitAck && skipIds && key && skipIds.has(key)) {
        continue;
      }
      try {
        const envelope = prepare ? await prepare(entry.envelope) : entry.envelope;
        if (!envelope) {
          held++;
          continue;
        }
        // Legacy queued items without an envelope.id can never be matched by
        // capture_ack; reuse the entryKey so the bridge can ack and remove it.
        const toSend = envelope.id ? envelope : Object.assign({}, envelope, { id: key || `ext-${Date.now()}` });
        if (awaitAck && skipIds && toSend.id) skipIds.add(toSend.id);
        try {
          send(toSend);
        } catch (sendErr) {
          if (awaitAck && skipIds && toSend.id) skipIds.delete(toSend.id);
          throw sendErr;
        }
        flushed++;
        sent.add(entry);
      } catch (err) {
        // A frame that did not reach the wire, or a prepare that failed: what
        // went is still taken off the queue below, so it is not sent again.
        reason = (err && err.message) || String(err);
        break;
      }
    }
    // Written back from what is there now, less what went (unless awaiting
    // bridge acks, in which case ackCapture removes each entry on confirmation).
    if (sent.size && !awaitAck) {
      const gone = new Set([...sent].map(entryKey));
      await locked(storage, async () => {
        const now = (await storage.get(QUEUE_KEY))[QUEUE_KEY] || [];
        await storage.set({ [QUEUE_KEY]: now.filter((e) => !gone.has(entryKey(e))) });
      });
    }
    const out = { flushed };
    if (held) out.held = held;
    if (reason) out.reason = reason;
    return out;
  }

  /**
   * ackCapture settles one queued capture after the bridge replies with
   * capture_ack. On success it removes the entry from captureQueue; on error
   * it moves the entry to captureFailures so the failure is visible.
   */
  async function ackCapture(storage, id, ok, errorMsg) {
    if (!id) return { found: false };
    let removed = null;
    await locked(storage, async () => {
      const now = (await storage.get(QUEUE_KEY))[QUEUE_KEY] || [];
      const idx = now.findIndex((e) => entryKey(e) === id);
      if (idx < 0) return;
      removed = now[idx];
      const next = now.slice(0, idx).concat(now.slice(idx + 1));
      await storage.set({ [QUEUE_KEY]: next });
    });
    if (!ok && removed && root.MonoCaptureQueue && root.MonoCaptureQueue.recordFailure) {
      await root.MonoCaptureQueue.recordFailure(
        storage,
        removed.envelope,
        errorMsg || "bridge failed to save capture",
        { keepEnvelope: true }
      );
    }
    return { found: !!removed, ok: !!ok };
  }

  const entryKey = (e) => (e && e.envelope && e.envelope.id) || (e && e.queuedAt) || "";

  root.MonoCapture.queueCapture = queueCapture;
  root.MonoCapture.flushQueue = flushQueue;
  root.MonoCapture.ackCapture = ackCapture;
  root.MonoCapture.locked = locked;
})(globalThis);
