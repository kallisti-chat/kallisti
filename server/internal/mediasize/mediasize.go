// Package mediasize reads the size of pictures and videos and the length
// of videos and audio from their headers, so clients can keep the space
// for them before they load, and the title and artist of audio (tags.go).
// Best effort: zero is unknown. Only headers are read, a bounded number
// of bytes whatever the input.
package mediasize

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"io"
	"math"
	"math/bits"
	"mime"
	"net/http"

	"kallisti.chat/server/internal/imagesize"
)

type Info struct {
	Width, Height int
	Duration      int64 // milliseconds
}

const (
	// Larger sides are nonsense (or hostile): unknown.
	maxSide = 1<<16 - 1
	// Longer is nonsense too (or "unknown" in a field without a marker).
	maxDuration = 1e12 // milliseconds: 31 years
	// Box and element headers read per file at most.
	maxHeaders = 4096
)

// Probe reads what it can from a file of a type the server stores
// (see files.storedType).
func Probe(r io.ReaderAt, size int64, ctype string) Info {
	var i Info
	switch ctype {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		i = picture(r, size, ctype == "image/jpeg")
	case "image/avif":
		i = (&walker{r: r, budget: maxHeaders}).avif(size)
	case "image/jxl":
		i = (&walker{r: r, budget: maxHeaders}).jxl(size)
	case "video/mp4", "audio/mp4":
		i = (&walker{r: r, budget: maxHeaders}).mp4(size)
	case "video/webm":
		i = (&walker{r: r, budget: maxHeaders}).webm(size)
	}
	if i.Width <= 0 || i.Height <= 0 || i.Width > maxSide || i.Height > maxSide {
		i.Width, i.Height = 0, 0
	}
	if i.Duration < 0 || i.Duration > maxDuration {
		i.Duration = 0
	}
	return i
}

func picture(r io.ReaderAt, size int64, jpeg bool) Info {
	w, h, err := imagesize.Size(io.NewSectionReader(r, 0, size), imagesize.MaxSide, imagesize.MaxPixels)
	if err != nil {
		return Info{}
	}
	if jpeg && Turned(ExifOrientation(r, size)) {
		w, h = h, w
	}
	return Info{Width: w, Height: h}
}

// Turned: an Exif orientation turns a picture by 90 or 270 degrees.
func Turned(orientation uint16) bool { return orientation >= 5 && orientation <= 8 }

// ExifOrientation is a JPEG's Exif orientation (1 to 8, browsers turn the
// picture by it; 0: none).
func ExifOrientation(r io.ReaderAt, size int64) uint16 {
	var h [4]byte
	if _, err := r.ReadAt(h[:2], 0); err != nil || h[0] != 0xff || h[1] != 0xd8 {
		return 0
	}
	off := int64(2) // after SOI
	for range 64 {
		if _, err := r.ReadAt(h[:], off); err != nil || h[0] != 0xff {
			return 0
		}
		marker, n := h[1], int64(binary.BigEndian.Uint16(h[2:]))
		switch {
		case marker == 0xda || marker == 0xd9 || n < 2: // image data: no Exif before it
			return 0
		case marker == 0xe1:
			seg := read(r, off+4, min(off+2+n, size), 1<<16)
			if len(seg) > 6 && string(seg[:6]) == "Exif\x00\x00" {
				return orientation(seg[6:])
			}
		}
		off += 2 + n
	}
	return 0
}

// orientation reads tag 0x0112 from the first IFD of TIFF data (0: none).
func orientation(t []byte) uint16 {
	if len(t) < 8 {
		return 0
	}
	var o binary.ByteOrder = binary.BigEndian
	if string(t[:2]) == "II" {
		o = binary.LittleEndian
	}
	ifd := int64(o.Uint32(t[4:]))
	if ifd+2 > int64(len(t)) {
		return 0
	}
	n := int64(o.Uint16(t[ifd:]))
	for e := ifd + 2; e+12 <= int64(len(t)) && e < ifd+2+12*n; e += 12 {
		if o.Uint16(t[e:]) == 0x0112 {
			return o.Uint16(t[e+8:])
		}
	}
	return 0
}

// read reads [start, end), at most limit bytes (nil: cannot).
func read(r io.ReaderAt, start, end, limit int64) []byte {
	if start < 0 || end <= start {
		return nil
	}
	b := make([]byte, min(end-start, limit))
	if _, err := r.ReadAt(b, start); err != nil {
		return nil
	}
	return b
}

// walker reads a file's boxes or elements; all headers it reads count
// against its budget, so no input makes it work long.
type walker struct {
	r      io.ReaderAt
	budget int
}

// boxes calls f with the type and body of each MP4 box in [off, end)
// until f returns false.
func (w *walker) boxes(off, end int64, f func(typ string, start, end int64) bool) {
	var h [16]byte
	for ; off+8 <= end && w.budget > 0; w.budget-- {
		if _, err := w.r.ReadAt(h[:8], off); err != nil {
			return
		}
		size, head := int64(binary.BigEndian.Uint32(h[:4])), int64(8)
		switch size {
		case 0: // to the end
			size = end - off
		case 1: // 64-bit size
			if _, err := w.r.ReadAt(h[8:], off+8); err != nil {
				return
			}
			large := binary.BigEndian.Uint64(h[8:])
			if large > uint64(end-off) {
				return
			}
			size, head = int64(large), 16
		}
		if size < head || size > end-off || !f(string(h[4:8]), off+head, off+size) {
			return
		}
		off += size
	}
}

// mp4: moov → mvhd (length), first trak whose tkhd has a size.
func (w *walker) mp4(size int64) Info {
	var i Info
	w.boxes(0, size, func(typ string, start, end int64) bool {
		if typ != "moov" {
			return true
		}
		w.boxes(start, end, func(typ string, start, end int64) bool {
			switch {
			case typ == "mvhd":
				i.Duration = mvhdDuration(read(w.r, start, end, 32))
			case typ == "trak" && i.Width == 0:
				w.boxes(start, end, func(typ string, start, end int64) bool {
					if typ == "tkhd" {
						i.Width, i.Height = tkhdSize(read(w.r, start, end, 96))
					}
					return typ != "tkhd"
				})
			}
			return true
		})
		return false
	})
	return i
}

func mvhdDuration(b []byte) int64 {
	var scale, d uint64
	switch {
	case len(b) >= 20 && b[0] == 0:
		scale, d = uint64(binary.BigEndian.Uint32(b[12:])), uint64(binary.BigEndian.Uint32(b[16:]))
		if d == math.MaxUint32 {
			return 0 // unknown
		}
	case len(b) >= 32 && b[0] == 1:
		scale, d = uint64(binary.BigEndian.Uint32(b[20:])), binary.BigEndian.Uint64(b[24:])
	default:
		return 0
	}
	if scale == 0 || d/scale > math.MaxInt64/1000-1 {
		return 0
	}
	return int64(d/scale*1000 + d%scale*1000/scale)
}

// tkhdSize: width and height (16.16 fixed point) after the matrix, as
// players show them: turned by about 90 or 270 degrees, they swap.
func tkhdSize(b []byte) (w, h int) {
	at := 76 // version 0
	if len(b) > 0 && b[0] == 1 {
		at = 88
	}
	if len(b) < at+8 {
		return 0, 0
	}
	w, h = int(binary.BigEndian.Uint32(b[at:])>>16), int(binary.BigEndian.Uint32(b[at+4:])>>16)
	m := b[at-36:]
	if a, b := int32(binary.BigEndian.Uint32(m)), int32(binary.BigEndian.Uint32(m[4:])); abs(b) > abs(a) {
		w, h = h, w
	}
	return w, h
}

func abs(v int32) int64 { return max(int64(v), -int64(v)) }

// DetectType is http.DetectContentType of a file's start without
// parameters, and with AVIF, which it does not know.
func DetectType(head []byte) string {
	switch {
	case isAVIF(head):
		return "image/avif"
	case bytes.HasPrefix(head, jxlCodestream) || bytes.HasPrefix(head, jxlContainer):
		return "image/jxl"
	}
	t, _, _ := mime.ParseMediaType(http.DetectContentType(head))
	return t
}

// isAVIF: head begins with an ftyp box with the brand avif (picture) or
// avis (sequence), major or compatible.
func isAVIF(head []byte) bool {
	if len(head) < 16 || string(head[4:8]) != "ftyp" {
		return false
	}
	end := min(int64(binary.BigEndian.Uint32(head)), int64(len(head)))
	for at := int64(8); at+4 <= end; at += 4 {
		if b := string(head[at : at+4]); at != 12 && (b == "avif" || b == "avis") { // 12: the minor version
			return true
		}
	}
	return false
}

// avif: the size from meta → iprp → ipco: the largest ispe (a grid's
// tiles have their own), swapped if an irot turns it by 90 or 270
// degrees; a sequence without one: its track's. Only sizes inline
// pictures may have (see imagesize): one larger ispe refuses all.
func (w *walker) avif(size int64) Info {
	var i Info
	turned, huge := false, false
	w.boxes(0, size, func(typ string, start, end int64) bool {
		if typ != "meta" {
			return true
		}
		w.boxes(start+4, end, func(typ string, start, end int64) bool { // after version and flags
			if typ != "iprp" {
				return true
			}
			w.boxes(start, end, func(typ string, start, end int64) bool {
				if typ != "ipco" {
					return true
				}
				w.boxes(start, end, func(typ string, start, end int64) bool {
					switch b := read(w.r, start, end, 12); {
					case typ == "ispe" && len(b) == 12:
						pw, ph := int64(binary.BigEndian.Uint32(b[4:])), int64(binary.BigEndian.Uint32(b[8:]))
						huge = huge || pw > imagesize.MaxSide || ph > imagesize.MaxSide
						if !huge && pw*ph > int64(i.Width*i.Height) {
							i.Width, i.Height = int(pw), int(ph)
						}
					case typ == "irot" && len(b) > 0:
						turned = turned || b[0]&1 == 1
					}
					return !huge
				})
				return false
			})
			return false
		})
		return false
	})
	if huge {
		return Info{}
	}
	if i.Width == 0 {
		i = w.mp4(size)
	}
	if turned {
		i.Width, i.Height = i.Height, i.Width
	}
	if !imagesize.Within(i.Width, i.Height, imagesize.MaxSide, imagesize.MaxPixels) {
		return Info{}
	}
	return Info{Width: i.Width, Height: i.Height}
}

// JPEG XL signatures: a bare codestream, or one in boxes.
var (
	jxlCodestream = []byte{0xff, 0x0a}
	jxlContainer  = []byte("\x00\x00\x00\x0cJXL \r\n\x87\n")
)

// jxl: the size from the codestream's SizeHeader, turned by the
// orientation in the ImageMetadata after it (as Exif's: 5 to 8 turn by 90
// or 270 degrees). Only sizes inline pictures may have (see imagesize).
func (w *walker) jxl(size int64) Info {
	head := read(w.r, 0, size, 32)
	if !bytes.HasPrefix(head, jxlCodestream) {
		head = w.jxlBoxes(size)
	}
	if !bytes.HasPrefix(head, jxlCodestream) {
		return Info{}
	}
	b := bitReader{b: head[2:]}
	small := b.u(1) == 1
	height := b.jxlSize(small)
	var width uint64
	if ratio := b.u(3); ratio == 0 {
		width = b.jxlSize(small)
	} else {
		r := jxlRatios[ratio]
		width = height * r[0] / r[1]
	}
	orientation := uint32(1)
	if allDefault := b.u(1) == 1; !allDefault && b.u(1) == 1 { // extra fields
		orientation = 1 + b.u(3)
	}
	if b.short || width > imagesize.MaxSide || height > imagesize.MaxSide ||
		!imagesize.Within(int(width), int(height), imagesize.MaxSide, imagesize.MaxPixels) {
		return Info{}
	}
	if Turned(uint16(orientation)) {
		width, height = height, width
	}
	return Info{Width: int(width), Height: int(height)}
}

// jxlBoxes: the codestream's first bytes from a container (a jxlc box,
// or jxlp boxes after their index).
func (w *walker) jxlBoxes(size int64) []byte {
	var head []byte
	w.boxes(0, size, func(typ string, start, end int64) bool {
		switch typ {
		case "jxlc":
			head = read(w.r, start, end, 32)
			return false
		case "jxlp":
			head = append(head, read(w.r, start+4, end, int64(32-len(head)))...)
		}
		return len(head) < 32
	})
	return head
}

// Width to height for SizeHeader.ratio 1 to 7.
var jxlRatios = [8][2]uint64{{}, {1, 1}, {12, 10}, {4, 3}, {3, 2}, {16, 9}, {5, 4}, {2, 1}}

// bitReader reads bits the lowest first; past the end it reads zeros and
// is short.
type bitReader struct {
	b     []byte
	pos   int
	short bool
}

func (r *bitReader) u(n int) uint32 {
	var v uint32
	for i := range n {
		if r.pos >= 8*len(r.b) {
			r.short = true
			return 0
		}
		v |= uint32(r.b[r.pos/8]>>(r.pos%8)&1) << i
		r.pos++
	}
	return v
}

// jxlSize is a SizeHeader dimension: in multiples of 8 if small, else
// U32(1 + 9, 13, 18 or 30 bits).
func (r *bitReader) jxlSize(small bool) uint64 {
	if small {
		return uint64(r.u(5)+1) * 8
	}
	return uint64(r.u([4]int{9, 13, 18, 30}[r.u(2)])) + 1
}

// EBML ids (Matroska, WebM).
const (
	idEBML          = 0x1a45dfa3
	idSegment       = 0x18538067
	idInfo          = 0x1549a966
	idTimecodeScale = 0x2ad7b1
	idDuration      = 0x4489
	idTracks        = 0x1654ae6b
	idTrackEntry    = 0xae
	idVideo         = 0xe0
	idPixelWidth    = 0xb0
	idPixelHeight   = 0xba
	idDisplayWidth  = 0x54b0
	idDisplayHeight = 0x54ba
	idDisplayUnit   = 0x54b2
	idCluster       = 0x1f43b675
)

// elements calls f with the id and body of each EBML element in
// [off, end) until f returns false. An element of unknown size runs to
// end, and is the last.
func (w *walker) elements(off, end int64, f func(id uint32, start, end int64) bool) {
	for ; off < end && w.budget > 0; w.budget-- {
		id, start, size, ok := w.element(off, end)
		if !ok {
			return
		}
		if size < 0 { // unknown
			f(id, start, end)
			return
		}
		if !f(id, start, start+size) {
			return
		}
		off = start + size
	}
}

// element reads the header at off: id, body start and size (unknown:
// -1). ok is false for broken headers and sizes beyond end.
func (w *walker) element(off, end int64) (id uint32, start, size int64, ok bool) {
	var h [12]byte
	n, _ := w.r.ReadAt(h[:min(12, end-off)], off)
	b := h[:n]
	idLen := vintLen(b)
	if idLen == 0 || idLen > 4 {
		return 0, 0, 0, false
	}
	for _, c := range b[:idLen] {
		id = id<<8 | uint32(c)
	}
	b = b[idLen:]
	sizeLen := vintLen(b)
	if sizeLen == 0 {
		return 0, 0, 0, false
	}
	v := uint64(b[0]) & (0xff >> sizeLen)
	unknown := v == 0xff>>sizeLen
	for _, c := range b[1:sizeLen] {
		v, unknown = v<<8|uint64(c), unknown && c == 0xff
	}
	start = off + int64(idLen+sizeLen)
	switch {
	case unknown:
		return id, start, -1, true
	case v > uint64(end-start):
		return 0, 0, 0, false
	}
	return id, start, int64(v), true
}

// vintLen is the length of the variable-size integer b starts with (0:
// none, or longer than b).
func vintLen(b []byte) int {
	if len(b) == 0 || b[0] == 0 {
		return 0
	}
	if n := bits.LeadingZeros8(b[0]) + 1; n <= len(b) {
		return n
	}
	return 0
}

func (w *walker) uint(start, end int64) uint64 {
	var v uint64
	if end-start <= 8 {
		for _, c := range read(w.r, start, end, 8) {
			v = v<<8 | uint64(c)
		}
	}
	return v
}

func (w *walker) float(start, end int64) float64 {
	switch b := read(w.r, start, end, 8); len(b) {
	case 4:
		return float64(math.Float32frombits(binary.BigEndian.Uint32(b)))
	case 8:
		return math.Float64frombits(binary.BigEndian.Uint64(b))
	}
	return 0
}

// webm: EBML header, Segment → Info (length), Tracks → first video track
// (pixel or display size). Info and Tracks come before the first Cluster.
func (w *walker) webm(size int64) Info {
	var i Info
	first := true
	w.elements(0, size, func(id uint32, start, end int64) bool {
		if first {
			first = false
			return id == idEBML
		}
		if id != idSegment {
			return true
		}
		w.elements(start, end, func(id uint32, start, end int64) bool {
			switch id {
			case idInfo:
				i.Duration = w.info(start, end)
			case idTracks:
				w.elements(start, end, func(id uint32, start, end int64) bool {
					if id == idTrackEntry {
						i.Width, i.Height = w.trackSize(start, end)
					}
					return i.Width == 0
				})
			}
			return id != idCluster
		})
		return false
	})
	return i
}

// info: Duration × TimecodeScale (nanoseconds) in milliseconds.
func (w *walker) info(start, end int64) int64 {
	scale, d := uint64(1_000_000), 0.0
	w.elements(start, end, func(id uint32, start, end int64) bool {
		switch id {
		case idTimecodeScale:
			scale = cmp.Or(w.uint(start, end), scale) // empty: the default
		case idDuration:
			d = w.float(start, end)
		}
		return true
	})
	ms := d * float64(scale) / 1e6
	if !(ms > 0 && ms <= maxDuration) { // also NaN
		return 0
	}
	return int64(math.Round(ms))
}

// trackSize: a track entry's video size, the display size if it has one
// in pixels (DisplayUnit 0) or as an aspect ratio (3).
func (w *walker) trackSize(start, end int64) (width, height int) {
	var pw, ph, dw, dh, unit uint64
	w.elements(start, end, func(id uint32, start, end int64) bool {
		if id != idVideo {
			return true
		}
		w.elements(start, end, func(id uint32, start, end int64) bool {
			switch v := w.uint(start, end); id {
			case idPixelWidth:
				pw = v
			case idPixelHeight:
				ph = v
			case idDisplayWidth:
				dw = v
			case idDisplayHeight:
				dh = v
			case idDisplayUnit:
				unit = v
			}
			return true
		})
		return false
	})
	switch {
	case dw == 0 || dh == 0 || unit != 0 && unit != 3:
	case unit == 0:
		pw, ph = dw, dh
	default:
		pw = uint64(math.Round(float64(ph) * float64(dw) / float64(dh)))
	}
	return side(pw), side(ph)
}

func side(v uint64) int {
	if v > maxSide {
		return 0
	}
	return int(v)
}
