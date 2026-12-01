/**
 * What the extension says when it will not run a command on a tab: there is no
 * per-site grant, so it must not ask for one. unusableTab is cut out of
 * background.js and run with a stand-in for chrome.tabs.
 */

import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import vm from "node:vm";

const HERE = dirname(fileURLToPath(import.meta.url));

async function load(tabs) {
  const src = await readFile(join(HERE, "background.js"), "utf8");
  const start = src.indexOf("async function unusableTab(");
  const end = src.indexOf("\n}\n", start);
  assert.ok(start > 0 && end > start, "unusableTab not found in background.js");
  const chrome = {
    tabs: {
      get: async (id) => {
        if (!tabs[id]) throw new Error(`No tab with id: ${id}.`);
        return tabs[id];
      },
    },
  };
  const ctx = vm.createContext({ chrome });
  vm.runInContext(`${src.slice(start, end + 3)}; this.unusableTab = unusableTab;`, ctx);
  return ctx.unusableTab;
}

describe("why a tab cannot be used", () => {
  it("names a code and the real reason, never a site grant", async () => {
    const unusableTab = await load({ 1: { url: "" }, 2: { url: "about:blank" }, 3: { url: "chrome://settings/" } });
    for (const [id, want] of [
      [1, /^tab_blank: "click" found no page in tab 1/],
      [2, /^tab_blank: /],
      [3, /^page_not_drivable: .* chrome: page/],
      [4, /^No tab with id: 4\./],
      [undefined, /^no_tab: /],
    ]) {
      const msg = await unusableTab("click", id);
      assert.match(msg, want);
      assert.doesNotMatch(msg, /authoriz|grant|side panel/i);
    }
  });
});
