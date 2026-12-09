package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const (
	EnvURL        = "PAGENEST_URL"
	EnvToken      = "PAGENEST_TOKEN"
	EnvConfigPath = "PAGENEST_CONFIG"
)

// Config stores persisted CLI credentials in ~/.config/pagenest/config.json.
type Config struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

// Settings holds resolved connection settings after applying precedence rules.
type Settings struct {
	URL        string
	Token      string
	ConfigPath string
}

// DefaultConfigPath resolves ~/.config/pagenest/config.json (or PAGENEST_CONFIG if set).
func DefaultConfigPath(explicitPath string) (string, error) {
	if trimmed := strings.TrimSpace(explicitPath); trimmed != "" {
		return trimmed, nil
	}
	if envPath := strings.TrimSpace(os.Getenv(EnvConfigPath)); envPath != "" {
		return envPath, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	return filepath.Join(home, ".config", "pagenest", "config.json"), nil
}

// LoadConfig reads the CLI config file if present. Missing files yield an empty Config.
func LoadConfig(explicitPath string) (Config, string, error) {
	cfgPath, err := DefaultConfigPath(explicitPath)
	if err != nil {
		return Config{}, "", err
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{}, cfgPath, nil
		}
		return Config{}, cfgPath, fmt.Errorf("read config %s: %w", cfgPath, err)
	}
	var cfg Config
	if len(strings.TrimSpace(string(data))) == 0 {
		return cfg, cfgPath, nil
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, cfgPath, fmt.Errorf("parse config %s: %w", cfgPath, err)
	}
	return cfg, cfgPath, nil
}

// SaveConfig persists credentials atomically with 0600 file permissions.
func SaveConfig(explicitPath string, cfg Config) (string, error) {
	cfgPath, err := DefaultConfigPath(explicitPath)
	if err != nil {
		return "", err
	}
	normURL, err := NormalizeBaseURL(cfg.URL)
	if err != nil {
		return "", err
	}
	cfg.URL = normURL
	cfg.Token = strings.TrimSpace(cfg.Token)
	if cfg.Token == "" {
		return "", fmt.Errorf("token cannot be empty")
	}

	dir := filepath.Dir(cfgPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create config directory %s: %w", dir, err)
	}

	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	raw = append(raw, '\n')

	tmp, err := os.CreateTemp(dir, ".config-*.json")
	if err != nil {
		return "", fmt.Errorf("create temporary config file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(raw); err != nil {
		return "", fmt.Errorf("write config file: %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		return "", fmt.Errorf("set config permissions: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close config file: %w", err)
	}
	if err := os.Rename(tmpName, cfgPath); err != nil {
		return "", fmt.Errorf("replace config file: %w", err)
	}
	if err := os.Chmod(cfgPath, 0o600); err != nil {
		return "", fmt.Errorf("enforce 0600 config permissions: %w", err)
	}
	cleanup = false
	return cfgPath, nil
}

// ResolveSettings applies precedence: flags > environment variables > config file.
func ResolveSettings(flagURL, flagToken, explicitConfigPath string) (Settings, error) {
	cfg, cfgPath, err := LoadConfig(explicitConfigPath)
	if err != nil {
		return Settings{}, err
	}

	rawURL := firstNonEmpty(flagURL, os.Getenv(EnvURL), cfg.URL)
	rawToken := firstNonEmpty(flagToken, os.Getenv(EnvToken), cfg.Token)

	if rawURL == "" {
		return Settings{}, fmt.Errorf("server URL is required (use --url, %s, or `pagenest-cli login`)", EnvURL)
	}
	if rawToken == "" {
		return Settings{}, fmt.Errorf("access token is required (use --token, %s, or `pagenest-cli login`)", EnvToken)
	}

	normURL, err := NormalizeBaseURL(rawURL)
	if err != nil {
		return Settings{}, err
	}
	return Settings{
		URL:        normURL,
		Token:      rawToken,
		ConfigPath: cfgPath,
	}, nil
}

// NormalizeBaseURL validates and normalizes an http/https PageNest base URL.
func NormalizeBaseURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("server URL cannot be empty")
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("invalid server URL %q (must start with http:// or https://)", raw)
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

// MaskTokenPrefix returns a safe display form such as pn_pat_a1b2c3d4*** without revealing the secret.
func MaskTokenPrefix(token string) string {
	trimmed := strings.TrimSpace(token)
	if strings.HasPrefix(trimmed, "pn_pat_") {
		rest := strings.TrimPrefix(trimmed, "pn_pat_")
		if idx := strings.IndexByte(rest, '_'); idx > 0 {
			return "pn_pat_" + rest[:idx] + "_***"
		}
	}
	if len(trimmed) <= 8 {
		return "***"
	}
	return trimmed[:8] + "***"
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
