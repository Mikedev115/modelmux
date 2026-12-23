package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
	"github.com/Mikedev115/modelmux/internal/hub"
	"github.com/Mikedev115/modelmux/internal/server"
)

// runServe is the hub itself, and it is what a bare "modelmux" runs: every
// earlier version was started that way, so the flags keep their meaning. A
// stray positional argument is refused loudly instead of being ignored:
// "modelmux -config x backends list" is a command line that would otherwise
// start a hub and look like a successful edit.
func runServe(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("modelmux", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", defaultConfigPath(), "path to hub.json")
	addr := fs.String("addr", "", "listen address; overrides bind in the config")
	showVer := fs.Bool("version", false, "print the version and exit")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: modelmux [serve] [-config hub.json] [-addr host:port]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if *showVer {
		fmt.Fprintln(stdout, "modelmux", Version)
		return exitOK
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "modelmux: %q is an argument, not a serve flag; a command goes first: modelmux backends list -config %s\n", fs.Arg(0), *configPath)
		return exitUsage
	}
	if err := serve(*configPath, *addr); err != nil {
		fmt.Fprintln(stderr, "modelmux:", err)
		return exitFailed
	}
	return exitOK
}

// serve runs the hub until a signal stops it or the listener fails.
func serve(configPath, addr string) error {
	// Before anything can log: from here on the ring behind /hub/v1/logs holds
	// the tail, and the handler the process already had keeps writing where it
	// did.
	server.CaptureLogs()
	// Once, before any llama-server exists: every process this hub starts
	// belongs to the job from then on. A runner already inside a job that
	// forbids nesting refuses it, and that is a warning, not a reason to
	// refuse to serve.
	if err := backend.SetupTreeCleanup(); err != nil {
		slog.Warn("process tree cleanup is unavailable; a hub that crashes may leave llama-server processes running", "err", err)
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	// listen is where this process binds. -addr overrides the configured bind
	// for this run only: a save from the page writes the configuration, and a
	// flag on the command line is not part of it.
	listen := cfg.Bind
	configured := cfg.Bind
	if addr != "" {
		if _, _, err := net.SplitHostPort(addr); err != nil {
			return fmt.Errorf("addr %q: %w", addr, err)
		}
		if cfg.AuthMode == config.AuthModeNone && !config.IsLoopback(addr) {
			// The rule Normalize holds bind to; the flag must not be the way
			// around it.
			return fmt.Errorf("addr %q is not loopback and auth_mode is \"none\": refusing to serve the network without a key; set auth_mode to \"api_key\"", addr)
		}
		listen = addr
		cfg.Bind = addr
	}
	for _, w := range cfg.Warnings() {
		slog.Warn(w)
	}
	token, err := cfg.Token(os.Getenv)
	if err != nil {
		return err
	}
	cfg.Bind = configured

	backends, err := hub.Build(cfg)
	if err != nil {
		return err
	}

	// Models is the model: grants Normalize compiled from each key's scope;
	// compiling them per request would parse a pattern on every call.
	keys := make([]server.Key, 0, len(cfg.Keys))
	for _, k := range cfg.Keys {
		var tok string
		if k.TokenEnv != "" {
			tok = os.Getenv(k.TokenEnv)
			if tok == "" && k.TokenHash == "" {
				return fmt.Errorf("key %q: %s is empty", k.Name, k.TokenEnv)
			}
		}
		keys = append(keys, server.Key{
			Name:          k.Name,
			Token:         tok,
			TokenHash:     k.TokenHash,
			Revoked:       k.Revoked,
			Scope:         k.Scope,
			ModelGlobs:    k.Models(),
			RPM:           k.RPM,
			DailyRequests: k.DailyRequests,
			Admin:         slices.Contains(k.Scope, "admin"),
		})
	}

	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", listen, err)
	}
	srv := server.New(backends, token, Version)
	srv.SetListen(ln.Addr().String())
	srv.SetRoutes(cfg.Routes)
	srv.SetKeys(keys)
	srv.SetConfig(configPath, cfg)
	slog.Info("modelmux listening",
		"addr", ln.Addr().String(),
		"auth", token != "",
		"backends", len(backends),
		"version", Version,
	)

	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	serveErr := make(chan error, 1)
	if cfg.TLSCert != "" {
		slog.Info("tls enabled")
		go func() { serveErr <- httpSrv.ServeTLS(ln, cfg.TLSCert, cfg.TLSKey) }()
	} else {
		go func() { serveErr <- httpSrv.Serve(ln) }()
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	select {
	case got := <-sig:
		slog.Info("stopping", "signal", got.String())
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
	for _, b := range backends {
		_ = b.Close()
	}
	return nil
}
