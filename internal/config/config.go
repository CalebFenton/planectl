// Package config stores planectl's connection settings.
package config

import (
	"cmp"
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

// Path is planectl/config.json in the OS config directory
// (os.UserConfigDir); PLANECTL_CONFIG overrides it.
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
// applies the environment overrides. Without a config directory ($HOME
// unset, as in some containers) the environment alone configures.
func Load() (Config, error) {
	var c Config
	if path, err := Path(); err == nil {
		data, err := os.ReadFile(path) //nolint:gosec // G304: the path is planectl's own config file
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return c, err
		default:
			if err := json.Unmarshal(data, &c); err != nil {
				return c, fmt.Errorf("%s: %w", path, err)
			}
		}
	}
	c.URL = cmp.Or(os.Getenv("PLANE_URL"), c.URL)
	c.APIKey = cmp.Or(os.Getenv("PLANE_API_KEY"), c.APIKey)
	c.Workspace = cmp.Or(os.Getenv("PLANE_WORKSPACE"), c.Workspace)
	return c, nil
}

// Save writes the config readable by its owner only.
func Save(c Config) (string, error) {
	path, err := Path()
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(c, "", "  ") //nolint:gosec // G117: storing the key is this file's job; Save writes it 0600
	if err != nil {
		return "", err
	}
	// CreateTemp makes the file 0600 before the key is written to it.
	f, err := os.CreateTemp(dir, ".config-*.json")
	if err != nil {
		return "", err
	}
	_, err = f.Write(append(data, '\n'))
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return path, nil
}

// Remove deletes the saved config and returns its path. A missing file
// gives an error that is fs.ErrNotExist.
func Remove() (string, error) {
	path, err := Path()
	if err != nil {
		return "", err
	}
	return path, os.Remove(path)
}
