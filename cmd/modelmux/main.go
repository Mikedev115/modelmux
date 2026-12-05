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
	"syscall"
	"time"

	"github.com/Mikedev115/modelmux/internal/backend"
	"github.com/Mikedev115/modelmux/internal/config"
	"github.com/Mikedev115/modelmux/internal/server"
)

const version = "0.1.0"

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
	if *addr != "" {
		if _, _, err := net.SplitHostPort(*addr); err != nil {
			return fmt.Errorf("addr %q: %w", *addr, err)
		}
		cfg.Bind = *addr
	}
	token, err := cfg.Token(os.Getenv)
	if err != nil {
		return err
	}

	backends, err := buildBackends(cfg)
	if err != nil {
		return err
	}

	ln, err := net.Listen("tcp", cfg.Bind)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.Bind, err)
	}
	srv := server.New(backends, token, version)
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
	go func() { serveErr <- httpSrv.Serve(ln) }()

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

// buildBackends turns the configuration into backends. A llama.cpp model
// whose file is not there is dropped with a warning instead of listed: a
// phantom entry would show up in every client's model picker.
func buildBackends(cfg *config.Config) ([]backend.Backend, error) {
	var out []backend.Backend
	for _, o := range cfg.Ollama {
		out = append(out, backend.NewOllama(o.Name, o.BaseURL))
	}
	for _, l := range cfg.LlamaCPP {
		models := make([]config.LlamaModel, 0, len(l.Models))
		for _, m := range l.Models {
			if _, err := os.Stat(m.Path); err != nil {
				slog.Warn("model file missing, skipped", "backend", l.Name, "model", m.ID, "path", m.Path)
				continue
			}
			models = append(models, m)
		}
		if len(models) == 0 {
			slog.Warn("llamacpp backend skipped: no model file found", "backend", l.Name)
			continue
		}
		out = append(out, backend.NewLlamaCPP(l.Name, l.Binary, l.Idle(), l.Start(), models))
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no backend is usable: check the model paths in %s", "hub.json")
	}
	return out, nil
}
