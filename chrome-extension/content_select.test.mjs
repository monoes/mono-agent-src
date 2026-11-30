/**
 * content.js on a dropdown: `type` on a <select> chooses the option (it used
 * to append characters to the value, which chooses nothing), by value or by
 * label, and refuses what cannot be chosen without changing anything. Needs
 * no browser: the two functions are cut out of content.js and run with
 * stand-ins for the page.
 */

import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import vm from "node:vm";

const HERE = dirname(fileURLToPath(import.meta.url));

function cut(src, head) {
  const start = src.indexOf(head);
  const end = src.indexOf("\n}\n", start);
  assert.ok(start >= 0 && end > start, `${head} not found in content.js`);
  return src.slice(start, end + 3);
}

async function load(el) {
  const src = await readFile(join(HERE, "content.js"), "utf8");
  const consts = src.match(/const MAX_LISTED_\w+ = \d+;/g).join("\n");
  class Event {
    constructor(type) {
      this.type = type;
    }
  }
  const ctx = vm.createContext({ resolveElement: () => el, Event, FocusEvent: Event, InputEvent: Event, Error });
  vm.runInContext(
    [consts, cut(src, "async function inputElement("), cut(src, "function selectOptions("),
      "this.inputElement = inputElement; this.selectOptions = selectOptions;"].join("\n"),
    ctx
  );
  return ctx;
}

function select({ multiple = false, disabled = false } = {}) {
  const options = [
    { value: "", label: "Choose…" },
    { value: "de", label: "Germany" },
    { value: "fr", label: "France" },
    { value: "xx", label: "Nowhere", disabled: true },
  ];
  const el = {
    tagName: "SELECT",
    multiple,
    disabled,
    options,
    events: [],
    selectedIndex: 0,
    focus() {},
    dispatchEvent(e) {
      this.events.push(e.type);
    },
    get value() {
      return options[this.selectedIndex].value;
    },
    set value(v) {
      this.selectedIndex = options.findIndex((o) => o.value === v);
    },
  };
  return el;
}

describe("content.js on a <select>", () => {
  it("type chooses the option by label and fires input and change", async () => {
    const el = select();
    const { inputElement } = await load(el);
    const res = await inputElement({ selector: "#c", text: "Germany" });
    assert.equal(el.value, "de");
    assert.deepEqual(Array.from(res.selected), ["Germany"]);
    assert.equal(res.typed, true);
    assert.ok(el.events.includes("input") && el.events.includes("change"), el.events.join());
  });

  it("matches a value, and a label in another case", async () => {
    const el = select();
    const { selectOptions } = await load(el);
    selectOptions({ selector: "#c", values: ["fr"] });
    assert.equal(el.value, "fr");
    selectOptions({ selector: "#c", values: ["  germany "] });
    assert.equal(el.value, "de");
  });

  it("an unknown or disabled option changes nothing, and the error lists no options", async () => {
    const el = select();
    el.selectedIndex = 2;
    const { selectOptions } = await load(el);
    assert.throws(() => selectOptions({ selector: "#c", values: ["Spain"] }), (e) => /no option "Spain" in this list/.test(e.message) && !/Germany|France/.test(e.message));
    assert.throws(() => selectOptions({ selector: "#c", values: ["Nowhere"] }), /is disabled/);
    assert.equal(el.value, "fr");
    assert.deepEqual(el.events, []);
  });

  it("a list that takes one option refuses two; a multi-select takes them", async () => {
    const one = select();
    await assert.rejects(async () => (await load(one)).selectOptions({ selector: "#c", values: ["de", "fr"] }), /takes one option/);
    const many = select({ multiple: true });
    (await load(many)).selectOptions({ selector: "#c", values: ["de", "fr"] });
    assert.deepEqual(many.options.map((o) => !!o.selected), [false, true, true, false]);
  });

  it("anything else is refused", async () => {
    const { selectOptions } = await load({ tagName: "INPUT" });
    assert.throws(() => selectOptions({ selector: "i", values: ["x"] }), /not a <select>/);
  });
});
