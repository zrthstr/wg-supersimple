// Package config loads wg-supersimple's tiny key=value config file.
//
// The format is deliberately minimal (no external deps): lines of
//
//	key = value
//	key = "value"
//
// with '#' comments and blank lines ignored. Secrets never live here.
package config

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Config holds the non-secret settings for the tool. The API token is
// intentionally NOT part of this struct: it is resolved separately at
// runtime from the environment or a file, so it is never committed.
type Config struct {
	// APIURL is the API base, e.g. https://your-wg-api.example.com/wg
	// The tool appends /v1/stateless/configs and /v1/pia/regions itself.
	// A full endpoint path is tolerated and trimmed back to the base.
	APIURL string
	// Interface is the WireGuard interface name (and conf basename), e.g. wg0.
	Interface string
	// Region is the default region string sent to the API (overridable with --region).
	Region string
	// TokenFile optionally points at a file holding the bearer token.
	// Env vars take precedence over this. Leave empty to require an env var.
	TokenFile string
	// WANIP, if set, binds outbound API requests to this local source IP.
	// Use it when re-minting while a tunnel is already up, to keep the API
	// call from being trapped inside the tunnel. Empty = OS default routing.
	WANIP string
	// Favorites is an optional shortlist of region ids that `wgss next` cycles
	// through (in order, wrapping around). Empty = `next` cycles the full API
	// catalog instead.
	Favorites []string
}

// Default returns a Config pre-filled with sensible defaults.
func Default() Config {
	return Config{
		Interface: "wg0",
	}
}

// DefaultPaths lists where Load looks for a config file when no explicit
// path is given, in priority order.
func DefaultPaths() []string {
	paths := []string{"config.toml"}
	if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths, filepath.Join(home, ".config", "wg-supersimple", "config.toml"))
	}
	paths = append(paths, "/etc/wg-supersimple/config.toml")
	return paths
}

// Load reads a config file. If path is empty, it tries DefaultPaths and uses
// the first that exists; if none exist, it returns defaults with no error
// (so the tool can still run fully from flags + env).
func Load(path string) (Config, error) {
	cfg := Default()

	if path == "" {
		for _, p := range DefaultPaths() {
			if _, err := os.Stat(p); err == nil {
				path = p
				break
			}
		}
		if path == "" {
			return cfg, nil // nothing on disk; rely on flags/env
		}
	}

	f, err := os.Open(path)
	if err != nil {
		return cfg, fmt.Errorf("open config %s: %w", path, err)
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	line := 0
	for sc.Scan() {
		line++
		raw := strings.TrimSpace(sc.Text())
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		key, val, ok := strings.Cut(raw, "=")
		if !ok {
			return cfg, fmt.Errorf("%s:%d: expected key = value", path, line)
		}
		key = strings.TrimSpace(key)
		val = unquote(strings.TrimSpace(val))
		switch key {
		case "api_url":
			cfg.APIURL = val
		case "interface":
			cfg.Interface = val
		case "region":
			cfg.Region = val
		case "token_file":
			cfg.TokenFile = val
		case "wan_ip":
			cfg.WANIP = val
		case "favorites":
			cfg.Favorites = splitList(val)
		default:
			return cfg, fmt.Errorf("%s:%d: unknown key %q", path, line, key)
		}
	}
	if err := sc.Err(); err != nil {
		return cfg, fmt.Errorf("read config %s: %w", path, err)
	}
	return cfg, nil
}

// FoundPath returns the first existing config path (from DefaultPaths), or "".
func FoundPath() string {
	for _, p := range DefaultPaths() {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// ScaffoldTarget is where `wgss config` writes a new config when none exists.
// Run as root (the usual case, since applying needs root) it targets the
// system path so a later `sudo wgss up` finds it; otherwise the user config
// dir, falling back to the current directory.
func ScaffoldTarget() string {
	if os.Geteuid() == 0 {
		return "/etc/wg-supersimple/config.toml"
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".config", "wg-supersimple", "config.toml")
	}
	return "config.toml"
}

// Scaffold writes the anonymous template to path (creating parent dirs).
// It refuses to overwrite an existing file.
func Scaffold(path string) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("config already exists: %s", path)
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("creating %s: %w", dir, err)
		}
	}
	return os.WriteFile(path, []byte(Template), 0o600)
}

func splitList(s string) []string {
	fields := strings.FieldsFunc(unquote(s), func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
	out := make([]string, 0, len(fields))
	for _, v := range fields {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func unquote(s string) string {
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	// strip trailing inline comment on unquoted values
	if i := strings.IndexByte(s, '#'); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	return s
}

// Template is the anonymous starter config written by `wgss config`. It holds
// no secrets and no private hostnames — only placeholders. Keep it in sync with
// config.example.toml at the repo root.
const Template = `# wg-supersimple config — fill in your real api_url below.
# This file holds NO secrets. The API bearer token is supplied at runtime via
# $WG_SUPERSIMPLE_TOKEN, $WG_SUPERSIMPLE_TOKEN_FILE, --token-file, or token_file.

# API base URL. The tool appends /v1/stateless/configs and /v1/pia/regions.
api_url = "https://your-wg-api.example.com/wg"

# WireGuard interface name (also the <name>.conf basename under /etc/wireguard).
interface = "wg0"

# Default region string sent to the API. Override per-run with --region.
# Discover valid values with: wgss regions
region = "de_germany-so"

# Optional: shortlist that ` + "`wgss next`" + ` cycles through (in order). If unset,
# ` + "`wgss next`" + ` cycles the full API catalog instead.
# favorites = "de_germany-so, swiss, us_california"

# Optional: path to a file containing the bearer token. Prefer an env var.
# token_file = "/etc/wg-supersimple/token"

# Optional: bind outbound API requests to this source IP (re-mint while a
# tunnel is already the default route). Leave unset otherwise.
# wan_ip = ""
`
