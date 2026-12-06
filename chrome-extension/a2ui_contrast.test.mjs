// The side panel's cards stay readable: typed text, placeholders and the
// buttons a card has turned off clear WCAG AA (4.5:1) against what they sit on,
// in the light and the dark palette (#1792). Colors are read from the CSS
// itself, so a change to a token or a rule is checked as it is.
// `node --test chrome-extension/a2ui_contrast.test.mjs`
import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

const HERE = dirname(fileURLToPath(import.meta.url));
const panel = readFileSync(join(HERE, "sidepanel.css"), "utf8");
const cards = readFileSync(join(HERE, "a2ui.css"), "utf8");

// The tokens of :root, and of :root under prefers-color-scheme: dark.
function tokens(block) {
  const out = {};
  for (const m of block.matchAll(/(--[a-z0-9-]+):\s*(oklch\([^)]*\))/g)) out[m[1]] = m[2];
  return out;
}
const lightBlock = panel.slice(panel.indexOf(":root"), panel.indexOf("@media (prefers-color-scheme: dark)"));
const darkStart = panel.indexOf("@media (prefers-color-scheme: dark)");
const darkBlock = panel.slice(darkStart, panel.indexOf("}\n}", darkStart));
const light = tokens(lightBlock);
const dark = { ...light, ...tokens(darkBlock) };

// oklch(L C H) to linear sRGB (Björn Ottosson's OKLab matrices), clipped.
function linear(oklch) {
  const [L, C, H] = oklch.slice(6, -1).trim().split(/\s+/).map(Number);
  const a = C * Math.cos((H * Math.PI) / 180);
  const b = C * Math.sin((H * Math.PI) / 180);
  const l = (L + 0.3963377774 * a + 0.2158037573 * b) ** 3;
  const m = (L - 0.1055613458 * a - 0.0638541728 * b) ** 3;
  const s = (L - 0.0894841775 * a - 1.291485548 * b) ** 3;
  return [
    4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
    -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
    -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
  ].map((v) => Math.min(1, Math.max(0, v)));
}
const luminance = (c) => {
  const [r, g, b] = linear(c);
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
};
function ratio(fg, bg) {
  const [x, y] = [luminance(fg), luminance(bg)].sort((p, q) => q - p);
  return (x + 0.05) / (y + 0.05);
}

// The declarations of the rule whose selector list is exactly sel.
function rule(sel) {
  const i = cards.indexOf(`${sel} {`);
  assert.ok(i >= 0, `a2ui.css has no rule ${sel}`);
  return cards.slice(i, cards.indexOf("}", i));
}
const prop = (body, name) => {
  const m = body.match(new RegExp(`(?:^|[\\s;{])${name}:\\s*([^;]+);`));
  return m ? m[1].trim() : "";
};
const token = (value) => (value.match(/var\((--[a-z0-9-]+)\)/) || [])[1];

for (const [scheme, t] of [["light", light], ["dark", dark]]) {
  test(`card text fields and placeholders are readable (${scheme})`, () => {
    const field = rule(".a2ui-input");
    const bg = t[token(prop(field, "background"))];
    assert.ok(ratio(t[token(prop(field, "color"))], bg) >= 4.5, "typed text");
    const ph = rule(".a2ui-input::placeholder");
    assert.equal(prop(ph, "opacity"), "1", "a placeholder is not faded by the browser");
    assert.ok(ratio(t[token(prop(ph, "color"))], bg) >= 4.5, "placeholder");
  });

  test(`a card's turned-off buttons are readable (${scheme})`, () => {
    const off = rule('.a2ui-btn[aria-disabled="true"]');
    assert.equal(prop(off, "opacity"), "", "no opacity fades the label");
    for (const variant of ["", "-primary", "-danger"]) {
      const base = variant ? rule(`.a2ui-btn${variant}`) : rule(".a2ui-btn");
      const offVariant = variant ? cards.includes(`.a2ui-btn${variant}[aria-disabled="true"] {`) && rule(`.a2ui-btn${variant}[aria-disabled="true"]`) : off;
      const fg = t[token(prop(offVariant || "", "color") || prop(off, "color") || prop(base, "color"))];
      const bg = t[token(prop(offVariant || "", "background") || prop(off, "background") || prop(base, "background"))];
      assert.ok(fg && bg, `colors of .a2ui-btn${variant} when off`);
      assert.ok(ratio(fg, bg) >= 4.5, `.a2ui-btn${variant} when off: ${ratio(fg, bg).toFixed(2)}`);
    }
  });
}
