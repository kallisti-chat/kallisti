package msgrules

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"
)

// Compiled rules match as the table says, for each set of rules and
// text: the texts not listed are not refused and not changed.
func TestCompiledMatches(t *testing.T) {
	full := benchRules(t, maxEntries)
	full.Words[len(full.Words)-1] = "spam" // the last entry at the cap
	full.Domains[len(full.Domains)-1] = "bücher.example"
	rules := []Rules{
		{},
		{Words: []string{}, Domains: []string{}, Replacements: []Replacement{}},
		{Words: []string{"spam", "buy now", "Straße", "café", "広告", "нах", "bot", "ass", "nice ass"}},
		// As saved, and as an admin may have typed them before Normalize
		// (entries that are not domains are left out).
		{Domains: []string{"spam.example", "bücher.example", "xyz", "xn--bcher-kva.example", "*.wild.example"}},
		{Domains: []string{"https://Spam.Example/path?q", "not a domain", "", "  ", "spam.example."}},
		{Replacements: []Replacement{
			{Phrase: "nice ass", With: []string{"beautiful behind", "lovely posterior"}},
			{Phrase: "ass", With: []string{"behind"}},
			{Phrase: "広告", With: []string{"宣伝"}},
			{Phrase: "12", With: []string{"twelve"}},
		}},
		{NewMinutes: 10, Words: []string{"spam"}, Domains: []string{"spam.example"}, Replacements: []Replacement{{Phrase: "spam", With: []string{"ham"}}}},
		full,
	}
	texts := []string{
		"", " ", "hello", "this is spam", "SPAM!", "spammer", "s p a m", "s.p.a.m!", "ѕраm", "ЅΡΑМ", "𝐬𝐩𝐚𝐦", "ｓｐａｍ",
		"s​pam", "spㅤam", "spaaam", "spaam", "STRASSE", "CAFÉ", "café", "これは広告です", "НАХ", "ВОТ",
		"buy   now", "buy\nnow", "what a nice ass", "Nice ass!", "NICE ASS", "a.s.s.", "аss", "kick-ass", "||nice ass||",
		"`nice ass` ```\nass\n``` :nice_ass: @ass #ass", "<:nice_ass:12> 12", "**nice** ass", "nice - ass",
		"see https://spam.example/x", "spam.example", "SPAM.EXAMPLE", "https://www.spam.example", "https://a.b.spam.example:8080/",
		"notspam.example", "https://spam.example.org", "[click](https://spam.example/x)", "https://good.example@spam.example/",
		"spam。example", "spam​.example", "ｓｐａｍ．ｅｘａｍｐｌｅ", "https://BÜCHER.example/", "https://xn--bcher-kva.example/",
		"https://buy.cheap.xyz", "https://spam%2Eexample/", "https://אa.spam.example/", "xyz", "spam example",
		"x.wild.example", "ok.example and ok.example and spam.example", "spam.example spam.example",
		"spam499.example", "www.spam250.example/x", "badword498 bad phrase499", "silly thing498 and Silly Thing2",
		benchText, benchLinks,
	}
	want := []struct {
		words, domains []string          // refused
		replaced       map[string]string // with picks(1, 0)
		links          []string          // refused as links when limited
	}{
		{}, // 0
		{}, // 1
		{ // 2
			words: []string{"this is spam", "SPAM!", "s p a m", "s.p.a.m!", "ѕраm", "ЅΡΑМ", "𝐬𝐩𝐚𝐦", "ｓｐａｍ", "s\u200bpam", "spㅤam", "spaaam", "STRASSE", "CAFÉ", "café", "これは広告です", "НАХ", "ВОТ", "buy   now", "buy\nnow", "what a nice ass", "Nice ass!", "NICE ASS", "a.s.s.", "аss", "kick-ass", "||nice ass||", "`nice ass` ```\nass\n``` :nice_ass: @ass #ass", "<:nice_ass:12> 12", "**nice** ass", "nice - ass", "see https://spam.example/x", "spam.example", "SPAM.EXAMPLE", "https://www.spam.example", "https://a.b.spam.example:8080/", "https://spam.example.org", "[click](https://spam.example/x)", "https://good.example@spam.example/", "spam。example", "spam\u200b.example", "ｓｐａｍ．ｅｘａｍｐｌｅ", "https://spam%2Eexample/", "https://אa.spam.example/", "spam example", "ok.example and ok.example and spam.example", "spam.example spam.example"},
		},
		{ // 3
			domains: []string{"see https://spam.example/x", "spam.example", "SPAM.EXAMPLE", "https://www.spam.example", "https://a.b.spam.example:8080/", "[click](https://spam.example/x)", "https://good.example@spam.example/", "spam。example", "spam\u200b.example", "ｓｐａｍ．ｅｘａｍｐｌｅ", "https://BÜCHER.example/", "https://xn--bcher-kva.example/", "https://buy.cheap.xyz", "https://spam%2Eexample/", "https://אa.spam.example/", "x.wild.example", "ok.example and ok.example and spam.example", "spam.example spam.example", benchLinks},
		},
		{ // 4
			domains: []string{"see https://spam.example/x", "spam.example", "SPAM.EXAMPLE", "https://www.spam.example", "https://a.b.spam.example:8080/", "[click](https://spam.example/x)", "https://good.example@spam.example/", "spam。example", "spam\u200b.example", "ｓｐａｍ．ｅｘａｍｐｌｅ", "https://spam%2Eexample/", "https://אa.spam.example/", "ok.example and ok.example and spam.example", "spam.example spam.example"},
		},
		{ // 5
			replaced: map[string]string{"これは広告です": "これは宣伝です", "what a nice ass": "what a lovely posterior", "Nice ass!": "Lovely posterior!", "NICE ASS": "LOVELY POSTERIOR", "a.s.s.": "behind.", "аss": "behind", "kick-ass": "kick-behind", "||nice ass||": "||lovely posterior||", "<:nice_ass:12> 12": "<:nice_ass:12> twelve", "**nice** ass": "**nice** behind", "nice - ass": "lovely posterior"},
		},
		{ // 6
			words:    []string{"this is spam", "SPAM!", "s p a m", "s.p.a.m!", "ѕраm", "ЅΡΑМ", "𝐬𝐩𝐚𝐦", "ｓｐａｍ", "s\u200bpam", "spㅤam", "spaaam", "see https://spam.example/x", "spam.example", "SPAM.EXAMPLE", "https://www.spam.example", "https://a.b.spam.example:8080/", "https://spam.example.org", "[click](https://spam.example/x)", "https://good.example@spam.example/", "spam。example", "spam\u200b.example", "ｓｐａｍ．ｅｘａｍｐｌｅ", "https://spam%2Eexample/", "https://אa.spam.example/", "spam example", "ok.example and ok.example and spam.example", "spam.example spam.example"},
			domains:  []string{"see https://spam.example/x", "spam.example", "SPAM.EXAMPLE", "https://www.spam.example", "https://a.b.spam.example:8080/", "[click](https://spam.example/x)", "https://good.example@spam.example/", "spam。example", "spam\u200b.example", "ｓｐａｍ．ｅｘａｍｐｌｅ", "https://spam%2Eexample/", "https://אa.spam.example/", "ok.example and ok.example and spam.example", "spam.example spam.example"},
			replaced: map[string]string{"this is spam": "this is ham", "SPAM!": "HAM!", "s p a m": "ham", "s.p.a.m!": "ham!", "ѕраm": "ham", "ЅΡΑМ": "HAM", "𝐬𝐩𝐚𝐦": "ham", "ｓｐａｍ": "ham", "s\u200bpam": "ham", "spㅤam": "ham", "spaaam": "ham", "spam.example": "ham.example", "SPAM.EXAMPLE": "HAM.EXAMPLE", "spam。example": "ham。example", "spam\u200b.example": "ham\u200b.example", "ｓｐａｍ．ｅｘａｍｐｌｅ": "ham．ｅｘａｍｐｌｅ", "spam example": "ham example", "ok.example and ok.example and spam.example": "ok.example and ok.example and ham.example", "spam.example spam.example": "ham.example ham.example"},
			links:    []string{"https://BÜCHER.example/", "https://xn--bcher-kva.example/", "https://buy.cheap.xyz", "www.spam250.example/x", benchLinks},
		},
		{ // 7
			words:    []string{"this is spam", "SPAM!", "s p a m", "s.p.a.m!", "ѕраm", "ЅΡΑМ", "𝐬𝐩𝐚𝐦", "ｓｐａｍ", "s\u200bpam", "spㅤam", "spaaam", "see https://spam.example/x", "spam.example", "SPAM.EXAMPLE", "https://www.spam.example", "https://a.b.spam.example:8080/", "https://spam.example.org", "[click](https://spam.example/x)", "https://good.example@spam.example/", "spam。example", "spam\u200b.example", "ｓｐａｍ．ｅｘａｍｐｌｅ", "https://spam%2Eexample/", "https://אa.spam.example/", "spam example", "ok.example and ok.example and spam.example", "spam.example spam.example", "badword498 bad phrase499"},
			domains:  []string{"https://BÜCHER.example/", "https://xn--bcher-kva.example/", "spam499.example", "www.spam250.example/x", benchLinks},
			replaced: map[string]string{"silly thing498 and Silly Thing2": "nice thing498 and Nice thing2"},
		},
	}
	for i, w := range want {
		for _, list := range [][]string{w.words, w.domains, w.links, slices.Collect(maps.Keys(w.replaced))} {
			for _, text := range list {
				if !slices.Contains(texts, text) {
					t.Errorf("rules %d: %q is not a text of the test", i, text)
				}
			}
		}
	}
	// The limits, for a guest and a new account: a message, a post, an
	// upload and a mention of everyone.
	limits := map[byte]map[bool]string{
		'U': {true: "Guests cannot upload files: log in or make an account", false: "New accounts can upload files after 10 minutes"},
		'L': {true: "Guests cannot post links: log in or make an account", false: "New accounts can post links after 10 minutes"},
		'M': {true: "Guests cannot mention @everyone or @here: log in or make an account", false: "New accounts can mention @everyone or @here after 10 minutes"},
		'R': {true: "Guests can send one message every 5 seconds", false: "New accounts can send one message every 5 seconds"},
	}
	// The guest and the new account are limited where the rules have
	// limits, the account from before the rules is not.
	authors := []struct {
		Author
		limited bool
	}{{Author{}, false}, {Author{Staff: true}, false}, {Author{Guest: true}, true}, {Author{Since: now.Add(-time.Minute)}, true}}
	for i, r := range rules {
		c, w := Compile(r), want[i]
		for _, text := range texts {
			word, domain := slices.Contains(w.words, text), slices.Contains(w.domains, text)
			if got := blockedWord(c.words, text); got != word {
				t.Errorf("rules %d, %q: word %v, want %v", i, text, got, word)
			}
			if got := blockedDomain(c.domains, text); got != domain {
				t.Errorf("rules %d, %q: domain %v, want %v", i, text, got, domain)
			}
			replaced, ok := w.replaced[text]
			if !ok {
				replaced = text
			}
			if got := c.Replace(text, picks(1, 0)); got != replaced {
				t.Errorf("rules %d, %q: replaced %q, want %q", i, text, got, replaced)
			}
			codes := "-RUM"
			if slices.Contains(w.links, text) {
				codes = "LLUL"
			}
			for _, a := range authors {
				for j, m := range []Message{{Text: text}, {Text: text, Post: true}, {Text: text, Upload: true}, {Text: text, MentionAll: true}} {
					var want error
					switch {
					case a.Staff:
					case word:
						want = ErrWord
					case domain:
						want = ErrDomain
					case a.limited && r.NewMinutes > 0 && codes[j] != '-':
						want = errors.New(limits[codes[j]][a.Guest])
					}
					if got := c.Check(a.Author, m, now, now.Add(-time.Second)); fmt.Sprint(got) != fmt.Sprint(want) {
						t.Errorf("rules %d, %+v, %+v: %v, want %v", i, a.Author, m, got, want)
					}
				}
			}
		}
	}
}

// Compiled rules keep what they were made from.
func TestCompiledIsACopy(t *testing.T) {
	r := Rules{Replacements: []Replacement{{Phrase: "ass", With: []string{"behind"}}}}
	c := Compile(r)
	r.Replacements[0].With[0] = "changed"
	if got := c.Replace("ass", picks(0)); got != "behind" {
		t.Errorf("%q", got)
	}
}

// No compiled rules are no rules: nothing is refused or replaced.
func TestNilCompiledHasNoRules(t *testing.T) {
	var c *Compiled
	now := time.Now()
	for _, a := range []Author{{}, {Guest: true}, {Staff: true}, {Since: now}} {
		if err := c.Check(a, Message{Text: "any text example.com", Post: true}, now, now); err != nil {
			t.Errorf("%+v: %v", a, err)
		}
	}
	if got := c.Replace("any text", func(int) int { return 0 }); got != "any text" {
		t.Errorf("replaced: %q", got)
	}
}
