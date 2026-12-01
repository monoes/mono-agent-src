package browserctl

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// holdCases are the words every copy of the judgement agrees on
// (testdata/hold_words.json, which the extension's tests read too).
func holdCases(t *testing.T) (held, free []string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "hold_words.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c struct{ Held, Free []string }
	if err := json.Unmarshal(raw, &c); err != nil || len(c.Held) == 0 || len(c.Free) == 0 {
		t.Fatalf("hold_words.json: %v", err)
	}
	return c.Held, c.Free
}

func TestSubmitWords(t *testing.T) {
	held, free := holdCases(t)
	for _, text := range held {
		if !SubmitWords(text) {
			t.Errorf("%q is not held", text)
		}
	}
	for _, text := range free {
		if SubmitWords(text) {
			t.Errorf("%q is held", text)
		}
	}
	for _, word := range holdWords {
		if !SubmitWords(word, "") || !SubmitWords("x_"+word+"_y") || !SubmitWords("do"+strings.ToUpper(word[:1])+word[1:]) {
			t.Errorf("%q is not held in every spelling", word)
		}
	}
}

// The extension's guarded fill holds the same words: the same list, and the same
// patterns.
func TestTheFormFillerHoldsTheSameWords(t *testing.T) {
	js, err := os.ReadFile(filepath.Join("..", "..", "chrome-extension", "form_page.js"))
	if err != nil {
		t.Fatal(err)
	}
	list := regexp.MustCompile(`(?s)const HOLD_WORDS = new Set\(\[(.*?)\]\);`).FindSubmatch(js)
	if list == nil {
		t.Fatal("form_page.js has no HOLD_WORDS list")
	}
	var words []string
	for _, m := range regexp.MustCompile(`"([a-z]+)"`).FindAllSubmatch(list[1], -1) {
		words = append(words, string(m[1]))
	}
	if !slices.Equal(words, holdWords) {
		t.Fatalf("form_page.js holds %v\nholdwords.go holds %v", words, holdWords)
	}
	body := func(src string) string {
		from := strings.Index(src, "const holdsWord = ")
		to := strings.Index(src[from:], "\n  };")
		if from < 0 || to < 0 {
			t.Fatal("no holdsWord function")
		}
		return src[from : from+to]
	}
	if body(string(js)) != body(holdWordsTemplate) {
		t.Fatal("form_page.js's holdsWord is not pagejs/holdwords.js's")
	}
}
