package mediasize

import (
	"bytes"
	"strings"
	"testing"
)

func syncsafe(n int) []byte {
	return []byte{byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
}

// id3 is an ID3v2 tag of a version (2, 3 or 4) with the frames and some
// padding, then an MPEG frame header.
func id3(version, flags byte, frames ...[]byte) []byte {
	body := append(bytes.Join(frames, nil), make([]byte, 16)...)
	b := append([]byte{'I', 'D', '3', version, 0, flags}, syncsafe(len(body))...)
	return append(append(b, body...), 0xff, 0xfb, 0x90, 0x64)
}

func frame(version byte, id string, body ...byte) []byte {
	switch version {
	case 2:
		return append(append([]byte(id), byte(len(body)>>16), byte(len(body)>>8), byte(len(body))), body...)
	case 3:
		return append(append(append([]byte(id), be32(uint32(len(body)))...), 0, 0), body...)
	}
	return append(append(append([]byte(id), syncsafe(len(body))...), 0, 0), body...)
}

func text(enc byte, s string) []byte { return append([]byte{enc}, s...) }

func u16(bom, little bool, s string) []byte {
	var b []byte
	if bom {
		b = []byte{0xfe, 0xff}
		if little {
			b = []byte{0xff, 0xfe}
		}
	}
	for _, r := range s {
		if little {
			b = append(b, byte(r), byte(r>>8))
		} else {
			b = append(b, byte(r>>8), byte(r))
		}
	}
	return b
}

func tags(data []byte, ctype string) Tags {
	return ReadTags(bytes.NewReader(data), int64(len(data)), ctype)
}

func TestID3(t *testing.T) {
	picture := frame(4, "APIC", make([]byte, 5000)...)
	for _, c := range []struct {
		name string
		data []byte
		want Tags
	}{
		{"v2.4 UTF-8, picture first", id3(4, 0, picture, frame(4, "TIT2", text(3, "Blåbær")...), frame(4, "TPE1", text(3, "Ane\x00Bo")...)), Tags{"Blåbær", "Ane, Bo"}},
		{"v2.3 Latin-1", id3(3, 0, frame(3, "TPE1", text(0, "C\xe9l\x00")...), frame(3, "TIT2", text(0, "Song")...)), Tags{"Song", "Cél"}},
		{"v2.3 UTF-16 little-endian with BOM", id3(3, 0, frame(3, "TIT2", text(1, string(u16(true, true, "Été")))...)), Tags{Title: "Été"}},
		{"v2.4 UTF-16 big-endian without BOM", id3(4, 0, frame(4, "TPE1", text(2, string(u16(false, false, "Ωmega")))...)), Tags{Artist: "Ωmega"}},
		{"v2.2", id3(2, 0, frame(2, "TT2", text(0, "Old")...), frame(2, "TP1", text(0, "Band")...)), Tags{"Old", "Band"}},
		{"control characters and spaces", id3(4, 0, frame(4, "TIT2", text(3, " A\tB\x1b[31m ")...)), Tags{Title: "A B[31m"}},
		{"long title", id3(4, 0, frame(4, "TIT2", text(3, strings.Repeat("ab", 300))...)), Tags{Title: strings.Repeat("ab", 100)}},
		{"extended header (v2.4)", id3(4, 0x40, append(append(syncsafe(6), 1, 0), frame(4, "TIT2", text(3, "X")...)...)), Tags{Title: "X"}},
		{"no tag", []byte{0xff, 0xfb, 0x90, 0x64}, Tags{}},
		{"cut in a frame", id3(4, 0, frame(4, "TIT2", text(3, "Song")...))[:14], Tags{}},
	} {
		if got := tags(c.data, "audio/mpeg"); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// iTunes tags: moov/udta/meta/ilst/©nam|©ART/data.
func TestMP4Tags(t *testing.T) {
	item := func(typ, s string) []byte { return box(typ, box("data", be32(1), be32(0), []byte(s))) }
	ilst := box("ilst", item("\xa9ART", "Artist"), item("\xa9nam", "Title"))
	data := mp4(mvhd(0, 1000, 10), box("udta", box("meta", be32(0), box("hdlr", make([]byte, 24)), ilst)))
	if got := tags(data, "audio/mp4"); got != (Tags{"Title", "Artist"}) {
		t.Errorf("%+v", got)
	}
}
