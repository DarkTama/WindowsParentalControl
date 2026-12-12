package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/crypto/acme/autocert"

	"github.com/darktama/parentalcontrol/server/internal/app"
	"github.com/darktama/parentalcontrol/server/internal/auth"
	"github.com/darktama/parentalcontrol/server/internal/chat"
	"github.com/darktama/parentalcontrol/server/internal/config"
	"github.com/darktama/parentalcontrol/server/internal/devices"
	"github.com/darktama/parentalcontrol/server/internal/family"
	"github.com/darktama/parentalcontrol/server/internal/store"
	"github.com/darktama/parentalcontrol/server/internal/tunnel"
)

func newLogger(level string, w *os.File) *slog.Logger {
	var lv slog.Level
	if err := lv.UnmarshalText([]byte(level)); err != nil {
		lv = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: lv}))
}

// buildHandler wires the packages. They import app, so app cannot import them;
// this is the one place that knows all of them. Register order matters:
// tunnel first, because auth and devices read d.Tunnel.
func buildHandler(d app.Deps) http.Handler {
	h, _ := buildApp(d)
	return h
}

func buildApp(d app.Deps) (http.Handler, *chat.Core) {
	mux := http.NewServeMux()
	d.Tunnel = tunnel.Register(mux, d)
	auth.Register(mux, d)
	devices.Register(mux, d)
	// The chat core and the family adapter come after devices: the adapter
	// builds identity from auth and devices. Authenticate is a stub that
	// recognises nobody until Task 4 wires it.
	core := chat.Register(mux, &chat.Env{
		DB: d.DB, Log: d.Log, Now: d.Now, Location: d.Cfg.Location,
		Authenticate: func(*http.Request) (chat.Principal, bool) { return chat.Principal{}, false },
	})
	family.Register(mux, d, core)
	if _, err := startPush(core, d); err != nil && d.Log != nil {
		d.Log.Error("web push disabled", "err", err)
	}
	return app.Handler(d, mux), core
}

func serve(getenv func(string) string, stderr *os.File) int {
	cfg, err := config.FromEnv(getenv)
	if err != nil {
		fmt.Fprintln(stderr, "pcserver:", err)
		return 2
	}
	log := newLogger(cfg.LogLevel, stderr)
	db, err := store.Open(cfg.DataDir)
	if err != nil {
		log.Error("open database", "err", err)
		return 1
	}
	defer db.Close()

	keep, err := backupKeep(getenv)
	if err != nil {
		fmt.Fprintln(stderr, "pcserver:", err)
		return 2
	}
	if _, err := chat.ParseRetentionTime(getenv); err != nil {
		fmt.Fprintln(stderr, "pcserver:", err)
		return 2
	}
	startDailyBackup(db, backupDir(cfg.DataDir), keep, log, time.Now)

	d := app.Deps{Cfg: cfg, DB: db, Log: log, Limits: app.DefaultLimits(), Now: time.Now}
	handler, core := buildApp(d)
	stopRetention, err := chat.StartRetention(core, getenv)
	if err != nil {
		fmt.Fprintln(stderr, "pcserver:", err)
		return 2
	}
	defer stopRetention()
	sweepCtx, sweepCancel := context.WithCancel(context.Background())
	defer sweepCancel()
	if devices.Default != nil {
		devices.Default.StartSweeper(sweepCtx)
	}
	if cfg.TLSMode == "proxy" {
		trusted, err := parseTrustedProxies(getenv("PCS_TRUSTED_PROXIES"))
		if err != nil {
			fmt.Fprintln(stderr, "pcserver:", err)
			return 2
		}
		handler = trustProxy(handler, trusted)
	}

	srv := &http.Server{Addr: cfg.HTTPSAddr, Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	var httpSrv *http.Server
	var listen func() error

	switch cfg.TLSMode {
	case "autocert":
		m := &autocert.Manager{
			Prompt: autocert.AcceptTOS, HostPolicy: autocert.HostWhitelist(cfg.Domain),
			Cache: autocert.DirCache(filepath.Join(cfg.DataDir, "certs")),
		}
		srv.TLSConfig = m.TLSConfig()
		httpSrv = &http.Server{Addr: cfg.HTTPAddr, Handler: m.HTTPHandler(redirectToOrigin(cfg.Origin)), ReadHeaderTimeout: 10 * time.Second}
		listen = func() error { return srv.ListenAndServeTLS("", "") }
	case "files":
		listen = func() error { return srv.ListenAndServeTLS(cfg.CertFile, cfg.KeyFile) }
	case "proxy":
		listen = srv.ListenAndServe
	case "dev":
		cert, err := selfSigned(cfg.Domain)
		if err != nil {
			log.Error("self-signed certificate", "err", err)
			return 1
		}
		srv.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
		listen = func() error { return srv.ListenAndServeTLS("", "") }
	}

	errc := make(chan error, 2)
	go func() { errc <- listen() }()
	if httpSrv != nil {
		go func() { errc <- httpSrv.ListenAndServe() }()
	}
	log.Info("pcserver started", "version", version, "tls", cfg.TLSMode, "addr", cfg.HTTPSAddr)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, os.Interrupt)
	select {
	case s := <-sig:
		log.Info("shutting down", "signal", s.String())
	case err := <-errc:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("server stopped", "err", err)
			return 1
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srv.Shutdown(ctx)
	if httpSrv != nil {
		httpSrv.Shutdown(ctx)
	}
	return 0
}

func redirectToOrigin(origin string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, origin+r.URL.RequestURI(), http.StatusMovedPermanently)
	})
}

// selfSigned makes an in-memory certificate for dev mode (never written to disk).
func selfSigned(host string) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: host},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(365 * 24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames: []string{host, "localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}
