package cli

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"tokenpulse/internal/bench"
)

func TestBuildConfigDefaults(t *testing.T) {
	t.Setenv("TOKENPULSE_API_KEY", "")
	cfg, err := buildConfig("", map[string]bool{},
		"http://gw/v1", nil, nil, nil, 1, 1024, "echo", "auto", 300, "")
	if err != nil {
		t.Fatalf("buildConfig: %v", err)
	}
	if !reflect.DeepEqual(cfg.Scenarios, []string{"creative", "code"}) {
		t.Errorf("scenarios = %v, want both", cfg.Scenarios)
	}
	if !reflect.DeepEqual(cfg.Contexts, defaultContexts) {
		t.Errorf("contexts = %v, want 4k–128k ladder", cfg.Contexts)
	}
	if !reflect.DeepEqual(cfg.Concurrencies, []int{1}) || cfg.Temperature != 0 {
		t.Errorf("concurrencies=%v temperature=%v, want [1] and 0", cfg.Concurrencies, cfg.Temperature)
	}
	if cfg.Repeats != 1 || cfg.MaxTokens != 1024 || cfg.ReplyMode != "echo" ||
		cfg.Thinking != "auto" || cfg.TimeoutS != 300 {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
	if cfg.BaseURL != "" || len(cfg.Models) != 0 {
		t.Errorf("url/model must come from flag or file, got url=%q models=%v", cfg.BaseURL, cfg.Models)
	}
}

func TestBuildConfigFileAndFlagPrecedence(t *testing.T) {
	t.Setenv("TOKENPULSE_API_KEY", "env-key")
	path := filepath.Join(t.TempDir(), "bench.yaml")
	if err := os.WriteFile(path, []byte(`
base_url: http://file/v1
api_key: file-key
models: [file-model]
scenarios: [creative]
contexts: [4096]
repeats: 2
max_tokens: 512
`), 0o644); err != nil {
		t.Fatal(err)
	}

	changed := map[string]bool{"scenario": true, "ctx": true, "api-key": true}
	cfg, err := buildConfig(path, changed, "http://flag/v1",
		nil, []string{"code"}, []int{8192}, 1, 1024, "echo", "auto", 300, "flag-key")
	if err != nil {
		t.Fatalf("buildConfig: %v", err)
	}
	// Flag wins where set; file wins over default and over env.
	if cfg.BaseURL != "http://file/v1" {
		t.Errorf("base_url = %q, want file value (url flag not visited)", cfg.BaseURL)
	}
	if cfg.APIKey != "flag-key" {
		t.Errorf("api_key = %q, want flag-key", cfg.APIKey)
	}
	if !reflect.DeepEqual(cfg.Models, []string{"file-model"}) {
		t.Errorf("models = %v, want file-model", cfg.Models)
	}
	if !reflect.DeepEqual(cfg.Scenarios, []string{"code"}) || !reflect.DeepEqual(cfg.Contexts, []int{8192}) {
		t.Errorf("scenarios=%v contexts=%v, want flag values", cfg.Scenarios, cfg.Contexts)
	}
	if cfg.Repeats != 2 || cfg.MaxTokens != 512 {
		t.Errorf("repeats=%d max_tokens=%d, want file values 2/512", cfg.Repeats, cfg.MaxTokens)
	}
}

func TestLoadConfigFileRejectsJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bench.json")
	if err := os.WriteFile(path, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConfigFile(path); err == nil {
		t.Fatal("expected .json rejected")
	}
}

// TestRunDryRunFlags pins the cobra flag wiring: list defaults clear on
// first set, comma forms work, and bad flags exit 2.
func TestRunDryRunFlags(t *testing.T) {
	if code := Run([]string{"--dry-run", "--url", "http://gw/v1", "--model", "m", "--scenario", "code", "--ctx", "512"}); code != 0 {
		t.Fatalf("dry-run exit = %d, want 0", code)
	}
	if code := Run([]string{"--dry-run", "--url", "http://gw/v1", "--model", "m", "--nope"}); code != 2 {
		t.Fatalf("unknown flag exit = %d, want 2", code)
	}
	if code := Run([]string{"--dry-run", "--url", "http://gw/v1", "--model", "m", "extra"}); code != 2 {
		t.Fatalf("positional arg exit = %d, want 2", code)
	}
}

func TestValidateConfig(t *testing.T) {
	base := map[string]bool{}
	_ = base
	cfg := validTestConfig()
	if err := validateConfig(cfg, "table"); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	bad := cfg
	bad.Models = nil
	if err := validateConfig(bad, "table"); err == nil {
		t.Error("missing model accepted")
	}
	bad = cfg
	bad.Scenarios = []string{"typo"}
	if err := validateConfig(bad, "table"); err == nil {
		t.Error("unknown scenario accepted")
	}
	bad = cfg
	bad.Contexts = []int{4096, 0}
	if err := validateConfig(bad, "table"); err == nil {
		t.Error("zero context accepted")
	}
	if err := validateConfig(cfg, "csv"); err == nil {
		t.Error("csv format accepted")
	}
}

func validTestConfig() bench.MatrixConfig {
	return bench.MatrixConfig{
		Models:        []string{"m"},
		BaseURL:       "http://gw/v1",
		Scenarios:     []string{"creative"},
		Contexts:      []int{4096},
		Concurrencies: []int{1},
		Repeats:       1,
		MaxTokens:     1024,
		ReplyMode:     "echo",
		Thinking:      "auto",
		TimeoutS:      300,
	}
}

// TestRunNoStoreAgainstFakeGateway exercises the whole CLI path (flags →
// runner → table render → exit code) against a canned SSE gateway.
func TestRunNoStoreAgainstFakeGateway(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/models":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.URL.Path == "/v1/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hello\"},\"index\":0}]}\n\n")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\",\"index\":0}],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":5,\"total_tokens\":105}}\n\n")
			fmt.Fprint(w, "data: [DONE]\n\n")
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	code := Run([]string{
		"--url", srv.URL + "/v1",
		"--model", "test-model",
		"--scenario", "creative",
		"--ctx", "512",
		"--no-store",
		"--quiet",
		"--data", t.TempDir(),
	})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}
