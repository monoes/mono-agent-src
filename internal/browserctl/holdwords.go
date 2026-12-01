package browserctl

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
)

// The words a click, a key on a button and a dropdown choice are held for: the
// verbs and their forms, found as words of their own, joined by anything that
// is not a letter (send_now, re-publish) or written in camel case (sendNow).
// The same judgement is made in the page (pagejs/holdwords.js for the click
// probe, chrome-extension/form_page.js for a guarded fill); testdata/
// hold_words.json holds the cases all three agree on.

// holdWords are the single words held; "sign up" is also held as two.
var holdWords = []string{
	"submit", "submits", "submitted", "submitting", "resubmit", "resubmits", "resubmitted", "resubmitting",
	"send", "sends", "sent", "sending", "resend", "resends", "resent", "resending",
	"post", "posts", "posted", "posting", "repost", "reposts", "reposted", "reposting",
	"publish", "publishes", "published", "publishing", "republish", "republishes", "republished", "republishing",
	"unpublish", "unpublishes", "unpublished", "unpublishing",
	"pay", "pays", "paid", "paying", "repay", "prepay",
	"buy", "buys", "bought", "buying",
	"confirm", "confirms", "confirmed", "confirming",
	"order", "orders", "ordered", "ordering", "reorder", "reorders", "reordered", "reordering",
	"apply", "applies", "applied", "applying", "reapply",
	"signup", "signups", "signedup", "signingup", "signsup",
}

var (
	holdSet = func() map[string]bool {
		m := make(map[string]bool, len(holdWords))
		for _, w := range holdWords {
			m[w] = true
		}
		return m
	}()
	// plainHoldWords is the first judgement, kept so that nothing held by it
	// before is let go (it also matches beside letters outside ASCII).
	plainHoldWords = regexp.MustCompile(`(?i)\b(submit|send|post|publish|pay|buy|confirm|order|sign\s*up|apply)\b`)
	camelWord      = regexp.MustCompile(`([\p{Ll}\p{N}])(\p{Lu})`)
	camelAcronym   = regexp.MustCompile(`(\p{Lu})(\p{Lu}\p{Ll})`)
	signForm       = regexp.MustCompile(`^sign(s|ed|ing)?$`)
)

// SubmitWords reports whether any of texts says submit, send, post, publish,
// pay, buy, confirm, order, apply or sign up, in any of their forms.
func SubmitWords(texts ...string) bool {
	for _, t := range texts {
		if holdsWord(t) {
			return true
		}
	}
	return false
}

func holdsWord(text string) bool {
	// An invisible character (a zero-width space, a soft hyphen) hides no
	// word, whether it splits one or joins two: the text is judged with them
	// removed and with them as spaces.
	for _, as := range []rune{-1, ' '} {
		s := strings.Map(func(r rune) rune {
			if unicode.Is(unicode.Cf, r) {
				return as
			}
			return r
		}, text)
		if saysHoldWord(s) {
			return true
		}
	}
	return false
}

// saysHoldWord judges a text with no invisible characters left in it.
func saysHoldWord(s string) bool {
	if plainHoldWords.MatchString(s) {
		return true
	}
	apart := camelAcronym.ReplaceAllString(camelWord.ReplaceAllString(s, "$1 $2"), "$1 $2")
	for _, t := range []string{s, apart} {
		words := strings.FieldsFunc(strings.ToLower(t), func(r rune) bool { return !unicode.IsLetter(r) })
		for i, w := range words {
			if holdSet[w] || (signForm.MatchString(w) && i+1 < len(words) && words[i+1] == "up") {
				return true
			}
		}
	}
	return false
}

//go:embed pagejs/holdwords.js
var holdWordsTemplate string

// holdWordsJS defines holdsWord in a page script.
var holdWordsJS = func() string {
	list, err := json.Marshal(holdWords)
	if err != nil {
		panic(err)
	}
	return strings.Replace(holdWordsTemplate, "(__HOLD_WORDS__)", "("+string(list)+")", 1)
}()
