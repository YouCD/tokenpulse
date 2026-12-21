package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/goccy/go-yaml"
)

// fileConfig is the YAML bench configuration. Pointer fields distinguish
// "absent" from an explicit zero (e.g. temperature is not in the file at
// all — it is hardcoded — but repeats: 1 and timeout_s: 0 must both be
// honoured). List fields replace the default wholesale when present.
//
// concurrencies, temperature, cache and corpus_dir are deliberately absent:
// concurrencies is hardcoded to [1] and temperature to 0, and cache /
// corpus_dir are not sent — the CLI mirrors the frontend's fixed values.
type fileConfig struct {
	// BaseURL is the user-facing name (matches the frontend provider's
	// base_url); the engine's internal field stays BaseURL.
	BaseURL   *string  `yaml:"base_url"`
	APIKey    *string  `yaml:"api_key"`
	Models    []string `yaml:"models"`
	Scenarios []string `yaml:"scenarios"`
	Contexts  []int    `yaml:"contexts"`
	Repeats   *int     `yaml:"repeats"`
	MaxTokens *int     `yaml:"max_tokens"`
	ReplyMode *string  `yaml:"reply_mode"`
	Thinking  *string  `yaml:"thinking"`
	TimeoutS  *int     `yaml:"timeout_s"`
}

var errConfigExt = errors.New("config file must be .yaml or .yml")

func loadConfigFile(path string) (*fileConfig, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".yaml", ".yml":
	default:
		return nil, fmt.Errorf("%w, got %q", errConfigExt, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	var fc fileConfig
	if err := yaml.Unmarshal(data, &fc); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	return &fc, nil
}
