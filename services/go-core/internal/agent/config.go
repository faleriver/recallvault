// Package agent implements RecallVault's pure-Go (CGO_ENABLED=0) local screenshot watcher daemon.
package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Config configures the recall-agent daemon.
type Config struct {
	ServerURL    string        `json:"server_url"`
	PAT          string        `json:"pat"`
	WatchDir     string        `json:"watch_dir"`
	StateFile    string        `json:"state_file,omitempty"`
	ScanExisting bool          `json:"scan_existing,omitempty"`
	Workers      int           `json:"workers,omitempty"`
	Debounce     time.Duration `json:"-"`
	StabilityGap time.Duration `json:"-"`
}

// DefaultConfigPath returns ~/.config/recall-agent/config.json.
func DefaultConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "recall-agent.json"
	}
	return filepath.Join(home, ".config", "recall-agent", "config.json")
}

// DefaultStatePath returns ~/.config/recall-agent/state.json.
func DefaultStatePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "recall-agent-state.json"
	}
	return filepath.Join(home, ".config", "recall-agent", "state.json")
}

// LoadConfig loads configuration from optional 0600 JSON file, then applies RECALL_* env vars.
func LoadConfig(configPath string) (Config, error) {
	cfg := Config{
		ServerURL:    "http://localhost:8080",
		StateFile:    DefaultStatePath(),
		Workers:      3,
		Debounce:     500 * time.Millisecond,
		StabilityGap: 120 * time.Millisecond,
	}

	if configPath != "" {
		info, err := os.Stat(configPath)
		if err == nil {
			if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
				return Config{}, fmt.Errorf(
					"config file %s has overly permissive mode %04o; run `chmod 600 %s` to protect your rv_pat_ token",
					configPath, info.Mode().Perm(), configPath,
				)
			}
			raw, readErr := os.ReadFile(configPath)
			if readErr != nil {
				return Config{}, fmt.Errorf("read config %s: %w", configPath, readErr)
			}
			if unmarshalErr := json.Unmarshal(raw, &cfg); unmarshalErr != nil {
				return Config{}, fmt.Errorf("parse config %s: %w", configPath, unmarshalErr)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return Config{}, fmt.Errorf("stat config %s: %w", configPath, err)
		}
	}

	if v := strings.TrimSpace(os.Getenv("RECALL_SERVER_URL")); v != "" {
		cfg.ServerURL = v
	}
	if v := strings.TrimSpace(os.Getenv("RECALL_PAT")); v != "" {
		cfg.PAT = v
	}
	if v := strings.TrimSpace(os.Getenv("RECALL_WATCH_DIR")); v != "" {
		cfg.WatchDir = v
	}
	if v := strings.TrimSpace(os.Getenv("RECALL_STATE_FILE")); v != "" {
		cfg.StateFile = v
	}
	if cfg.Workers < 1 {
		cfg.Workers = 3
	}
	if cfg.Debounce <= 0 {
		cfg.Debounce = 500 * time.Millisecond
	}
	if cfg.StabilityGap <= 0 {
		cfg.StabilityGap = 120 * time.Millisecond
	}
	cfg.ServerURL = strings.TrimRight(strings.TrimSpace(cfg.ServerURL), "/")
	return cfg, nil
}

// SaveConfigFile writes cfg to disk strictly with 0600 permissions inside a 0700 parent dir.
func SaveConfigFile(path string, cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	raw = append(raw, '\n')
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return fmt.Errorf("write config %s: %w", path, err)
	}
	return nil
}

// Validate checks required fields before launching the watcher loop.
func (c Config) Validate() error {
	if strings.TrimSpace(c.ServerURL) == "" {
		return errors.New("server URL is required (RECALL_SERVER_URL or --endpoint)")
	}
	if strings.TrimSpace(c.PAT) == "" {
		return errors.New("personal access token is required (RECALL_PAT or 0600 config.json)")
	}
	if strings.TrimSpace(c.WatchDir) == "" {
		return errors.New("watch directory is required (RECALL_WATCH_DIR or --watch-dir)")
	}
	info, err := os.Stat(c.WatchDir)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("watch directory %q does not exist or is not a directory", c.WatchDir)
	}
	return nil
}
