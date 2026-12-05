// Package config stores planectl's connection settings.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Config is one Plane connection. The environment variables PLANE_URL,
// PLANE_API_KEY and PLANE_WORKSPACE override the saved values.
type Config struct {
	URL       string `json:"url"`
	APIKey    string `json:"api_key"`
	Workspace string `json:"workspace"`
}

// Path is $XDG_CONFIG_HOME/planectl/config.json, or ~/.config/... when
// XDG_CONFIG_HOME is unset; PLANECTL_CONFIG overrides it.
func Path() (string, error) {
	if p := os.Getenv("PLANECTL_CONFIG"); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "planectl", "config.json"), nil
}

// Load reads the saved config, a missing file being an empty one, then
// applies the environment overrides.
func Load() (Config, error) {
	var c Config
	path, err := Path()
	if err != nil {
		return c, err
	}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return c, err
	default:
		if err := json.Unmarshal(data, &c); err != nil {
			return c, fmt.Errorf("%s: %w", path, err)
		}
	}
	if v := os.Getenv("PLANE_URL"); v != "" {
		c.URL = v
	}
	if v := os.Getenv("PLANE_API_KEY"); v != "" {
		c.APIKey = v
	}
	if v := os.Getenv("PLANE_WORKSPACE"); v != "" {
		c.Workspace = v
	}
	return c, nil
}

// Save writes the config readable by its owner only.
func Save(c Config) (string, error) {
	path, err := Path()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return "", err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return "", err
	}
	return path, os.Rename(tmp, path)
}

// Remove deletes the saved config; a missing file is not an error.
func Remove() (string, error) {
	path, err := Path()
	if err != nil {
		return "", err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return path, err
	}
	return path, nil
}
