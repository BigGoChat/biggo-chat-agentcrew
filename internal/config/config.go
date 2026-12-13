// Package config knows where agentcrew keeps things on this machine.
//
//	config  $XDG_CONFIG_HOME/agentcrew/config.json  server URL + agentcrew token (0600)
//	state   $XDG_STATE_HOME/agentcrew/              per-session cursors, last session per directory
//	cache   $XDG_CACHE_HOME/agentcrew/              downloaded attachments
package config

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/BigGoChat/biggo-chat-agentcrew/internal/i18n"
)

// DefaultServerURL is where agentcrew signs in unless told otherwise.
// --server and AGENTCREW_SERVER_URL exist for development servers.
const DefaultServerURL = "https://chat.biggo.com"

type Config struct {
	ServerURL string `json:"server_url"`
	Token     string `json:"token"`
}

func xdg(env, fallback string) string {
	if v := os.Getenv(env); filepath.IsAbs(v) {
		return v
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, fallback)
}

func Dir() string      { return filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "agentcrew") }
func StateDir() string { return filepath.Join(xdg("XDG_STATE_HOME", ".local/state"), "agentcrew") }
func CacheDir() string { return filepath.Join(xdg("XDG_CACHE_HOME", ".cache"), "agentcrew") }
func Path() string     { return filepath.Join(Dir(), "config.json") }

func NormalizeServerURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", i18n.Errorf("the server address must be an http or https URL: %q", raw)
	}
	return u.Scheme + "://" + u.Host + strings.TrimRight(u.Path, "/"), nil
}

// Load reads the file, then lets the environment override it, so one-off
// runs and tests need no file.
func Load() (Config, error) {
	var c Config
	data, err := os.ReadFile(Path())
	if err == nil {
		if err := json.Unmarshal(data, &c); err != nil {
			return c, i18n.Errorf("the settings file %s is malformed: %w", Path(), err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return c, i18n.Errorf("cannot read the settings file %s: %w", Path(), err)
	}
	if v := os.Getenv("AGENTCREW_SERVER_URL"); v != "" {
		c.ServerURL = v
	}
	if v := os.Getenv("AGENTCREW_TOKEN"); v != "" {
		c.Token = v
	}
	if c.ServerURL == "" {
		c.ServerURL = DefaultServerURL
	}
	if c.ServerURL, err = NormalizeServerURL(c.ServerURL); err != nil {
		return c, err
	}
	return c, nil
}

func Require() (Config, error) {
	c, err := Load()
	if err != nil {
		return c, err
	}
	if c.Token == "" {
		return c, errors.New(i18n.T("no agentcrew token is set yet; run `agcrew login` first"))
	}
	return c, nil
}

func Save(c Config) error {
	normalized, err := NormalizeServerURL(c.ServerURL)
	if err != nil {
		return err
	}
	c.ServerURL = normalized
	return WriteJSON(Path(), c)
}

// WriteJSON replaces the file in one step, readable only by the user.
func WriteJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func ReadJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// Bind the local index to a login verified by the server. An environment
// override or a replacement token must not inherit the last user's index.
func (c Config) LoginID() string {
	sum := sha256.Sum256([]byte(c.ServerURL + "\n" + c.Token))
	return fmt.Sprintf("%x", sum)
}

func (c Config) ownerPath() string {
	return filepath.Join(StateDir(), "owners", c.LoginID()+".json")
}

func (c Config) RememberOwner(id string) error {
	if id == "" || c.Token == "" {
		return errors.New("missing login identity")
	}
	return WriteJSON(c.ownerPath(), id)
}

func (c Config) KnownOwner() string {
	var owner string
	if c.Token == "" || ReadJSON(c.ownerPath(), &owner) != nil {
		return ""
	}
	return owner
}
