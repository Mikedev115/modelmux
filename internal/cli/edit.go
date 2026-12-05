package cli

import (
	"github.com/Mikedev115/modelmux/internal/config"
)

// editConfig applies one change to the configuration file: change, Normalize,
// Save. It is the sequence the page's save runs, minus the live swap — that one
// belongs to backends, which a running hub can rebuild; keys and routes are
// read when the hub starts.
func editConfig(path string, mutate func(*config.Config) error) (*config.Config, error) {
	cfg, err := loadConfig(path)
	if err != nil {
		return nil, err
	}
	if err := mutate(cfg); err != nil {
		return nil, editFailure(err)
	}
	if err := cfg.Normalize(); err != nil {
		return nil, failure{code: "invalid_config", msg: err.Error(), exit: exitConfig}
	}
	if err := config.Save(path, cfg); err != nil {
		return nil, failure{code: "write_failed", msg: err.Error(), exit: exitFailed}
	}
	return cfg, nil
}

// hubRunning reports whether a hub answers where this configuration says it
// listens. A change written while it runs takes effect at its next start, and
// the answer says so instead of leaving the caller to discover it.
func hubRunning(cfg *config.Config) bool {
	base, err := hubBase("", cfg)
	if err != nil {
		return false
	}
	return newHubClient(base, "").alive()
}
