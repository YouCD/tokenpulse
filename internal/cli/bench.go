// Package cli implements `token-pulse bench`: run the benchmark matrix
// in-process (no HTTP server), optionally persisting into the same
// --data directory the Web server uses so CLI runs show up there and feed
// the density ledger.
//
// Defaults mirror the frontend, with the CLI's wider sweep: both scenarios
// and the 4k–128k context ladder. Concurrency and temperature are hardcoded
// (1 and 0, like convertStartRunRequest); cache and corpus_dir are not sent.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/olekukonko/tablewriter"
	"github.com/olekukonko/tablewriter/tw"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/youcd/toolkit/log"

	"tokenpulse/internal/bench"
	"tokenpulse/internal/database"
	"tokenpulse/internal/models"
	"tokenpulse/internal/persist"
)

// CLI defaults (see package doc).
var (
	defaultScenarios = []string{"creative", "code"}
	defaultContexts  = []int{4096, 8192, 16384, 32768, 65536, 131072}
)

const (
	defaultRepeats   = 1
	defaultMaxTokens = 1024
	defaultReplyMode = "echo"
	defaultThinking  = "auto"
	defaultTimeoutS  = 300
)

var (
	errModelRequired   = errors.New("--model is required (or set models in the config file)")
	errURLRequired     = errors.New("--url is required (or set base_url in the config file)")
	errNoScenarios     = errors.New("no scenarios selected")
	errNoContexts      = errors.New("no context tiers selected")
	errInvalidContext  = errors.New("invalid context tier")
	errInvalidRepeats  = errors.New("repeats must be >= 1")
	errInvalidMaxToken = errors.New("max_tokens must be > 0")
	errInvalidReply    = errors.New("reply_mode must be free or echo")
	errInvalidThinking = errors.New("thinking must be auto, enabled or disabled")
	errInvalidTimeout  = errors.New("timeout must be >= 0")
	errInvalidFormat   = errors.New("format must be table or json")
)

// benchOptions holds the parsed `bench` flags (see Run).
type benchOptions struct {
	configPath string
	url        string
	models     []string
	scenarios  []string
	contexts   []int
	repeats    int
	maxTokens  int
	replyMode  string
	thinking   string
	timeoutS   int
	apiKey     string
	dataDir    string
	noStore    bool
	format     string
	output     string
	dryRun     bool
	quiet      bool
	logLevel   string
	exitCode   int
}

// Run executes the bench subcommand and returns the process exit code:
// 0 all points OK, 1 run finished with failures, 2 usage/config error.
func Run(args []string) int {
	var opts benchOptions
	cmd := &cobra.Command{
		Use:   "bench",
		Short: "Benchmark model performance against an OpenAI-compatible gateway",
		Long: `Run the benchmark matrix in-process (no HTTP server): both scenarios
by default against the 4k-128k context ladder, concurrency hardcoded to 1
and temperature to 0. Results persist into --data like Web runs (density
ledger included), unless --no-store.`,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts.exitCode = executeBench(cmd, opts)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&opts.configPath, "config", "", "YAML config file (.yaml/.yml)")
	f.StringVar(&opts.url, "url", "", "OpenAI-compatible gateway URL (overrides config)")
	f.StringSliceVar(&opts.models, "model", nil, "Model to test (repeatable, comma-separated)")
	f.StringSliceVar(&opts.scenarios, "scenario", append([]string(nil), defaultScenarios...),
		"Scenario(s): creative,code (repeatable, comma-separated)")
	f.IntSliceVar(&opts.contexts, "ctx", append([]int(nil), defaultContexts...),
		"Context tier(s) in tokens (repeatable, comma-separated)")
	f.IntSliceVar(&opts.contexts, "contexts", append([]int(nil), defaultContexts...), "Alias for --ctx")
	f.IntVar(&opts.repeats, "repeats", defaultRepeats, "Repeats per point")
	f.IntVar(&opts.maxTokens, "max-tokens", defaultMaxTokens, "Per-request output token cap")
	f.StringVar(&opts.replyMode, "reply-mode", defaultReplyMode, "Reply mode: free|echo")
	f.StringVar(&opts.thinking, "thinking", defaultThinking, "Thinking: auto|enabled|disabled")
	f.IntVar(&opts.timeoutS, "timeout", defaultTimeoutS, "Per-request HTTP timeout in seconds")
	f.StringVar(&opts.apiKey, "api-key", "", "API key (overrides config file, then TOKENPULSE_API_KEY)")
	f.StringVar(&opts.dataDir, "data", "./data", "Data directory for SQLite database")
	f.BoolVar(&opts.noStore, "no-store", false, "Skip SQLite/density ledger/artifact persistence")
	f.StringVar(&opts.format, "format", "table", "Output format: table|json")
	f.StringVar(&opts.output, "output", "", "Also write final output to this file")
	f.BoolVar(&opts.dryRun, "dry-run", false, "Validate and print planned points, send no requests")
	f.BoolVar(&opts.quiet, "quiet", false, "Suppress per-point progress on stderr")
	f.StringVar(&opts.logLevel, "log-level", "", "Log level: debug|info|warn|error (default info; env TOKENPULSE_LOG_LEVEL wins)")
	cmd.SetArgs(args)
	cmd.SetOut(os.Stdout)
	cmd.SetErr(os.Stderr)
	if err := cmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "bench: %v\n", err)
		return 2
	}
	return opts.exitCode
}

//nolint:gocognit // config merge and execution in one entry point
func executeBench(cmd *cobra.Command, opts benchOptions) int {
	changed := map[string]bool{}
	cmd.Flags().Visit(func(f *pflag.Flag) { changed[f.Name] = true })

	level := strings.TrimSpace(os.Getenv("TOKENPULSE_LOG_LEVEL"))
	if level == "" {
		level = strings.TrimSpace(opts.logLevel)
	}
	if level == "" {
		level = "info"
	}
	log.Init(&log.Config{Stdout: true})
	log.SetLogLevel(level)

	cfg, err := buildConfig(opts.configPath, changed, opts.url, opts.models, opts.scenarios,
		opts.contexts, opts.repeats, opts.maxTokens, opts.replyMode, opts.thinking,
		opts.timeoutS, opts.apiKey)
	if err != nil {
		fmt.Fprintf(os.Stderr, "bench: %v\n", err)
		return 2
	}
	if err := validateConfig(cfg, opts.format); err != nil {
		fmt.Fprintf(os.Stderr, "bench: %v\n", err)
		return 2
	}

	if opts.dryRun {
		return printDryRun(cfg)
	}

	if err := os.MkdirAll(opts.dataDir, 0o750); err != nil {
		fmt.Fprintf(os.Stderr, "bench: create data directory: %v\n", err)
		return 2
	}

	var store *persist.Store
	if !opts.noStore {
		if _, err := database.InitDB(opts.dataDir, level); err != nil {
			fmt.Fprintf(os.Stderr, "bench: init database: %v\n", err)
			return 2
		}
		defer func() { _ = database.CloseDB() }()
		s := persist.Store{DataDir: opts.dataDir}
		store = &s
		cfg.Density = store.DensityStore()
		cfg.ArtifactDir = opts.dataDir
	}

	runID := strconv.FormatInt(time.Now().UnixNano(), 10)
	if store != nil {
		store.Placeholder(cfg, runID)
	}
	log.GetLogger().Infof("bench run %s: gateway=%s models=%v scenarios=%v contexts=%v concurrencies=%v repeats=%d max_tokens=%d reply_mode=%q thinking=%q timeout=%ds — %d point(s) planned",
		runID, cfg.BaseURL, cfg.Models, cfg.Scenarios, cfg.Contexts, cfg.Concurrencies,
		cfg.Repeats, cfg.MaxTokens, cfg.ReplyMode, cfg.Thinking, cfg.TimeoutS, bench.PlannedPoints(cfg))

	eventCh := make(chan any, 100)
	drainDone := make(chan struct{})
	go func() {
		defer close(drainDone)
		for evt := range eventCh {
			if opts.quiet {
				continue
			}
			if e, ok := evt.(map[string]any); ok {
				switch e["type"] {
				case bench.EventStatus:
					fmt.Fprintf(os.Stderr, "status: %v\n", e["msg"])
				case bench.EventPoint:
					if p, ok := e["point"].(*models.Point); ok && p != nil {
						fmt.Fprintf(os.Stderr, "[%s %s ctx=%d conc=%d rep=%d] ok=%v prompt=%d ttft=%.0fms prefill=%.1f decode=%.1f err=%q\n",
							p.Model, p.Scenario, p.Ctx, p.Conc, p.Rep, p.AllOK, p.PromptTokens, p.TTFTS, p.PrefillTokS, p.DecodeTokS, p.Err)
					}
				}
			}
		}
	}()

	runner := bench.NewMatrixRunner(cfg, eventCh, runID)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		runner.Stop()
	}()
	results, runErr := runner.Run(ctx)
	close(eventCh)
	<-drainDone

	if results == nil {
		results = &bench.MatrixResult{RunID: runID}
	}
	if store != nil {
		if runErr != nil {
			if err := database.UpdateRunStatus(runID, "failed"); err != nil {
				log.GetLogger().Errorf("Failed to mark run %s as failed: %v", runID, err)
			}
		} else {
			store.Save(runID, cfg, results)
		}
	}
	if runErr != nil {
		log.GetLogger().Errorf("bench run %s failed: %v", runID, runErr)
	}

	out, err := renderResults(results, opts.format)
	if err != nil {
		fmt.Fprintf(os.Stderr, "bench: render: %v\n", err)
		return 2
	}
	if opts.output != "" {
		if err := os.WriteFile(opts.output, out, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "bench: write %s: %v\n", opts.output, err)
			return 2
		}
	}
	_, _ = os.Stdout.Write(out)

	code := 0
	if runErr != nil || results.Err != "" || len(results.Points) == 0 {
		code = 1
	}
	for _, p := range results.Points {
		if !p.AllOK {
			code = 1
			break
		}
	}
	return code
}

// buildConfig layers defaults → YAML file → TOKENPULSE_API_KEY → explicitly
// set flags. Concurrency and temperature are hardcoded; cache and
// corpus_dir stay at their zero values (not sent).
func buildConfig(configPath string, changed map[string]bool,
	urlFlag string, models []string, scenarios []string, contexts []int,
	repeats, maxTokens int, replyMode, thinking string, timeoutS int, apiKey string,
) (bench.MatrixConfig, error) {
	var cfg bench.MatrixConfig
	cfg.Config.Scenarios = append([]string(nil), defaultScenarios...)
	cfg.Config.Contexts = append([]int(nil), defaultContexts...)
	cfg.Config.Concurrencies = []int{1}
	cfg.Config.Repeats = defaultRepeats
	cfg.Config.MaxTokens = defaultMaxTokens
	cfg.Config.Temperature = 0
	cfg.Config.ReplyMode = defaultReplyMode
	cfg.Config.Thinking = defaultThinking
	cfg.Config.TimeoutS = defaultTimeoutS

	if configPath != "" {
		fc, err := loadConfigFile(configPath)
		if err != nil {
			return cfg, err
		}
		if fc.BaseURL != nil {
			cfg.BaseURL = *fc.BaseURL
		}
		if fc.APIKey != nil {
			cfg.APIKey = *fc.APIKey
		}
		if len(fc.Models) > 0 {
			cfg.Models = append([]string(nil), fc.Models...)
		}
		if len(fc.Scenarios) > 0 {
			cfg.Scenarios = append([]string(nil), fc.Scenarios...)
		}
		if len(fc.Contexts) > 0 {
			cfg.Contexts = append([]int(nil), fc.Contexts...)
		}
		if fc.Repeats != nil {
			cfg.Repeats = *fc.Repeats
		}
		if fc.MaxTokens != nil {
			cfg.MaxTokens = *fc.MaxTokens
		}
		if fc.ReplyMode != nil {
			cfg.ReplyMode = *fc.ReplyMode
		}
		if fc.Thinking != nil {
			cfg.Thinking = *fc.Thinking
		}
		if fc.TimeoutS != nil {
			cfg.TimeoutS = *fc.TimeoutS
		}
	}

	// api_key fallback: config file first, environment only when the file
	// does not set one; the flag (below) wins over both.
	if cfg.APIKey == "" {
		cfg.APIKey = os.Getenv("TOKENPULSE_API_KEY")
	}

	if changed["url"] {
		cfg.BaseURL = urlFlag
	}
	if changed["model"] {
		cfg.Models = append([]string(nil), models...)
	}
	if changed["scenario"] {
		cfg.Scenarios = append([]string(nil), scenarios...)
	}
	if changed["ctx"] || changed["contexts"] {
		cfg.Contexts = append([]int(nil), contexts...)
	}
	if changed["repeats"] {
		cfg.Repeats = repeats
	}
	if changed["max-tokens"] {
		cfg.MaxTokens = maxTokens
	}
	if changed["reply-mode"] {
		cfg.ReplyMode = replyMode
	}
	if changed["thinking"] {
		cfg.Thinking = thinking
	}
	if changed["timeout"] {
		cfg.TimeoutS = timeoutS
	}
	if changed["api-key"] {
		cfg.APIKey = apiKey
	}
	return cfg, nil
}

func validateConfig(cfg bench.MatrixConfig, format string) error {
	if len(cfg.Models) == 0 {
		return errModelRequired
	}
	if cfg.BaseURL == "" {
		return errURLRequired
	}
	if len(cfg.Scenarios) == 0 {
		return errNoScenarios
	}
	if err := bench.ValidateScenarios(cfg.Scenarios); err != nil {
		return fmt.Errorf("%w", err)
	}
	if len(cfg.Contexts) == 0 {
		return errNoContexts
	}
	for _, c := range cfg.Contexts {
		if c <= 0 {
			return fmt.Errorf("%w: %d", errInvalidContext, c)
		}
	}
	if cfg.Repeats < 1 {
		return fmt.Errorf("%w, got %d", errInvalidRepeats, cfg.Repeats)
	}
	if cfg.MaxTokens <= 0 {
		return fmt.Errorf("%w, got %d", errInvalidMaxToken, cfg.MaxTokens)
	}
	if cfg.ReplyMode != "free" && cfg.ReplyMode != "echo" {
		return fmt.Errorf("%w, got %q", errInvalidReply, cfg.ReplyMode)
	}
	if cfg.Thinking != "auto" && cfg.Thinking != "enabled" && cfg.Thinking != "disabled" {
		return fmt.Errorf("%w, got %q", errInvalidThinking, cfg.Thinking)
	}
	if cfg.TimeoutS < 0 {
		return fmt.Errorf("%w, got %d", errInvalidTimeout, cfg.TimeoutS)
	}
	if format != "table" && format != "json" {
		return fmt.Errorf("%w, got %q", errInvalidFormat, format)
	}
	return nil
}

func printDryRun(cfg bench.MatrixConfig) int {
	pub, err := json.MarshalIndent(cfg.Public(), "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "bench: marshal config: %v\n", err)
		return 2
	}
	fmt.Printf("dry run — no requests sent\nplanned points: %d\napi_key set: %v\neffective config:\n%s\n",
		bench.PlannedPoints(cfg), cfg.APIKey != "", pub)
	return 0
}

func renderResults(results *bench.MatrixResult, format string) ([]byte, error) {
	switch format {
	case "json":
		out, err := json.MarshalIndent(results, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("marshal result: %w", err)
		}
		return out, nil
	case "table":
		return renderTable(results), nil
	default:
		return nil, fmt.Errorf("%w, got %q", errInvalidFormat, format)
	}
}

func renderTable(results *bench.MatrixResult) []byte {
	var buf bytes.Buffer
	// No outer border: just aligned columns, like the old tabwriter output.
	// (WithBorders only mutates a Config() copy, so set the rendition via
	// WithRendition, which writes through the renderer's Rendition method.)
	table := tablewriter.NewTable(&buf, tablewriter.WithRendition(tw.Rendition{
		Borders: tw.Border{Left: tw.Off, Right: tw.Off, Top: tw.Off, Bottom: tw.Off},
	}))
	table.Header("MODEL", "SCENARIO", "CTX", "CONC", "REP", "OK",
		"PROMPT_TOK", "TTFT_MS", "PREFILL_TOK_S", "PREFILL_NET_TOK_S", "DECODE_TOK_S", "ERR")
	for _, p := range results.Points {
		_ = table.Append([]string{
			p.Model, p.Scenario,
			strconv.Itoa(p.Ctx), strconv.Itoa(p.Conc), strconv.Itoa(p.Rep),
			strconv.FormatBool(p.AllOK), strconv.Itoa(p.PromptTokens),
			fmt.Sprintf("%.0f", p.TTFTS), fmt.Sprintf("%.1f", p.PrefillTokS),
			fmt.Sprintf("%.1f", p.PrefillNetTokS), fmt.Sprintf("%.1f", p.DecodeTokS),
			truncate(p.Err, 60),
		})
	}
	_ = table.Render()

	avgDecode, avgPrefill, avgTTFT, pointCount, _ := persist.Summarize(results)
	fmt.Fprintf(&buf, "\nrun %s: %d/%d points ok, avg ttft=%.0fms, avg prefill=%.1f tok/s, avg decode=%.1f tok/s\n",
		results.RunID, pointCount, len(results.Points), avgTTFT, avgPrefill, avgDecode)
	if results.Err != "" {
		fmt.Fprintf(&buf, "err: %s\n", results.Err)
	}
	return buf.Bytes()
}

func truncate(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}
