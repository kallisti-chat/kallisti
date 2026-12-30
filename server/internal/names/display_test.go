package names

import (
	"strings"
	"testing"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

func TestDisplay(t *testing.T) {
	flag := tagFlag("gbsct")
	for in, want := range map[string]string{
		"Lain Iwakura":          "Lain Iwakura",
		"  two \u00a0 words ":   "two words",
		"e\u0301mile":           "émile", // kept as NFC
		"岩倉 玲音":                 "岩倉 玲音",
		"لين":                   "لين", // right-to-left letters are fine, marks are not
		"x":                     "x",
		"Mira Quartz (mira)":    "Mira Quartz (mira)",
		"cat 🐈‍⬛":               "cat 🐈‍⬛",
		"👩🏽‍🚀 space":            "👩🏽‍🚀 space",
		"🏳️‍🌈":                  "🏳️‍🌈",
		"❤️‍🔥":                  "❤️‍🔥",
		"👨‍👩‍👧‍👦":               "👨‍👩‍👧‍👦",
		"1️⃣ one":               "1️⃣ one",
		"🇯🇵":                    "🇯🇵",
		flag:                    flag,
		strings.Repeat("ä", 32): strings.Repeat("ä", 32),
	} {
		if got, why := Display(in); got != want || why != "" {
			t.Errorf("Display(%q) = %q, %q", in, got, why)
		}
	}
	for what, in := range map[string]string{
		"empty": "", "only spaces": " \u3000 ", "too long": strings.Repeat("ä", 33),
		"a new line": "a\nb", "a tab": "a\tb", "a C1 control": "a\u0085b", "NUL": "a\x00", "bad UTF-8": "a\xff",
		"zero-width space": "la\u200bin", "non-joiner": "la\u200cin", "a joiner in letters": "la\u200din",
		"a joiner at the end": "👩\u200d", "a joiner at the start": "\u200d👩", "a joiner before a letter": "👩\u200da",
		"two joiners": "👩\u200d\u200d🚀", "word joiner": "a\u2060b", "BOM": "a\ufeffb", "soft hyphen": "a\u00adb",
		"RLO": "a\u202eb", "RLM": "a\u200fb", "LRM": "a\u200eb", "isolate": "a\u2066b\u2069", "Arabic letter mark": "a\u061cb",
		"a selector on a letter": "a\ufe0f", "a text selector": "❤\ufe0e", "two selectors": "❤\ufe0f\ufe0f", "a selector on a digit": "1\ufe0f",
		"an ideographic selector": "岩\U000E0100", "Hangul filler": "\u3164", "half-width filler": "\uffa0", "grapheme joiner": "a\u034fb",
		"blank Braille": "\u2800", "tags": "x\U000E0061", "hidden tags in a flag": tagFlag("secret"),
		"private use": "\ue000", "only an accent": "\u0301", "an accent first": "\u0301a",
	} {
		if got, why := Display(in); why == "" || got != "" {
			t.Errorf("%s: Display(%q) = %q, %q", what, in, got, why)
		}
	}
}

func TestAccents(t *testing.T) {
	for _, name := range []string{
		"Nguyễn Thế Ệ", "e" + strings.Repeat("\u0301", 4), // Vietnamese; just enough
		"လျှို့ဝှက်", "ရွှံ့", // Burmese
		"བསྒྲུབས", "ཧཱུྃ", // Tibetan
		"ที่นี่ น้ำ", "ស្ត្រី", "हिन्दी क्षत्रिय", "മലയാളം", // Thai, Khmer, Devanagari, Malayalam
		"בְּרֵאשִׁ֖ית", "مُحَمَّدٌ", "が ぎ パ", "한국어", // Hebrew with points, Arabic, kana, Hangul
		"1️⃣2️⃣3️⃣", "❤️❤️❤️❤️❤️", "👨‍👩‍👧‍👦👩🏽‍🚀🏳️‍🌈",
	} {
		if _, why := Display(name); why != "" {
			t.Errorf("Display(%q): %s", name, why)
		}
	}
	for _, name := range []string{
		"e" + strings.Repeat("\u0301", 5),
		"\u1ebf" + strings.Repeat("\u0323", 3),       // ế has two already
		"a" + strings.Repeat("\u20dd", 5),            // circles around it
		"\u1000\u0301\u0301\u0301\u103b\u0301\u0301", // a wide sign does not start over
		"ok 😀" + strings.Repeat("\u0301", 5),
	} {
		if _, why := Display(name); !strings.Contains(why, "accents") {
			t.Errorf("Display(%q): %q", name, why)
		}
	}
}

// An @ fakes a handle or an address, at any place.
func TestNoAtSign(t *testing.T) {
	for _, name := range []string{
		"Mira Quartz @mira", "Mira Quartz (@mira)", "Mira Quartz ＠mira", "Mira Quartz (＠mira)", "Mira Quartz ﹫mira",
		"@lain", "＠lain", "﹫lain", " @ lain", "@@lain", "lain@", "@", "＠", "lain @ work", "DJ@night", "you@me...", "a @ b. c", "@ a.b", "🐈@", "@\u0301a",
		// Addresses on other servers.
		"alice@chat.example.org", "Alice@Chat.Example.org", "@alice@chat.example.org", "\u0430lice@chat.example.org",
		"alice＠chat．example．org", "alice @ chat.example.org", "I am alice@chat.example.org", "x@127.0.0.1:18799",
		"岩倉@例え。jp", "alice@chat․example․org", "🐈@social.example",
	} {
		if got, why := Display(name); got != "" || why != "a display name cannot have an @ sign" {
			t.Errorf("Display(%q) = %q, %q", name, got, why)
		}
	}
	for _, name := range []string{"Mira Quartz", "Mira Quartz (mira)", "Dr. Who", "chat.example.org", "lain at work"} {
		if got, why := Display(name); got != name || why != "" {
			t.Errorf("Display(%q) = %q, %q", name, got, why)
		}
	}
	// Every character that becomes an @ or looks like one.
	n := 0
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if s := string(r); r != '@' && (strings.Contains(norm.NFKD.String(s), "@") || strings.Contains(lookalikes()[r], "@")) {
			n++
			if _, why := Display("lain " + s + "lain"); why == "" {
				t.Errorf("%U passes", r)
			}
		}
	}
	if n < 2 {
		t.Errorf("only %d characters like @", n)
	}
}

// alike checks both directions.
func alike(t *testing.T, a, b string, want bool) {
	t.Helper()
	if Alike(Looks(a), Looks(b)) != want || Alike(Looks(b), Looks(a)) != want {
		t.Errorf("%q %q and %q %q: alike is not %v", a, Looks(a), b, Looks(b), want)
	}
}

func TestAlike(t *testing.T) {
	for _, same := range [][]string{
		{"lain", "Lain", "LAIN", "l\u0430in", "L\u0410IN", "Iain", "I\u0430in", "\u0406ain", "1ain", "|ain", "la\u0456n", "ｌａｉｎ", "𝐥𝐚𝐢𝐧", "ⓛⓐⓘⓝ", "@lain", " ＠Lain", "la\u200bin", "L\u0391\u0399\u039d", "ꓡꓮꓲꓠ"},
		{"hello", "\u041dello", "h\u0435ll\u043e", "HELLO", "he11o", "hell0", "heIlo"},
		{"ali", "ALI", "Ali", "\u0430li", "AL\u0406"},
		{"all", "All", "ALL", "AlI", "a11"},
		{"mod", "MOD", "rnod", "m\u043ed", "m0d"},
		{"alice@chat.example.org", "\u0410lice@chat.example.org"},
		{"émile", "e\u0301mile", "ÉMILE"},
	} {
		for _, n := range same {
			alike(t, same[0], n, true)
		}
	}
	// A handle in capitals or with a capital I, too.
	for _, two := range [][2]string{{"LAIN", "Iain"}, {"LAIN", "l\u0430in"}, {"Iain", "Lain"}, {"Iain", "iain"}, {"ALI", "ali"}, {"Ian", "lan"}} {
		alike(t, two[0], two[1], true)
	}
	for _, two := range [][2]string{
		{"ali", "All"}, {"ali", "all"}, {"Ali", "ALL"}, {"lain", "iain"}, {"lain", "laln"}, {"bill", "bili"}, // i is not l
		{"lain", "lane"}, {"lain", "lain2"}, {"lain", "Lain Iwakura"}, {"émile", "emile"}, {"alice", "alice@chat.example.org"}, {"岩倉", "玲音"},
	} {
		alike(t, two[0], two[1], false)
	}
}

func TestReserved(t *testing.T) {
	for _, n := range []string{"admin", "Admin", "ADMIN", "aDmIn", "ADMlN", "adm1n", "ADM\u0406N", "\u0430dmin", "SuperUser", "AdmInIstrator", "Moderator", "m0d",
		"K\u0430llisti", "KALLISTI", "kaIIisti", "Everyone", "@here", "ＳＥＲＶＥＲ", "system"} {
		if !Reserved(Looks(n)) {
			t.Errorf("%q is not reserved", n)
		}
	}
	for _, n := range []string{"Admiral", "", "Ali", "administer"} {
		if Reserved(Looks(n)) {
			t.Errorf("%q is reserved", n)
		}
	}
}

// Looks are the same again for every character of the table, small or
// capital: two forms of one look would tell lookalikes apart.
func TestLooksAreStable(t *testing.T) {
	if n := len(lookalikes()); n < 6000 {
		t.Fatalf("only %d lookalikes", n)
	}
	for r := range lookalikes() {
		if ignorable(r) || unicode.IsSpace(r) || r == '@' {
			continue
		}
		looks := Looks(string(r))
		for _, a := range looks {
			if again := Looks(a); len(again) != 1 || again[0] != a {
				t.Errorf("%U: %q, then %q", r, a, again)
			}
		}
		if strict(looks) != strict(looks[len(looks)-1:]) {
			t.Errorf("%U: the looks %q differ in more than i and l", r, looks)
		}
	}
}

func BenchmarkLooks(b *testing.B) {
	for b.Loop() {
		Looks("Lain Iwakura")
	}
}
