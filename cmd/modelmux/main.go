// Command modelmux is a hub: one OpenAI-shaped endpoint in front of the model
// servers on this machine.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"github.com/Mikedev115/modelmux/internal/config"
	"github.com/Mikedev115/modelmux/internal/hub"
	"github.com/Mikedev115/modelmux/internal/server"
)

const version = "0.2.0"

func main() {
	if err := run(); err != nil {
		slog.Error("modelmux stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		configPath = flag.String("config", "hub.json", "path to hub.json")
		addr       = flag.String("addr", "", "listen address; overrides bind in the config")
		showVer    = flag.Bool("version", false, "print the version and exit")
	)
	flag.Parse()
	if *showVer {
		fmt.Println("modelmux", version)
		return nil
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	// listen is where this process binds. -addr overrides the configured bind
	// for this run only: a save from the page writes the configuration, and a
	// flag on the command line is not part of it.
	listen := cfg.Bind
	configured := cfg.Bind
	if *addr != "" {
		if _, _, err := net.SplitHostPort(*addr); err != nil {
			return fmt.Errorf("addr %q: %w", *addr, err)
		}
		listen = *addr
		cfg.Bind = *addr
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

	keys := make([]server.Key, 0, len(cfg.Keys))
	for _, k := range cfg.Keys {
		tok := os.Getenv(k.TokenEnv)
		if tok == "" {
			return fmt.Errorf("key %q: %s is empty", k.Name, k.TokenEnv)
		}
		keys = append(keys, server.Key{
			Name:          k.Name,
			Token:         tok,
			Scope:         k.Scope,
			RPM:           k.RPM,
			DailyRequests: k.DailyRequests,
			Admin:         slices.Contains(k.Scope, "admin"),
		})
	}

	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return fmt.Errorf("listen %s: %w", listen, err)
	}
	srv := server.New(backends, token, version)
	srv.SetRoutes(cfg.Routes)
	srv.SetKeys(keys)
	srv.SetConfig(*configPath, cfg)
	slog.Info("modelmux listening",
		"addr", ln.Addr().String(),
		"auth", token != "",
		"backends", len(backends),
		"version", version,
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
