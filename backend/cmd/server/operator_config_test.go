package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadOperatorConfig(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	tests := []struct {
		name     string
		path     string
		wantErr  bool
		warnings []string
	}{
		{"no file is open and warned", "", false, []string{"sign-in is open"}},
		// Only that the dev Stalwart is reached over plain HTTP, inside Docker.
		{"dev file warns only about its local mail server", filepath.Join("..", "..", "eigenpost.dev.yaml"), false, []string{"manage.url is not https"}},
		{"local file warns the same", filepath.Join("..", "..", "eigenpost.local.yaml"), false, []string{"manage.url is not https"}},
		{"disabled limit warned", write("limits.yaml", "signin: {allow: [example.com]}\nlimits: {twoFactor: {attempts: 0}}\n"), false, []string{"limits.twoFactor is off"}},
		{"invalid file fails", write("bad.yaml", "signin: {allow: [\"@example.com\"]}\n"), true, nil},
		{"missing file fails", filepath.Join(dir, "missing.yaml"), true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&buf, nil))
			cfg, err := loadOperatorConfig(logger, tt.path)
			if tt.wantErr {
				if err == nil || cfg != nil {
					t.Fatalf("loadOperatorConfig = %v, %v; want an error", cfg, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("loadOperatorConfig: %v", err)
			}
			logs := buf.String()
			if got := strings.Count(logs, "level=WARN"); got != len(tt.warnings) {
				t.Errorf("%d warnings logged, want %d:\n%s", got, len(tt.warnings), logs)
			}
			for _, w := range tt.warnings {
				if !strings.Contains(logs, w) {
					t.Errorf("logs missing %q:\n%s", w, logs)
				}
			}
		})
	}
}
