// Package config loads takumi configuration from ~/.takumi/config.yaml
// with environment-variable overrides. API keys are read from the
// environment first and never written to disk by takumi.
package config

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// ProviderConfig is one model backend entry.
type ProviderConfig struct {
	Name    string `yaml:"name"`     // anthropic | openai | openrouter | deepseek | ollama | google
	APIKey  string `yaml:"api_key"`  // or ${ENV_VAR}
	BaseURL string `yaml:"base_url"` // optional override
	Model   string `yaml:"model"`    // default model for this provider
}

// RoleModels maps agent roles to provider/model selections.
type RoleModels struct {
	Planner string `yaml:"planner"` // fast/cheap model for planning
	Coder   string `yaml:"coder"`   // strong model for implementation
}

// Config is the full takumi configuration.
type Config struct {
	DefaultProvider string                     `yaml:"default_provider"`
	Providers       []ProviderConfig           `yaml:"providers"`
	Roles           RoleModels                 `yaml:"roles"`
	Mode            string                     `yaml:"mode"` // auto | approve | plan
	MaxTurns        int                        `yaml:"max_turns"`
	MCPServers      map[string]MCPServerConfig `yaml:"mcp_servers"`
	Hooks           map[string][]HookConfig    `yaml:"hooks"`
}

// HookConfig is one shell command for a hook point.
type HookConfig struct {
	Command string `yaml:"command"`
	Timeout int    `yaml:"timeout"`
}

// MCPServerConfig describes one MCP server to launch at startup.
type MCPServerConfig struct {
	Command string            `yaml:"command"`
	Args    []string          `yaml:"args"`
	Env     map[string]string `yaml:"env"`
}

// Dir returns ~/.takumi, creating it on first use.
func Dir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".takumi")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// defaultConfig is used when no config file exists yet.
func defaultConfig() *Config {
	return &Config{
		DefaultProvider: "anthropic",
		Providers: []ProviderConfig{
			{Name: "anthropic", APIKey: "${ANTHROPIC_API_KEY}"},
			{Name: "openai", APIKey: "${OPENAI_API_KEY}"},
			{Name: "openrouter", APIKey: "${OPENROUTER_API_KEY}"},
			{Name: "deepseek", APIKey: "${DEEPSEEK_API_KEY}"},
			{Name: "ollama", BaseURL: "http://localhost:11434/v1"},
		},
		Mode:     "auto",
		MaxTurns: 25,
	}
}

// Load reads the config file, creating a default one if missing.
func Load() (*Config, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "config.yaml")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		cfg := defaultConfig()
		if err := Save(cfg); err != nil {
			return nil, err
		}
		cfg.expandEnv()
		return cfg, nil
	}
	if err != nil {
		return nil, err
	}
	cfg := &Config{}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	cfg.expandEnv()
	if cfg.MaxTurns <= 0 {
		cfg.MaxTurns = 25
	}
	if cfg.Mode == "" {
		cfg.Mode = "auto"
	}
	return cfg, nil
}

// Save writes the config file with 0600 permissions.
func Save(cfg *Config) error {
	dir, err := Dir()
	if err != nil {
		return err
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "config.yaml"), data, 0o600)
}

// expandEnv resolves ${VAR} references in API keys.
func (c *Config) expandEnv() {
	for i := range c.Providers {
		c.Providers[i].APIKey = os.ExpandEnv(c.Providers[i].APIKey)
	}
}

// Provider returns the named provider config, or nil.
func (c *Config) Provider(name string) *ProviderConfig {
	for i := range c.Providers {
		if c.Providers[i].Name == name {
			return &c.Providers[i]
		}
	}
	return nil
}
