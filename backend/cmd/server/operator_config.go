package main

import (
	"log/slog"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// loadOperatorConfig loads the operator configuration at path (EIGENPOST_CONFIG;
// empty = the open configuration) and logs each start-up warning: open
// sign-in and every limit that is off.
func loadOperatorConfig(logger *slog.Logger, path string) (*config.Config, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	for _, w := range cfg.Warnings() {
		logger.Warn("operator configuration: "+w, "path", path)
	}
	return cfg, nil
}
