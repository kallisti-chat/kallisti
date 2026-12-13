package mediasize

import (
	"encoding/binary"
	"io"
	"strings"
	"unicode"
	"unicode/utf16"
)

// Tags: an audio file's title and artist from its tags ("": none).
type Tags struct{ Title, Artist string }

const (
	maxTag   = 200  // characters kept of a tag
	maxText  = 1024 // bytes read of a tag's text
	maxFrame = 256  // ID3 frame headers read
)

// ReadTags reads the title and artist of MP3 (ID3v2.2 to 2.4) and MP4
// audio (iTunes tags). Only the headers and the two texts are read, so a
// large cover costs nothing.
func ReadTags(r io.ReaderAt, size int64, ctype string) Tags {
	var t Tags
	switch ctype {
	case "audio/mpeg":
		t = id3Tags(r, size)
	case "audio/mp4":
		t = (&walker{r: r, budget: maxHeaders}).mp4Tags(size)
	}
	return Tags{cleanTag(t.Title), cleanTag(t.Artist)}
}

// field is the title or the artist (nil: neither).
func (t *Tags) field(title, artist bool) *string {
	switch {
	case title:
		return &t.Title
	case artist:
		return &t.Artist
	}
	return nil
}

func syncsafeInt(b []byte) int64 {
	return int64(b[0]&0x7f)<<21 | int64(b[1]&0x7f)<<14 | int64(b[2]&0x7f)<<7 | int64(b[3]&0x7f)
}

// id3Tags reads TIT2 and TPE1 (TT2 and TP1 in version 2.2) of an ID3v2
// tag at the file's start.
func id3Tags(r io.ReaderAt, size int64) Tags {
	var t Tags
	h := read(r, 0, size, 10)
	if len(h) < 10 || string(h[:3]) != "ID3" || h[3] < 2 || h[3] > 4 {
		return t
	}
	// APPROXIMATION: in versions 2.2 and 2.3 the unsynchronisation flag
	// covers the frame headers too; only the texts are resynchronised here,
	// so frames after one with 0xFF bytes can be missed (rare in practice).
	// Version 2.4 tags with plain (not syncsafe) frame sizes are not read
	// past a frame of 128 bytes or more.
	version, unsync := h[3], h[5]&0x80 != 0
	end, off, head := min(size, 10+syncsafeInt(h[6:])), int64(10), int64(10)
	if version == 2 {
		head = 6
	} else if h[5]&0x40 != 0 { // an extended header
		x := read(r, off, end, 4)
		if len(x) < 4 {
			return t
		}
		if version == 3 {
			off += 4 + int64(binary.BigEndian.Uint32(x))
		} else {
			off += syncsafeInt(x)
		}
	}
	for range maxFrame {
		fh := read(r, off, end, head)
		if int64(len(fh)) < head || fh[0] == 0 { // the end, or padding
			break
		}
		var id string
		var n int64
		var flags byte
		switch version {
		case 2:
			id, n = string(fh[:3]), int64(fh[3])<<16|int64(fh[4])<<8|int64(fh[5])
		case 3:
			id, n, flags = string(fh[:4]), int64(binary.BigEndian.Uint32(fh[4:])), fh[9]
		default:
			id, n, flags = string(fh[:4]), syncsafeInt(fh[4:]), fh[9]
		}
		start := off + head
		if off = start + n; off > end {
			break
		}
		field := t.field(id == "TIT2" || id == "TT2", id == "TPE1" || id == "TP1")
		if field == nil || *field != "" {
			continue
		}
		b := read(r, start, off, maxText)
		switch {
		case version == 3 && flags&0xc0 != 0, version == 4 && flags&0x0c != 0: // compressed or encrypted
			continue
		case version == 3 && flags&0x20 != 0, version == 4 && flags&0x40 != 0: // a group's byte
			b = b[min(1, len(b)):]
		}
		if version == 4 && flags&0x01 != 0 { // the data length
			b = b[min(4, len(b)):]
		}
		if unsync || version == 4 && flags&0x02 != 0 {
			b = []byte(strings.ReplaceAll(string(b), "\xff\x00", "\xff"))
		}
		*field = id3Text(b)
	}
	return t
}

// id3Text is a text frame's values (an encoding byte, then texts ended by
// a zero), joined by commas.
func id3Text(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	var s []rune
	switch enc, b := b[0], b[1:]; enc {
	case 0: // ISO-8859-1
		for _, c := range b {
			s = append(s, rune(c))
		}
	case 1, 2: // UTF-16, with a BOM (1) or big-endian (2)
		var o binary.ByteOrder = binary.BigEndian
		if len(b) >= 2 && b[0] == 0xff && b[1] == 0xfe {
			o = binary.LittleEndian
		}
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = o.Uint16(b[2*i:])
		}
		s = utf16.Decode(u)
	case 3: // UTF-8
		s = []rune(string(b))
	}
	var values []string
	for v := range strings.SplitSeq(string(s), "\x00") {
		if v = strings.TrimSpace(strings.ReplaceAll(v, "\ufeff", "")); v != "" {
			values = append(values, v)
		}
	}
	return strings.Join(values, ", ")
}

// mp4Tags reads ©nam and ©ART in moov/udta/meta/ilst.
func (w *walker) mp4Tags(size int64) Tags {
	var t Tags
	w.within(0, size, []string{"moov", "udta", "meta"}, func(start, end int64) {
		if string(read(w.r, start+4, end, 4)) != "hdlr" { // a full box (ISO), not QuickTime's
			start += 4
		}
		w.within(start, end, []string{"ilst"}, func(start, end int64) {
			w.boxes(start, end, func(typ string, start, end int64) bool {
				field := t.field(typ == "\xa9nam", typ == "\xa9ART")
				if field != nil {
					w.within(start, end, []string{"data"}, func(start, end int64) {
						if b := read(w.r, start, end, maxText); len(b) > 8 && binary.BigEndian.Uint32(b) == 1 { // UTF-8
							*field = string(b[8:])
						}
					})
				}
				return true
			})
		})
	})
	return t
}

// within calls f with the body of the first box at path in [off, end).
func (w *walker) within(off, end int64, path []string, f func(start, end int64)) {
	if len(path) == 0 {
		f(off, end)
		return
	}
	w.boxes(off, end, func(typ string, start, end int64) bool {
		if typ != path[0] {
			return true
		}
		w.within(start, end, path[1:], f)
		return false
	})
}

// cleanTag: valid UTF-8 without control characters, spaces as one,
// maxTag characters at most.
func cleanTag(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r), r == '\ufeff':
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxTag {
		s = strings.TrimSpace(string(r[:maxTag]))
	}
	return s
}
