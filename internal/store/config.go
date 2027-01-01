package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"synack/internal/platform"
)

const CurrentConfigSchemaVersion = 1

// ConflictPolicy controls behavior when a destination file already exists (Section 4 & 18).
type ConflictPolicy string

const (
	ConflictRename    ConflictPolicy = "rename"    // Default: 文件名 (1).txt
	ConflictOverwrite ConflictPolicy = "overwrite" // Optional user setting
)

// Config stores persistent user settings per Section 12 and Section 18 of 企划.md.
// Note: Private keys are NEVER stored here (see internal/platform KeyStore).
type Config struct {
	SchemaVersion     int            `json:"schema_version"`
	DeviceName        string         `json:"device_name"`
	SaveDir           string         `json:"save_dir"`
	Concurrency       int            `json:"concurrency"`        // 2-8, default 4
	ConflictPolicy    ConflictPolicy `json:"conflict_policy"`    // default "rename"
	EncryptFilename   bool           `json:"encrypt_filename"`   // default true
	BrowserReceive    bool           `json:"browser_receive"`    // default true
	Discoverable      bool           `json:"discoverable"`       // MUST default false (Section 5/14)
	LogLevel          string         `json:"log_level"`          // default "detailed"
	SanitizeLogs      bool           `json:"sanitize_logs"`      // default false
	Language          string         `json:"language"`           // "zh" or "en"
	AutoCheckUpdate   bool           `json:"auto_check_update"`  // default true: auto check GitHub Releases for clean updates
	ListenPort        int            `json:"listen_port"`        // 0 = auto dynamic (49152-65535); 1-65535 = fixed port
	EnableRendezvous  bool           `json:"enable_rendezvous"`  // default true: on-demand E2EE signaling for IPv6 firewall hole punching
	GroupAllowRelay   *bool          `json:"group_allow_relay,omitempty"` // desktop default true; Android default false to protect battery/5G data
	RendezvousServers []string       `json:"rendezvous_servers,omitempty"`
	STUNServers       []string       `json:"stun_servers,omitempty"`
}

// IsGroupRelayAllowed returns whether this device prefers acting as a Hub/relay
// in multi-device groups (defaults to true on desktop, false on Android).
func (c Config) IsGroupRelayAllowed() bool {
	if c.GroupAllowRelay != nil {
		return *c.GroupAllowRelay
	}
	return runtime.GOOS != "android"
}

// DefaultConfig returns conservative defaults per Section 18.
func DefaultConfig() Config {
	allowRelay := runtime.GOOS != "android"
	return Config{
		SchemaVersion:    CurrentConfigSchemaVersion,
		DeviceName:       platform.DefaultDeviceName(),
		SaveDir:          platform.DefaultDownloadDir(),
		Concurrency:      4,
		ConflictPolicy:   ConflictRename,
		EncryptFilename:  true,
		BrowserReceive:   true,
		Discoverable:     false, // Hard rule: OFF by default!
		LogLevel:         "detailed",
		SanitizeLogs:     false,
		Language:         "zh",
		AutoCheckUpdate:  true,
		ListenPort:       0,
		EnableRendezvous: true,
		GroupAllowRelay:  &allowRelay,
	}
}

// ConfigStore manages loading and atomic saving of config.json with schema backup (Section 13).
type ConfigStore struct {
	path string
}

// NewConfigStore creates a ConfigStore rooted at configDir.
func NewConfigStore(configDir string) *ConfigStore {
	return &ConfigStore{path: filepath.Join(configDir, "config.json")}
}

// Load reads config.json, creating defaults if missing. Unknown fields are ignored
// for forward compatibility; older schemas are backed up before migration.
func (s *ConfigStore) Load() (Config, error) {
	def := DefaultConfig()
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if saveErr := s.Save(def); saveErr != nil {
				return def, saveErr
			}
			return def, nil
		}
		return def, err
	}

	cfg := def
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return def, fmt.Errorf("parse config.json: %w", err)
	}

	// Clamp concurrency to [2, 8] per Section 4 & 8.
	if cfg.Concurrency < 2 {
		cfg.Concurrency = 2
	} else if cfg.Concurrency > 8 {
		cfg.Concurrency = 8
	}
	if cfg.SaveDir == "" {
		cfg.SaveDir = def.SaveDir
	}
	if cfg.DeviceName == "" {
		cfg.DeviceName = def.DeviceName
	}
	if cfg.ConflictPolicy != ConflictRename && cfg.ConflictPolicy != ConflictOverwrite {
		cfg.ConflictPolicy = ConflictRename
	}
	if cfg.ListenPort < 0 || cfg.ListenPort > 65535 {
		cfg.ListenPort = 0
	}

	// Cross-version migration with backup (Section 13).
	if cfg.SchemaVersion < CurrentConfigSchemaVersion {
		backup := fmt.Sprintf("%s.v%d.%s.bak", s.path, cfg.SchemaVersion, time.Now().Format("20060102-150405"))
		_ = os.WriteFile(backup, raw, 0o600)
		cfg.SchemaVersion = CurrentConfigSchemaVersion
		_ = s.Save(cfg)
	}
	return cfg, nil
}

// Save writes config.json atomically with 0600 permissions.
func (s *ConfigStore) Save(cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	if cfg.SchemaVersion == 0 {
		cfg.SchemaVersion = CurrentConfigSchemaVersion
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
