package names

import (
	_ "embed"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"kallisti.chat/server/internal/emoji"
)

// Display names: free text next to the fixed name (the handle), only to
// show. They never identify anyone: no login, right or mention uses them.

// MaxDisplay: the longest display name (characters).
const MaxDisplay = 32

// maxAccents: so many marks may sit on one letter. Real scripts need up to
// four; more of them would draw over the lines around the name.
const maxAccents = 4

// address: something like name@host.example, in a name's Looks (so also
// with lookalike letters). Also with spaces, and with the ideographic dot
// that hosts may have.
var (
	address = regexp.MustCompile(`[^\s@]\s*@\s*[^\s@]*[^\s@.]\.[^\s@.]`)
	dots    = strings.NewReplacer("。", ".", "｡", ".")
)

const (
	joiner   = 0x200D // zero-width joiner
	selector = 0xFE0F // emoji variation selector
	keycap   = 0x20E3
)

// The flags made of invisible tag characters. Only these (England,
// Scotland, Wales): any other tags could hide text.
var tagFlags = strings.NewReplacer(tagFlag("gbeng"), "\U0001F3F4", tagFlag("gbsct"), "\U0001F3F4", tagFlag("gbwls"), "\U0001F3F4")

func tagFlag(region string) string {
	out := "\U0001F3F4"
	for _, r := range region {
		out += string(0xE0000 + r)
	}
	return out + "\U000E007F"
}

// blank: these count as visible in Unicode, but show nothing.
func blank(r rune) bool {
	switch r {
	case 0x2800, 0x13441, 0x13442, 0x16FE4, 0x1D159: // Braille, hieroglyphs, Khitan, a note
		return true
	}
	return ignorable(r)
}

// ignorable: shows nothing by itself (Unicode's default ignorables).
func ignorable(r rune) bool {
	return unicode.In(r, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point)
}

// Display is a display name as it is kept (NFC, single spaces), and why
// it cannot be one, or "". Joiners and variation selectors are only
// allowed in emoji, which need them; elsewhere they hide differences.
func Display(raw string) (name, why string) {
	if !utf8.ValidString(raw) || strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsControl(r) || r == utf8.RuneError }) {
		return "", "a display name cannot have control characters"
	}
	name = norm.NFC.String(strings.Join(strings.Fields(raw), " "))
	if n := utf8.RuneCountInString(name); n < 1 || n > MaxDisplay {
		return "", "a display name needs 1 to 32 characters"
	}
	rs := []rune(tagFlags.Replace(name))
	if unicode.IsMark(rs[0]) {
		return "", "a display name cannot start with an accent" // it would sit on what is before the name
	}
	for i, r := range rs {
		ok := emoji.Symbol(r) || unicode.IsPrint(r)
		switch {
		case r == joiner:
			ok = i+1 < len(rs) && emoji.Symbol(rs[i+1]) && endsEmoji(rs[:i])
		case r == selector:
			ok = i > 0 && (emoji.Symbol(rs[i-1]) || i+1 < len(rs) && rs[i+1] == keycap && strings.ContainsRune("#*0123456789", rs[i-1]))
		case blank(r):
			ok = false
		}
		if !ok {
			return "", "a display name cannot have invisible characters or text direction marks"
		}
	}
	if tooManyAccents(name) {
		return "", "a display name can have at most 4 accents on one letter"
	}
	if address.MatchString(Looks(dots.Replace(name))[0]) {
		return "", "a display name cannot look like an address on another server"
	}
	return name, ""
}

// tooManyAccents on one letter, also those that are a part of it (ế has
// two). Vowel signs with a width of their own (Mc) do not pile up.
func tooManyAccents(name string) bool {
	n := 0
	for _, r := range norm.NFD.String(name) {
		switch {
		case unicode.In(r, unicode.Mn, unicode.Me):
			if n++; n > maxAccents {
				return true
			}
		case !unicode.IsMark(r):
			n = 0
		}
	}
	return false
}

// endsEmoji: rs ends with an emoji (also with its variation selector or
// skin tone).
func endsEmoji(rs []rune) bool {
	if n := len(rs); n > 1 && rs[n-1] == selector {
		rs = rs[:n-1]
	}
	return len(rs) > 0 && emoji.Symbol(rs[len(rs)-1])
}

//go:embed lookalikes.txt
var lookalikesTxt string

// lookalikes: what characters look like (UTS #39's "confusables").
var lookalikes = sync.OnceValue(func() map[rune]string {
	char := func(hex string) rune {
		n, err := strconv.ParseUint(hex, 16, 21)
		if err != nil {
			panic("lookalikes.txt: " + err.Error())
		}
		return rune(n)
	}
	out := map[rune]string{}
	for line := range strings.Lines(lookalikesTxt) {
		to, from, ok := strings.Cut(strings.TrimSpace(line), ";")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		var look strings.Builder
		for _, c := range strings.Fields(to) {
			look.WriteRune(char(c))
		}
		for _, c := range strings.Fields(from) {
			out[char(c)] = look.String()
		}
	}
	return out
})

// skeleton is UTS #39's form of a text: the same for texts that look the
// same. NFKD where it has NFD: styled letters (𝐥, ⓛ) are their plain ones.
// bigI is what a capital I becomes ("l" in the table: it looks like one),
// also the I of other scripts.
func skeleton(s, bigI string) string {
	look := lookalikes()
	var b strings.Builder
	for _, r := range norm.NFKD.String(s) {
		if ignorable(r) {
			continue
		}
		to, ok := look[r]
		if !ok {
			b.WriteRune(r)
		} else if rest, isI := strings.CutPrefix(to, "l"); isI && unicode.IsLetter(r) && !unicode.IsLower(r) {
			b.WriteString(bigI + rest)
		} else {
			b.WriteString(to)
		}
	}
	return norm.NFKD.String(b.String())
}

// Looks are the ways to read a name, for the comparisons of display names
// with each other and with names (see Alike). Never an identity (as Key):
// different accounts may look the same.
//
// Beyond the skeleton they fold case and an "@" in front (names are shown
// with one). A capital I is an i in other letters, but looks like a small
// l: a name with one has two looks ("Iain" is iain and lain).
func Looks(name string) []string {
	s := strings.TrimLeft(norm.NFKD.String(strings.TrimSpace(name)), "@ ")
	read, seen := fold(s, "i"), fold(s, "l")
	if read == seen {
		return []string{read}
	}
	return []string{read, seen}
}

func fold(s, bigI string) string {
	// Capitals first (Cyrillic Н looks like H, its small н does not look
	// like h), then what the small letters look like.
	for range 4 {
		next := strings.ToLower(skeleton(s, bigI))
		if next == s {
			break
		}
		s = next
	}
	return s
}

// Alike: two names (their Looks) can be read as the same.
func Alike(a, b []string) bool {
	return slices.ContainsFunc(a, func(look string) bool { return slices.Contains(b, look) })
}

// Names that would pass for staff, the server or everyone. They are
// compared more strictly: i and l are the same ("ADMlN").
var reserved = sync.OnceValue(func() map[string]bool {
	out := map[string]bool{}
	for _, n := range []string{"admin", "superuser", "administrator", "moderator", "mod", "system", "server", "kallisti", "everyone", "here"} {
		out[strict(Looks(n))] = true
	}
	return out
})

// strict is the same for all looks of a name: they differ only in i and l.
func strict(looks []string) string { return strings.ReplaceAll(looks[0], "i", "l") }

// Reserved: nobody may have a display name with these Looks.
func Reserved(looks []string) bool { return reserved()[strict(looks)] }
