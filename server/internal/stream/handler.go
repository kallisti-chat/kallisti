package stream

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/time/rate"

	"kallisti.chat/server/internal/clientip"
	"kallisti.chat/server/internal/config"
)

// Handler serves /api/stream: a WebSocket per voice session, separate from
// the voice connection so video never delays voice. The first message is
// {"type":"auth","token":...} with a token from the sidecar; then text
// commands (start, stop, watch, unwatch) and, from a streamer, binary
// frames (see Hub.Frame). Commands about the streamer's own stream say
// "camera": true for its camera; "session" names a watched stream by id.
type Handler struct {
	Hub            *Hub
	Redeem         func(token string) (session uint32, ok bool)
	AllowedOrigins []string
	// Conns limits the open connections, also those without a token yet.
	// Nil: no limit (tests).
	Conns             *clientip.Conns
	TrustForwardedFor bool // for the client's address, see clientip.Of
	// A streamer's upload (screen and camera together), at most (frames
	// above it are dropped).
	BytesPerSecond int
	// Dynamic stream limits (bytesPerSecond, maxSide, maxFps), if set.
	Limits func() (bytesPerSecond int, maxSide int, maxFps int)
}

const (
	authTimeout  = 10 * time.Second
	writeTimeout = 10 * time.Second // a peer that takes longer is gone
	outFrames    = 32               // frames queued per connection before it counts as full
	outTexts     = 32
	maxAuth      = 1024             // bytes, before the token is checked
	maxText      = maxPreview + 256 // a command (a preview is the largest)
	textsPerSec  = 10               // commands per second, steady
	soundsPerSec = 100              // sound frames per second (20 ms each: 50), steady
)

type command struct {
	Type    string `json:"type"`
	Token   string `json:"token"`
	Session uint32 `json:"session"` // watch, unwatch, keyframe: the stream's id
	Image   string `json:"image"`   // preview
	Config
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !config.OriginAllowed(h.AllowedOrigins, r.Header.Get("Origin")) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	if h.Conns != nil {
		ip := clientip.Of(r, h.TrustForwardedFor)
		if status := h.Conns.Add(ip); status != 0 {
			http.Error(w, "too many connections", status)
			return
		}
		defer h.Conns.Remove(ip)
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// Any browser origin may connect: no cookie is read, the first
		// message must bring a token.
		InsecureSkipVerify: true,
		CompressionMode:    websocket.CompressionDisabled,
	})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(maxAuth)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	authCtx, authCancel := context.WithTimeout(ctx, authTimeout)
	_, data, err := ws.Read(authCtx)
	authCancel()
	var auth command
	if err != nil || json.Unmarshal(data, &auth) != nil || auth.Type != "auth" {
		ws.Close(websocket.StatusPolicyViolation, "no authentication")
		return
	}
	session, ok := h.Redeem(auth.Token)
	if !ok {
		ws.Close(websocket.StatusPolicyViolation, "bad token")
		return
	}

	ws.SetReadLimit(maxFrame + headerSize)
	c := &conn{frames: make(chan []byte, outFrames), texts: make(chan []byte, outTexts), cancel: cancel}
	h.Hub.Connect(session, c)
	defer h.Hub.Disconnect(session, c)
	go c.write(ctx, ws)
	bps := h.BytesPerSecond
	side := maxSide
	fps := 60
	if h.Limits != nil {
		bps, side, fps = h.Limits()
	}
	// With the limits, for the streamer's encoders.
	c.SendText(map[string]any{"type": "ready", "limits": map[string]any{"bytesPerSecond": bps, "maxSide": side, "maxFps": fps}})
	bytes := rate.NewLimiter(rate.Limit(bps), 2*bps)
	texts := rate.NewLimiter(textsPerSec, 2*textsPerSec)
	sounds := rate.NewLimiter(soundsPerSec, soundsPerSec/2)
	fpsLimiter := rate.NewLimiter(rate.Limit(fps), max(10, 2*fps))
	// Binary frames are read into one buffer, reused: the hub copies what
	// it queues and OnSound keeps nothing (see Hub.OnSound). Between
	// frames it is at most maxKeptBuffer; a keyframe's larger one is let go
	// at the start of the next turn, after this frame is fully handled.
	var buf []byte
	for {
		buf = keptBuffer(buf)
		typ, r, err := ws.Reader(ctx)
		if err != nil {
			return
		}
		var data []byte
		if typ == websocket.MessageBinary {
			buf, err = readMessage(r, buf)
			data = buf
		} else {
			data, err = io.ReadAll(r)
		}
		if err != nil {
			return
		}
		if typ == websocket.MessageBinary {
			if h.Limits != nil {
				curBps, curSide, curFps := h.Limits()
				if curBps != bps || curSide != side || curFps != fps {
					bps, side, fps = curBps, curSide, curFps
					bytes.SetLimit(rate.Limit(bps))
					bytes.SetBurst(2 * bps)
					fpsLimiter.SetLimit(rate.Limit(fps))
					fpsLimiter.SetBurst(max(10, 2*fps))
					c.SendText(map[string]any{"type": "limits", "limits": map[string]any{"bytesPerSecond": bps, "maxSide": side, "maxFps": fps}})
				}
			}
			if len(data) > 0 && data[0]&audioFlag != 0 && !sounds.Allow() {
				continue // many tiny sound frames would multiply at every listener
			}
			isAudio := len(data) > 0 && data[0]&audioFlag != 0
			isKey := len(data) > 0 && data[0]&keyFlag != 0
			if !isAudio && !isKey && !fpsLimiter.Allow() {
				h.Hub.Dropped(FrameID(session, data))
				continue
			}
			if bytes.AllowN(time.Now(), len(data)) {
				h.Hub.Frame(session, data)
			} else {
				h.Hub.Dropped(FrameID(session, data))
			}
			continue
		}
		var cmd command
		if len(data) > maxText || !texts.Allow() || json.Unmarshal(data, &cmd) != nil {
			continue
		}
		switch cmd.Type {
		case "start":
			if err := h.start(session, cmd.Config); err != nil {
				c.SendText(map[string]any{"type": "error", "message": err.Error(), "camera": cmd.Camera})
			} else {
				c.SendText(map[string]any{"type": "started", "camera": cmd.Camera})
			}
		case "stop":
			h.Hub.Stop(ID(session, cmd.Camera))
		case "watch":
			if err := h.Hub.Watch(session, cmd.Session); err != nil {
				c.SendText(map[string]any{"type": "error", "message": err.Error(), "session": cmd.Session})
			}
		case "unwatch":
			h.Hub.Unwatch(session, cmd.Session)
		case "preview":
			h.Hub.SetPreview(ID(session, cmd.Camera), cmd.Image) // a bad one is dropped
		case "keyframe": // a viewer's decoder needs one
			h.Hub.RequestKey(session, cmd.Session)
		}
	}
}

// maxKeptBuffer is the most a streamer's read buffer holds between frames.
// Delta frames fit and reuse it; a keyframe's buffer is used once.
const maxKeptBuffer = 64 * 1024

// keptBuffer is the buffer to read the next frame into: buf while its
// capacity is at most maxKeptBuffer, else nil (it was grown for one big frame).
func keptBuffer(buf []byte) []byte {
	if cap(buf) > maxKeptBuffer {
		return nil
	}
	return buf
}

// readMessage reads a message into buf, as io.ReadAll does, but reuses
// buf so small frames make no garbage. It grows as the message needs, at
// most the read limit (maxFrame + headerSize) and a byte; the caller drops
// a buffer over maxKeptBuffer (keptBuffer).
func readMessage(r io.Reader, buf []byte) ([]byte, error) {
	buf = buf[:0]
	for {
		if len(buf) == cap(buf) {
			// One byte past the limit is enough to see the message end.
			buf = slices.Grow(buf, max(1, min(max(512, len(buf)), maxFrame+headerSize+1-len(buf))))
		}
		n, err := r.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if err == io.EOF {
			return buf, nil
		}
		if err != nil {
			return buf, err
		}
	}
}

// conn queues what goes out; it never blocks the hub.
type conn struct {
	frames chan []byte
	texts  chan []byte
	cancel func() // ends the connection
}

func (c *conn) Close() { c.cancel() }

func (c *conn) SendFrame(b []byte) bool {
	select {
	case c.frames <- b:
		return true
	default:
		return false
	}
}

func (c *conn) Room() bool { return len(c.frames) <= outFrames/4 }

func (c *conn) SendText(v any) {
	b, _ := json.Marshal(v) // our own messages always marshal
	select {
	case c.texts <- b:
	default:
		slog.Warn("stream connection full, a message was dropped")
	}
}

func (c *conn) write(ctx context.Context, ws *websocket.Conn) {
	defer c.cancel()
	for {
		var typ websocket.MessageType
		var b []byte
		select { // control messages first
		case b = <-c.texts:
			typ = websocket.MessageText
		default:
			select {
			case b = <-c.texts:
				typ = websocket.MessageText
			case b = <-c.frames:
				typ = websocket.MessageBinary
			case <-ctx.Done():
				return
			}
		}
		wctx, done := context.WithTimeout(ctx, writeTimeout)
		err := ws.Write(wctx, typ, b)
		done()
		if err != nil {
			return
		}
	}
}

// Tokens are single-use, short-lived stream tokens for voice sessions,
// issued over the authenticated voice connection (the sidecar).
type Tokens struct {
	mu     sync.Mutex
	tokens map[string]token
	now    func() time.Time
}

type token struct {
	session uint32
	expires time.Time
}

const tokenLifetime = time.Minute

func NewTokens() *Tokens { return &Tokens{tokens: map[string]token{}, now: time.Now} }

func (t *Tokens) Issue(session uint32) string {
	b := make([]byte, 24)
	rand.Read(b)
	s := hex.EncodeToString(b)
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	for k, v := range t.tokens {
		if now.After(v.expires) {
			delete(t.tokens, k)
		}
	}
	t.tokens[s] = token{session: session, expires: now.Add(tokenLifetime)}
	return s
}

func (t *Tokens) Redeem(s string) (uint32, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	v, ok := t.tokens[s]
	delete(t.tokens, s)
	if !ok || t.now().After(v.expires) {
		return 0, false
	}
	return v.session, true
}

// start: Hub.Start within the admins' largest side (see Limits).
func (h *Handler) start(session uint32, c Config) error {
	side := maxSide
	if h.Limits != nil {
		_, side, _ = h.Limits()
	}
	if c.Width > side || c.Height > side {
		return fmt.Errorf("the server allows at most %d pixels on the long side", side)
	}
	return h.Hub.Start(session, c)
}
