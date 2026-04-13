package config

import (
	"fmt"
	"os"
	osuser "os/user"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Profile holds per-profile overrides.
type Profile struct {
	HostsFile string `yaml:"hosts_file"`
	Broadcast string `yaml:"broadcast"`
}

// UIConfig holds TUI display preferences.
type UIConfig struct {
	Layout string `yaml:"layout"`
	Theme  string `yaml:"theme"`
}

// Config is the top-level config structure.
type Config struct {
	DefaultUser           string             `yaml:"default_user"`
	DefaultPort           int                `yaml:"default_port"`
	IdentityFile          string             `yaml:"identity_file"`
	KnownHostsFile        string             `yaml:"known_hosts_file"`
	StrictHostKeyChecking bool               `yaml:"strict_host_key_checking"`
	LogDir                string             `yaml:"log_dir"`
	LogFormat             string             `yaml:"log_format"`
	ActiveProfile         string             `yaml:"active_profile,omitempty"`
	UI                    UIConfig           `yaml:"ui"`
	Profiles              map[string]Profile `yaml:"profiles,omitempty"`
}

// Host represents a single server entry.
type Host struct {
	Name   string   `yaml:"name"`
	Addr   string   `yaml:"addr"`
	User   string   `yaml:"user"`
	Port   int      `yaml:"port"`
	Groups []string `yaml:"groups,omitempty"`
}

// HostsFile is the top-level structure of a hosts YAML file.
type HostsFile struct {
	Hosts []Host `yaml:"hosts"`
}

// DefaultConfig returns a Config populated with sensible defaults.
func DefaultConfig() *Config {
	home, _ := os.UserHomeDir()
	currentUser := ""
	if u, err := osuser.Current(); err == nil {
		currentUser = u.Username
	}
	if currentUser == "" {
		currentUser = os.Getenv("USER")
	}
	if currentUser == "" {
		currentUser = "root"
	}
	return &Config{DefaultUser: currentUser,
		DefaultPort:           22,
		IdentityFile:          filepath.Join(home, ".ssh", "id_ed25519"),
		KnownHostsFile:        filepath.Join(home, ".ssh", "known_hosts"),
		StrictHostKeyChecking: true,
		LogDir:                filepath.Join(home, ".local", "share", "koti", "logs"),
		LogFormat:             "jsonl",
		UI: UIConfig{
			Layout: "auto",
			Theme:  "slate",
		},
		Profiles: map[string]Profile{},
	}
}

func configPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "koti", "config.yaml")
}

// Load reads the config file, falling back to defaults if not found.
func Load() (*Config, error) {
	cfg := DefaultConfig()
	path := configPath()
	data, err := os.ReadFile(path) // #nosec G304 — fixed user config path
	if os.IsNotExist(err) {
		return cfg, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	return cfg, nil
}

// Format returns the config as a YAML string.
func (c *Config) Format() (string, error) {
	b, err := yaml.Marshal(c)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// WriteDefault creates a default config file, returning an error if one already exists.
func WriteDefault() error {
	path := configPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("config already exists at %s", path)
	}
	cfg := DefaultConfig()
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

// Set updates a single key in the persisted config.
func Set(key, value string) error {
	cfg, err := Load()
	if err != nil {
		return err
	}
	switch key {
	case "default_user":
		cfg.DefaultUser = value
	case "identity_file", "ssh.identity":
		cfg.IdentityFile = value
	case "log_dir":
		cfg.LogDir = value
	case "log_format":
		cfg.LogFormat = value
	case "active_profile":
		cfg.ActiveProfile = value
	case "ui.layout":
		cfg.UI.Layout = value
	case "ui.theme":
		cfg.UI.Theme = value
	default:
		return fmt.Errorf("unknown config key: %s", key)
	}
	path := configPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

// ResolveHosts builds a Host slice from a hosts file, raw host strings, and group filters.
func ResolveHosts(cfg *Config, hostsFile string, rawHosts []string, groups []string) ([]Host, error) {
	var result []Host

	if hostsFile != "" {
		hosts, err := loadHostsFile(hostsFile)
		if err != nil {
			return nil, err
		}
		if len(groups) > 0 {
			groupSet := make(map[string]bool, len(groups))
			for _, g := range groups {
				groupSet[g] = true
			}
			for _, h := range hosts {
				for _, g := range h.Groups {
					if groupSet[g] {
						result = append(result, h)
						break
					}
				}
			}
		} else {
			result = append(result, hosts...)
		}
	}

	for _, raw := range rawHosts {
		h, err := parseRawHost(raw, cfg)
		if err != nil {
			return nil, err
		}
		result = append(result, h)
	}

	return result, nil
}

func loadHostsFile(path string) ([]Host, error) {
	data, err := os.ReadFile(path) // #nosec G304 — user-supplied path is intentional
	if err != nil {
		return nil, fmt.Errorf("read hosts file: %w", err)
	}
	var hf HostsFile
	if err := yaml.Unmarshal(data, &hf); err != nil {
		return nil, fmt.Errorf("parse hosts file: %w", err)
	}
	return hf.Hosts, nil
}

// parseRawHost parses [user@]host strings.
func parseRawHost(raw string, cfg *Config) (Host, error) {
	username := cfg.DefaultUser
	if username == "" {
		if u, err := osuser.Current(); err == nil {
			username = u.Username
		}
	}
	if username == "" {
		username = os.Getenv("USER")
	}
	if username == "" {
		username = "root"
	}

	addr := raw
	if strings.Contains(raw, "@") {
		parts := strings.SplitN(raw, "@", 2)
		username = parts[0]
		addr = parts[1]
	}
	port := cfg.DefaultPort
	if port == 0 {
		port = 22
	}
	return Host{
		Name: addr,
		Addr: addr,
		User: username,
		Port: port,
	}, nil
}
