// SPDX-FileCopyrightText: 2026 The nerdui Authors
// SPDX-License-Identifier: AGPL-3.0-only

// Package cli is nerduictl, the command-line client of the nerdui API (#88, ADR-0080). It
// talks to a server only over its public HTTP API with an API key and links no container
// runtime, so it builds for Linux, macOS and Windows.
package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// Context is a server and the key to use it with, like a kubectl context.
type Context struct {
	Server string `json:"server"`
	Token  string `json:"token"`
	// Environment is the default for commands without --env.
	Environment string `json:"environment,omitempty"`
	Namespace   string `json:"namespace,omitempty"`
	// Insecure skips TLS verification (self-signed certificates); CACert trusts one instead.
	Insecure bool   `json:"insecure,omitempty"`
	CACert   string `json:"caCert,omitempty"`
}

// Config is the client's file: its contexts and the current one.
type Config struct {
	Current  string              `json:"current,omitempty"`
	Contexts map[string]*Context `json:"contexts,omitempty"`

	path string
}

// configPath is $NERDUICTL_CONFIG or nerduictl/config.json in the user's config directory.
func configPath() (string, error) {
	if p := os.Getenv("NERDUICTL_CONFIG"); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "nerduictl", "config.json"), nil
}

func loadConfig() (*Config, error) {
	p, err := configPath()
	if err != nil {
		return nil, err
	}
	c := &Config{path: p}
	b, err := os.ReadFile(p) //nolint:gosec // G304: the user's own config file
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, c); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	return c, nil
}

// save writes the file readable by the user only: it holds API keys.
func (c *Config) save() error {
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}

func (c *Config) names() []string {
	out := make([]string, 0, len(c.Contexts))
	for n := range c.Contexts {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
