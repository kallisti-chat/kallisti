// Command server is the Kallisti server: the web app, accounts, text
// channels, and voice through its built-in Mumble server (or a Murmur at
// MUMBLE_HOST).
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"kallisti.chat/server/internal/auth"
	"kallisti.chat/server/internal/backup"
	"kallisti.chat/server/internal/bridge"
	"kallisti.chat/server/internal/certs"
	"kallisti.chat/server/internal/clientip"
	"kallisti.chat/server/internal/config"
	"kallisti.chat/server/internal/emoji"
	"kallisti.chat/server/internal/fedi"
	"kallisti.chat/server/internal/filelink"
	"kallisti.chat/server/internal/files"
	"kallisti.chat/server/internal/metrics"
	"kallisti.chat/server/internal/mumbled"
	"kallisti.chat/server/internal/preview"
	"kallisti.chat/server/internal/push"
	"kallisti.chat/server/internal/recording"
	"kallisti.chat/server/internal/sidecar"
	"kallisti.chat/server/internal/site"
	"kallisti.chat/server/internal/store"
	"kallisti.chat/server/internal/stream"
	"kallisti.chat/server/internal/thumbs"
	"kallisti.chat/server/internal/translation"
	"kallisti.chat/server/internal/whip"
)

// A streamer's upload, at most: 8 Mbit/s (frames above it are dropped);
// streams from OBS at the same time, at most.
const (
	streamBytesPerSecond = 1 << 20
	whipMaxSessions      = 20
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "import-murmur" {
		if err := importMurmur(os.Args[2:], os.Getenv, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "import-murmur:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		slog.Error(err.Error())
		os.Exit(1)
	}
}

// The web listener serves plain HTTP; only a trusted proxy can tell it
// that the browser used HTTPS. Warn without changing existing setups.
func warnConfig(cfg config.Config, logger *slog.Logger) {
	if slices.Contains(cfg.AllowedOrigins, "*") {
		logger.Warn("ALLOWED_ORIGINS is *: every origin can connect (development only)")
	}
	if cfg.TrustForwardedFor {
		return
	}
	for _, origin := range cfg.AllowedOrigins {
		u, err := url.Parse(origin)
		if err == nil && u.Scheme == "https" && u.Host != "" {
			logger.Warn("ALLOWED_ORIGINS includes HTTPS but TRUST_FORWARDED_FOR is not 1: login cookies will lack Secure and the __Host- prefix; this setting also controls trust of X-Forwarded-Proto. Enable it only behind a trusted reverse proxy that sets the headers, with direct access to the app port blocked (see docs/configuration.md)")
			return
		}
	}
}

func run() error {
	cfg, err := config.Parse(os.Getenv)
	if err != nil {
		return err
	}
	warnConfig(cfg, slog.Default())
	// Bound first: a taken port stops the start before anything is changed.
	metricsLn, err := listenMetrics(cfg.MetricsListen)
	if err != nil {
		return err
	}

	// A copy before the database is opened: updates migrate it (one-way).
	if cfg.BackupDir != "" {
		if path, err := backup.BeforeStart(cfg.DBPath, cfg.BackupDir, cfg.BackupKeep, time.Now()); err != nil {
			return fmt.Errorf("backup before the start: %w", explainUnwritable(cfg.DBPath, err))
		} else if path != "" {
			slog.Info("database backup before the start", "file", path)
		}
	}
	db, err := store.Open(cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open database %s: %w", cfg.DBPath, explainUnwritable(cfg.DBPath, err))
	}
	defer db.Close()
	if err := db.RenameReactionEmoji(emoji.Normal); err != nil {
		return fmt.Errorf("reactions in the current emoji form: %w", err)
	}
	// With the built-in server, admins manage the text channels: the
	// configured ones only seed a new server.
	setUp := db.EnsureChannels
	if cfg.Builtin != nil {
		setUp = db.SeedChannels
	}
	if err := setUp(cfg.TextChannels); err != nil {
		return fmt.Errorf("set up text channels: %w", err)
	}

	hub, err := sidecar.NewHub(db, time.Now)
	if err != nil {
		return fmt.Errorf("load text channels: %w", err)
	}
	accounts := &auth.Service{
		Store:             db,
		Now:               time.Now,
		AllowedOrigins:    cfg.AllowedOrigins,
		TrustForwardedFor: cfg.TrustForwardedFor,
		ServerPassword:    cfg.Builtin == nil || cfg.Builtin.Password != "",
	}
	accounts.Fedi = fediLogin(cfg)
	accounts.OIDC, err = oidcLogin(cfg.OIDC)
	if err != nil {
		return err
	}
	// Other Kallisti servers log in with accounts here (it needs the
	// public address: the issuer).
	if public := publicBase(cfg.AllowedOrigins); public != "" {
		accounts.Provider = &auth.Provider{Public: public}
	}
	// Before the built-in server listens: Mumble messages may bring images.
	if err := os.MkdirAll(cfg.UploadDir, 0o700); err != nil {
		return fmt.Errorf("create upload directory: %w", err)
	}
	var named atomic.Pointer[mumbled.Server]
	fileHandler := &files.Handler{
		RandomImageNames: func() bool {
			if srv := named.Load(); srv != nil {
				return srv.RandomImageNames()
			}
			return cfg.UploadRandomImageNames
		},
		Store:                db,
		Dir:                  cfg.UploadDir,
		MaxBytes:             cfg.UploadMaxBytes,
		QuotaBytes:           cfg.UploadQuotaBytes,
		FreeSpace:            files.FreeSpace,
		Now:                  time.Now,
		Redeem:               hub.RedeemUploadToken,
		RedeemEmoji:          hub.RedeemEmojiToken,
		OnEmoji:              hub.EmojiChanged,
		RedeemUserEmoji:      hub.RedeemUserEmojiToken,
		OnUserEmoji:          hub.UserEmojiChanged,
		RedeemSticker:        hub.RedeemStickerToken,
		OnSticker:            hub.StickersChanged,
		RedeemLogo:           hub.RedeemLogoToken,
		RedeemWebhookPicture: hub.RedeemWebhookPictureToken,
		OnWebhookPicture:     hub.WebhookPictureChanged,
		OnLogo:               hub.LogoChanged,
		OnPreview:            hub.UploadPreview,
	}
	// Once: uploads from before sizes were kept.
	if err := db.MeasureUploads(fileHandler.Measure); err != nil {
		return fmt.Errorf("measure uploads: %w", err)
	}
	// ffmpeg's jobs end with the server.
	previewCtx, stopPreviews := context.WithCancel(context.Background())
	defer stopPreviews()
	startPreviews(previewCtx, cfg, fileHandler)
	var linkImages http.Handler = http.NotFoundHandler()
	if !cfg.NoLinkPreviews {
		previews := preview.New()
		hub.Previews, linkImages = previews, previews
	}
	hub.OnUploadDeleted = fileHandler.Remove
	hub.UploadMax = cfg.UploadMaxBytes
	hub.SaveFile = fileHandler.Save
	var builtinServer *builtin
	// The server's name and logo (admins set them; with Murmur:
	// Kallisti's), for the page, the manifest and pushes. Atomic: push
	// workers may ask while the built-in server starts.
	brand := func() site.Brand {
		var out site.Brand
		if srv := named.Load(); srv != nil {
			out.Name = srv.ServerName()
		}
		out.Logo, _ = db.LogoVersion()
		return out
	}
	// Before the built-in server listens, too.
	var pushes http.Handler = http.NotFoundHandler() // not app routes
	if cfg.Builtin != nil && !cfg.Push.Off {
		svc, err := startPush(cfg, db, accounts, hub, brand)
		if err != nil {
			return err
		}
		defer svc.Stop()
		pushes = svc
	}
	dial, upstream := murmurDialer(cfg)
	cleanup := func(time.Time) {}                                               // guest accounts (built-in server)
	var avatars http.Handler = mumbled.NoAvatars                                // Murmur's avatars are not ours to read
	if cfg.ExperimentalPrivateRoomMedia && !cfg.PrivateRoomMediaNoSignedLinks { // the built-in server's (see config)
		key, err := db.Secret("file_links")
		if err != nil {
			return fmt.Errorf("file link key: %w", err)
		}
		links := &filelink.Signer{Key: key, Now: time.Now}
		hub.FileLinks, fileHandler.FileLinks = links, links
	}
	if cfg.Builtin != nil {
		mumble, err := startBuiltin(cfg.Builtin, db, hub, publicBase(cfg.AllowedOrigins), deleteWebAccount(db, accounts.DeleteAccount))
		if err != nil {
			return err
		}
		builtinServer = mumble
		if cfg.ExperimentalPrivateRoomMedia {
			fileHandler.AuthorizeRead = privateRoomMedia(accounts, hub, mumble.srv)
			slog.Warn("experimental private-room media enabled", "signedLinks", !cfg.PrivateRoomMediaNoSignedLinks)
		}
		named.Store(mumble.srv)
		defer mumble.close()
		dial, upstream = mumble.dial, "built-in on "+cfg.Builtin.Listen
		accounts.NameTaken = mumble.nameTaken
		accounts.MumbleLogin = mumble.srv.CheckPassword
		accounts.GuestAccounts = true // the built-in server can remove their registrations
		accounts.VoicePort = cfg.Builtin.PublicPort
		accounts.Captcha = mumble.srv.Captcha
		if accounts.Fedi != nil {
			accounts.Fedi.AllowsHome = mumble.srv.AllowsHome // the admins' lists
			hub.OnHomesChanged = accounts.EndBlockedHomes
		}
		accounts.ServerName = mumble.srv.ServerName
		accounts.EndPasswordLogins = func(acc store.Account) { mumble.srv.EndPasswordLogins(accountCertHash(acc)) }
		accounts.MoveRegistration = moveRegistration
		hub.Agent = agentIdentity(accounts, mumble.srv)
		accounts.SetAvatar = func(acc store.Account, avatar []byte, onlyIfNone bool) {
			if _, err := mumble.srv.SetAccountAvatar(acc.Name, accountCertHash(acc), avatar, onlyIfNone); err != nil {
				slog.Error("set an account's avatar", "account", acc.Name, "err", err)
			}
		}
		accounts.OnPermanent = func(name string) {
			mumble.srv.AccountPermanent(name) // its users may write again
			hub.AccountPermanent(name)
		}
		cleanup = func(now time.Time) {
			cleanGuests(db, now, mumble.srv.Unregister)
			mumble.recordings.Clean()
		}
		if cfg.Builtin.Password == "" { // a private server keeps them private
			avatars, hub.Avatars = mumble.srv.Avatars(), true
		}
	}
	b := bridge.New(bridge.Options{
		Sidecar: hub,
		// Murmur sees all web users at our IP and kicks the older session of
		// a name from the same IP; the built-in server gets the real IPs.
		UniqueGuestNames:  cfg.Builtin == nil,
		AllowedOrigins:    cfg.AllowedOrigins,
		MaxConnections:    cfg.MaxConnections,
		MaxPerIP:          cfg.MaxPerIP,
		TrustForwardedFor: cfg.TrustForwardedFor,
		Dial:              dial,
		Account: func(r *http.Request) (bridge.Account, bool) {
			acc, ok := accounts.AccountFor(r)
			if !ok {
				return bridge.Account{}, false
			}
			db.TouchAccount(acc.ID, time.Now()) // a visit (guest accounts live a day from it)
			cert, err := certs.Load(acc.CertPEM, acc.KeyPEM)
			if err != nil {
				slog.Error("load account certificate", "account", acc.Name, "err", err)
				return bridge.Account{}, false
			}
			return bridge.Account{Name: acc.Name, Cert: &cert, ID: acc.ID, Session: accounts.SessionKey(r)}, true
		},
		IsAccountName: accountExists(db),
		TokenEnded:    accounts.TokenEnded,
	})
	// Ended sessions end their open connections.
	accounts.Revoke = b.Revoke
	go fileHandler.WatchSpace(time.Minute, hub.DiskSpace)

	if cfg.BackupDir != "" {
		go backup.Daily(cfg.DBPath, cfg.BackupDir, cfg.BackupKeep)
	}
	uploads, measureUploads := uploadTotal(db, metricsLn != nil)
	go func() {
		for range time.Tick(time.Minute) {
			fileHandler.DeleteUnused()
			hub.ArchiveIdleThreads()
			hub.EndDuePolls()
			cleanup(time.Now())
			measureUploads()
			if err := accounts.DeleteExpiredSessions(); err != nil {
				slog.Error("delete expired sessions", "err", err)
			}
		}
	}()
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", health(db.DB()))
	mux.Handle("/api/upload", fileHandler)
	mux.HandleFunc("/api/webhooks/", hub.ServeWebhook) // see sidecar/webhookpost.go
	mux.HandleFunc("/api/agent/", hub.ServeAgent)      // see sidecar/agent.go
	mux.HandleFunc("/api/invite/", hub.ServeInvite)    // see sidecar/invites.go
	for _, path := range auth.Paths {
		mux.Handle(path, accounts)
	}
	mux.Handle("/files/", fileHandler)
	mux.Handle("/api/emoji", fileHandler)
	mux.Handle("/api/emoji/", fileHandler)
	mux.Handle("/api/stickers", fileHandler)
	mux.Handle("/api/stickers/", fileHandler)
	mux.Handle("/api/logo", fileHandler)
	mux.Handle("/api/logo/", fileHandler)
	mux.Handle("/api/webhook-picture", fileHandler)
	mux.Handle("/api/webhook-picture/", fileHandler)
	mux.Handle("/api/avatars/", avatars)
	mux.Handle("/api/link-image/", linkImages)
	var models http.Handler = http.NotFoundHandler()
	if len(cfg.TranslationLanguages) > 0 {
		manifest := translation.Bundled().For(cfg.TranslationLanguages)
		if cfg.NoTranslationLLM {
			manifest = manifest.WithoutLLM()
		}
		models = &translation.Handler{Manifest: manifest, Dir: cfg.TranslationDir}
	}
	mux.Handle("/api/translation/", models)
	mux.Handle("/api/push", pushes)
	mux.Handle("/api/push/", pushes)
	if builtinServer != nil {
		mux.Handle("/api/stream", &stream.Handler{
			Hub: builtinServer.streams, Redeem: builtinServer.streamTokens.Redeem,
			AllowedOrigins: cfg.AllowedOrigins, BytesPerSecond: streamBytesPerSecond,
			// Counted apart from the bridge's: a user in voice has one of each.
			Conns: clientip.NewConns(cfg.MaxConnections, cfg.MaxPerIP), TrustForwardedFor: cfg.TrustForwardedFor,
			Limits: func() (int, int, int) {
				q := builtinServer.srv.QualityLimits()
				return q.BytesPerSecond, q.MaxSide, q.MaxFps
			},
		})
		if cfg.Builtin.WHIPPort != 0 {
			// Chat and voice go on without it (a name that did not resolve).
			if wh, err := startWHIP(cfg.Builtin, builtinServer, accounts, fileHandler.Previews); err != nil {
				slog.Error("streams from OBS are off", "err", err)
			} else {
				defer wh.Close()
				wh.Warn = hub.Notice // B-frames: the owner's app says how to turn them off
				mux.Handle(whip.Path, wh)
				mux.Handle(whip.Path+"/", wh)
			}
		}
		mux.Handle("/api/recordings/", &recording.Handler{
			Library: builtinServer.recordings, Redeem: builtinServer.recordingTokens.Redeem, MayDownload: builtinServer.srv.MayRecord,
		})
	}
	defer serveMetrics(metricsLn, metrics.Handler(serverMetrics(cfg, db, accounts, hub, builtinServer, uploads)))()
	// /ws goes to the bridge, everything else to the web app.
	mux.Handle("/", site.New(b, cfg.WebDir, brand))

	ln, err := listen(cfg)
	if err != nil {
		return err
	}
	srv := newWebServer(mux)
	slog.Info("server running", "listen", ln.Addr().String(), "mumble", upstream,
		"db", cfg.DBPath, "text_channels", cfg.TextChannels)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()

	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	slog.Info("shutting down")
	// First stop accepting. Shutdown does not wait for hijacked (WebSocket)
	// connections: the bridge closes and waits for those itself.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	hub.CloseStreams() // the agent API's: open requests, which Shutdown waits for
	err = srv.Shutdown(shutdownCtx)
	b.Close()
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// listen opens the web listener: on every address, or only on LISTEN_ADDR.
func listen(cfg config.Config) (net.Listener, error) {
	addr := net.JoinHostPort(cfg.ListenAddr, strconv.Itoa(cfg.ListenPort))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("cannot listen on %s: %w", addr, err)
	}
	return ln, nil
}

// Push workers, and pushes that may wait for one (more are dropped).
const (
	pushWorkers = 16
	pushQueue   = 1024
)

// startPush turns on Web Push notifications: the hub decides who gets one,
// the service sends them.
func startPush(cfg config.Config, db *store.Store, accounts *auth.Service, hub *sidecar.Hub, brand func() site.Brand) (*push.Service, error) {
	public, private, err := push.Keys(db, cfg.Push.PublicKey, cfg.Push.PrivateKey)
	if err != nil {
		return nil, fmt.Errorf("push keys: %w", err)
	}
	svc := &push.Service{
		Store: db, PublicKey: public, Now: time.Now,
		Brand: func() (string, string) {
			b := brand()
			return b.Name, site.LogoIcon(b.Logo)
		},
		Sender: push.NewWebPush(public, private, cfg.Push.Subject, publicBase(cfg.AllowedOrigins)),
		Account: func(r *http.Request) (store.Account, string, bool) {
			acc, ok := accounts.AccountFor(r)
			return acc, accounts.SessionKey(r), ok
		},
	}
	svc.Start(pushWorkers, pushQueue)
	hub.Push = svc.Notify
	return svc, nil
}

// Stream previews from OBS: as browsers make theirs (stream.previewSize).
const (
	streamPreviewWidth  = 320
	streamPreviewHeight = 1024
)

// Previews: ffmpeg processes at once, and new uploads waiting for one.
const (
	previewWorkers = 2
	previewQueue   = 64
)

// startPreviews makes upload previews if ffmpeg is there (and they are not
// turned off), and those older uploads lack in the background.
func startPreviews(ctx context.Context, cfg config.Config, h *files.Handler) {
	if cfg.NoMediaPreviews {
		slog.Info("media previews off (MEDIA_PREVIEWS=0)")
		return
	}
	tool, err := thumbs.Find(cfg.FFmpegPath)
	if err != nil {
		log := slog.Info
		if cfg.FFmpegPath != "" { // asked for
			log = slog.Warn
		}
		log("media previews off: no usable ffmpeg", "err", err)
		return
	}
	slog.Info("media previews on", "ffmpeg", tool.Command[len(tool.Command)-1], "format", tool.Format.Type, "gif_videos", tool.Video)
	h.Previews = thumbs.New(ctx, tool, previewWorkers, previewQueue)
	go h.MakeMissingPreviews(ctx)
}

// murmurDialer connects web clients to Murmur. Accounts connect with their
// own client certificate, so Murmur can register them; guests without one.
func murmurDialer(cfg config.Config) (func(context.Context, bridge.Upstream) (net.Conn, error), string) {
	upstream := net.JoinHostPort(cfg.MumbleHost, strconv.Itoa(cfg.MumblePort))
	tlsConfig := &tls.Config{InsecureSkipVerify: !cfg.RejectUnauthorized}
	// SNI does not allow IP addresses.
	if net.ParseIP(cfg.MumbleHost) == nil {
		tlsConfig.ServerName = cfg.MumbleHost
	}
	return func(ctx context.Context, up bridge.Upstream) (net.Conn, error) {
		conf := tlsConfig.Clone()
		if up.Cert != nil {
			conf.Certificates = []tls.Certificate{*up.Cert}
		}
		d := &tls.Dialer{NetDialer: &net.Dialer{Timeout: 10 * time.Second}, Config: conf}
		return d.DialContext(ctx, "tcp", upstream)
	}, upstream
}

// publicBase is the server's public address (for upload links that Mumble
// clients get): the first allowed origin, unless that is "*".
func publicBase(origins []string) string {
	for _, o := range origins {
		if o != "*" {
			return o
		}
	}
	return ""
}

// fediLogin: logins with fediverse accounts, unless turned off or without
// a public address (instances send the browser back to it).
func fediLogin(cfg config.Config) *auth.FediLogin {
	public := publicBase(cfg.AllowedOrigins)
	if cfg.NoFediLogin || public == "" {
		return nil
	}
	name := "Kallisti"
	if cfg.Builtin != nil {
		name = cfg.Builtin.ServerName
	}
	var allow func(netip.AddrPort) bool // public addresses, HTTPS
	if cfg.FediInsecureDev {
		slog.Warn("FEDI_INSECURE_DEV_INSTANCES is 1: fediverse logins may reach local addresses (development only)")
		allow = func(netip.AddrPort) bool { return true }
	}
	return &auth.FediLogin{Client: fedi.NewClient(allow, nil, cfg.FediInsecureDev), Public: public, AppName: name, Dev: cfg.FediInsecureDev}
}

// startWHIP takes streams from OBS on the UDP port (WHIP_UDP_PORT), with
// the accounts' stream keys.
func startWHIP(cfg *config.Builtin, b *builtin, accounts *auth.Service, previews *thumbs.Maker) (*whip.Handler, error) {
	settings, udp, err := whip.Listen(cfg.WHIPPort, cfg.WHIPPublicIP)
	if err != nil {
		return nil, err
	}
	h := &whip.Handler{
		Settings: settings, Hub: b.streams, BytesPerSecond: streamBytesPerSecond, MaxSessions: whipMaxSessions,
		Limits: func() (int, int, int) {
			q := b.srv.QualityLimits()
			return q.BytesPerSecond, q.MaxSide, q.MaxFps
		},
		Account: func(key string) (string, bool) {
			acc, ok := accounts.StreamKeyAccount(key)
			return acc.Name, ok
		},
		Session: b.sessionOf,
		Closer:  udp,
	}
	if previews != nil { // with ffmpeg, as upload previews
		h.Preview = func(ctx context.Context, keyframe []byte) ([]byte, error) {
			return previews.Still(ctx, keyframe, streamPreviewWidth, streamPreviewHeight)
		}
	}
	accounts.StreamKeys, accounts.StreamKeyChanged = true, h.EndAccount
	slog.Info("streams from OBS (WHIP)", "udp_port", cfg.WHIPPort, "public_ip", cfg.WHIPPublicIP)
	return h, nil
}
