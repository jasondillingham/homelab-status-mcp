package config

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

type Host struct {
	Address         string   `yaml:"address"`
	Port            int      `yaml:"port,omitempty"`
	User            string   `yaml:"user"`
	SSHKey          string   `yaml:"ssh_key"`
	AllowedCommands []string `yaml:"allowed_commands"`
}

type Config struct {
	Hosts        map[string]*Host `yaml:"hosts"`
	AuditLogPath string           `yaml:"audit_log_path,omitempty"`
	// AuditLogMaxSizeMB controls when the audit log rotates. When the file
	// exceeds this many MB, it's renamed to audit.log.1 and a fresh file
	// opens. Defaults to 10 MB if unset.
	AuditLogMaxSizeMB int64 `yaml:"audit_log_max_size_mb,omitempty"`
	// AuditLogMaxFiles caps how many rotated copies are kept (audit.log.1
	// through audit.log.N). Defaults to 5 if unset.
	AuditLogMaxFiles int `yaml:"audit_log_max_files,omitempty"`
	// KnownHostsPath is the file used to verify SSH server host keys. When
	// unset, defaults to ~/.ssh/known_hosts. The literal string "insecure"
	// disables verification (TOFU mode) — useful for ephemeral test hosts
	// but not for production. If the resolved file doesn't exist, the
	// server logs a one-line stderr warning and falls back to insecure
	// mode rather than refusing to start.
	KnownHostsPath string `yaml:"known_hosts_path,omitempty"`
}

func defaults() *Config {
	return &Config{
		AuditLogPath:   "~/.local/share/homelab-status-mcp/audit.log",
		KnownHostsPath: "~/.ssh/known_hosts",
	}
}

func Load(path string) (*Config, error) {
	cfg := defaults()

	if path == "" {
		home, err := os.UserHomeDir()
		if err == nil {
			path = filepath.Join(home, ".config", "homelab-status-mcp", "hosts.yaml")
		}
	}

	if path != "" {
		data, err := os.ReadFile(path)
		if err == nil {
			if err := yaml.Unmarshal(data, cfg); err != nil {
				return nil, fmt.Errorf("parsing config %s: %w", path, err)
			}
		}
	}

	if env := os.Getenv("HOMELAB_MCP_AUDIT_LOG"); env != "" {
		cfg.AuditLogPath = env
	}
	if cfg.AuditLogPath != "" && cfg.AuditLogPath[0] == '~' {
		home, _ := os.UserHomeDir()
		cfg.AuditLogPath = filepath.Join(home, cfg.AuditLogPath[1:])
	}
	if cfg.KnownHostsPath != "" && cfg.KnownHostsPath != "insecure" && cfg.KnownHostsPath[0] == '~' {
		home, _ := os.UserHomeDir()
		cfg.KnownHostsPath = filepath.Join(home, cfg.KnownHostsPath[1:])
	}

	for name, h := range cfg.Hosts {
		if h.Port == 0 {
			h.Port = 22
		}
		if h.SSHKey != "" && h.SSHKey[0] == '~' {
			home, _ := os.UserHomeDir()
			h.SSHKey = filepath.Join(home, h.SSHKey[1:])
		}
		if h.User == "" {
			return nil, fmt.Errorf("host %q missing 'user'", name)
		}
		if h.Address == "" {
			return nil, fmt.Errorf("host %q missing 'address'", name)
		}
		if h.SSHKey == "" {
			return nil, fmt.Errorf("host %q missing 'ssh_key'", name)
		}
	}

	if len(cfg.Hosts) == 0 {
		return nil, fmt.Errorf("no hosts defined in config (looked at %q)", path)
	}

	return cfg, nil
}

func (c *Config) HostNames() []string {
	out := make([]string, 0, len(c.Hosts))
	for k := range c.Hosts {
		out = append(out, k)
	}
	return out
}
