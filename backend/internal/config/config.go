package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// ProviderConfig declares how to talk to a single RPC endpoint.
type ProviderConfig struct {
	Name           string            `json:"name"`
	ChainID        int64             `json:"chainId"`
	Endpoint       string            `json:"endpoint"`
	TimeoutMs      int               `json:"timeoutMs"`
	MaxConcurrency int               `json:"maxConcurrency"`
	Headers        map[string]string `json:"headers"`
	Enabled        *bool             `json:"enabled"`
}

// Validate ensures required fields exist.
func (c ProviderConfig) Validate() error {
	if c.Name == "" {
		return errors.New("provider missing name")
	}
	if c.Endpoint == "" {
		return fmt.Errorf("provider %q missing endpoint", c.Name)
	}
	return nil
}

// IsEnabled returns true when the provider is marked as enabled (default true).
func (c ProviderConfig) IsEnabled() bool {
	if c.Enabled == nil {
		return true
	}
	return *c.Enabled
}

// Timeout returns the configured HTTP timeout or a sane default.
func (c ProviderConfig) Timeout() time.Duration {
	if c.TimeoutMs <= 0 {
		return 3 * time.Second
	}
	return time.Duration(c.TimeoutMs) * time.Millisecond
}

// LoadProviders reads a JSON file from disk and returns enabled provider configs.
func LoadProviders(path string) ([]ProviderConfig, error) {
	if path == "" {
		return nil, errors.New("provider registry path is empty")
	}
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("read provider registry: %w", err)
	}
	var raw []ProviderConfig
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse provider registry: %w", err)
	}

	var providers []ProviderConfig
	for _, cfg := range raw {
		if err := cfg.Validate(); err != nil {
			return nil, err
		}
		if !cfg.IsEnabled() {
			continue
		}
		providers = append(providers, cfg)
	}
	if len(providers) == 0 {
		return nil, errors.New("provider registry is empty after filtering disabled entries")
	}
	return providers, nil
}
