  // holdwords.js: whether words are ones a click is held for, as holdwords.go
  // judges them. __HOLD_WORDS__ is that file's list. form_page.js has its own
  // copy of both (a test compares them).
  const HOLD_WORDS = new Set(__HOLD_WORDS__);
  const holdsWord = (text) => {
    // An invisible character (a zero-width space, a soft hyphen) hides no
    // word, whether it splits one or joins two: the text is judged with them
    // removed and with them as spaces.
    const says = (s) => {
      if (/\b(submit|send|post|publish|pay|buy|confirm|order|sign\s*up|apply)\b/i.test(s)) return true;
      // Words are runs of letters, in camel case apart too: send_now, publishNow.
      const apart = s.replace(/([\p{Ll}\p{N}])(\p{Lu})/gu, "$1 $2").replace(/(\p{Lu})(\p{Lu}\p{Ll})/gu, "$1 $2");
      return [s, apart].some((t) => {
        const words = t.toLowerCase().split(/[^\p{L}]+/u).filter(Boolean);
        return words.some((w, i) => HOLD_WORDS.has(w) || (/^sign(s|ed|ing)?$/.test(w) && words[i + 1] === "up"));
      });
    };
    const raw = String(text == null ? "" : text);
    return ["", " "].some((as) => says(raw.replace(/\p{Cf}/gu, as)));
  };
