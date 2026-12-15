package models

// Point represents a single benchmark measurement point
type Point struct {
	Model    string `json:"model"`
	Scenario string `json:"scenario"`
	Ctx      int    `json:"ctx"`  // Context tier (tokens)
	Conc     int    `json:"conc"` // Concurrency level
	Rep      int    `json:"rep"`  // Repetition index

	// Point-level metrics (aggregated across all requests in the point)
	AllOK        bool    `json:"all_ok"`
	PromptTokens int     `json:"prompt_tokens"` // Average prompt tokens
	TTFTS        float64 `json:"ttft_ms"`       // Max TTFT across requests (ms)
	PrefillTokS  float64 `json:"prefill_tok_s"` // PromptTokens / TTFTS (gross)
	DecodeTokS   float64 `json:"decode_tok_s"`  // Σout_tokens / Σdecode_window

	// Net-caliber figures ported from LLM-SPEED's detail table. They refine
	// the gross metrics above rather than replace them: gross stays the raw
	// measurement, net deducts the known contamination (network RTT on the
	// prefill side, transport/scheduling stalls on the decode side).

	// PrefillNetTokS is the net prefill speed: prompt tokens ÷ (TTFT − RTT
	// baseline), the deduction capped at half of TTFT so a jittery baseline
	// cannot explode the figure on small prompts. 0 when the RTT baseline was
	// not measured — consumers fall back to PrefillTokS.
	PrefillNetTokS float64 `json:"prefill_net_tok_s,omitempty"`
	// Cache-hit accounting (LLM-SPEED): gateway-reported cached prompt tokens
	// averaged over the requests that reported them, and the prefill rate over
	// the *uncached* remainder. Omitted when the gateway reports no cache info.
	CacheHitTokens      int     `json:"cache_hit,omitempty"`
	PrefillUncachedTokS float64 `json:"prefill_uncached_tok_s,omitempty"`
	// Construction coefficient for this point: the chars-per-token used to size
	// the filler, and its provenance (prior / probe / run).
	CalibCpt float64 `json:"calib_cpt,omitempty"`
	CalibSrc string  `json:"calib_src,omitempty"`
	// Filler scale applied to this point (corrected re-measurement); 0/absent = none.
	CtxScale float64 `json:"ctx_scale,omitempty"`
	// Revision counts the user-initiated re-measurements merged over this
	// point in place; 0/absent = never re-measured. Superseded values are
	// archived in point_revisions (never lost by the merge).
	Revision int `json:"revision,omitempty"`
	// DecodeTokSAdj is the net decode speed: the mean of the per-request
	// gap-corrected rates. Produced for conc=1 points only — under a
	// concurrent batch the requests share server resources, so per-request
	// stalls are observation noise, not a reading to correct.
	DecodeTokSAdj float64 `json:"decode_tok_s_adj,omitempty"`
	// DecodeTimeMs is the decode total time: Σ per-request decode windows.
	// The net/average decode times are derived from it on the frontend.
	DecodeTimeMs float64 `json:"decode_time_ms,omitempty"`
	// RttMs is the network RTT baseline (ms) behind this point's net figures,
	// quoted in the frontend tooltips.
	RttMs float64 `json:"rtt_ms,omitempty"`

	// Stall diagnostics (conc=1 only, mirrored from the single request): the
	// cumulative time of inter-block gaps ≥ stallThresholdS, their count, and
	// the single longest gap. Advisory — like anomalies, they never flip AllOK.
	StallMs    float64 `json:"stall_ms,omitempty"`
	StallCount int     `json:"stall_count,omitempty"`
	MaxGapMs   float64 `json:"max_gap_ms,omitempty"`

	// Detailed request results
	Reqs []*RequestResult `json:"reqs"`

	// Anomalies detected for this point (early stop, degenerate repetition,
	// stalls, …). Rendered by the frontend as warnings on the record rows —
	// the numbers may still be usable, so these never flip AllOK.
	Anomalies []AnomalyInfo `json:"anomalies,omitempty"`

	// Metadata
	TotalS float64 `json:"total_ms"` // Total elapsed time for the point (ms)
	Err    string  `json:"err,omitempty"`
}

// RequestResult holds the timing and usage data from a single request
type RequestResult struct {
	ReqI         int     `json:"req_i"`
	PromptTokens int     `json:"prompt_tokens"`
	OutTokens    int     `json:"out_tokens"`
	TTFT         float64 `json:"ttft_ms"`
	DecodeWindow float64 `json:"decode_window_ms"`
	DecodeSpeed  float64 `json:"decode_tok_s"`

	// Net-caliber decode figures (conc=1 only, see Point.DecodeTokSAdj).
	// DecodeWindowAdj is the gap-corrected window: every inter-block gap
	// contributes at most decodeGapCapS to it, so transport/scheduling stalls
	// beyond the cap stop dragging the window. DecodeSpeedAdj is the net rate
	// out_tokens ÷ corrected window.
	DecodeWindowAdj float64 `json:"decode_window_adj_ms,omitempty"`
	DecodeSpeedAdj  float64 `json:"decode_tok_s_adj,omitempty"`
	// Stall diagnostics: longest single inter-block gap, cumulative stall time
	// (gaps ≥ stallThresholdS) and their count.
	MaxGapMs   float64 `json:"max_gap_ms,omitempty"`
	StallMs    float64 `json:"stall_ms,omitempty"`
	StallCount int     `json:"stall_count,omitempty"`

	// Cache-hit accounting (LLM-SPEED _cache_hit_from_usage): gateway-reported
	// cached prompt tokens when the usage block exposes them; CacheReported is
	// false when the gateway omits cache info entirely.
	CacheHit      int  `json:"cache_hit,omitempty"`
	CacheReported bool `json:"cache_reported,omitempty"`

	FinishReason string `json:"finish_reason"`
	// HTTPStatus records the gateway's HTTP status when the request failed at
	// the transport level (0 = no HTTP response). The matrix's fatal-error
	// breaker classifies on it: a 4xx rejection (bad model id, bad auth) will
	// not fix itself by running the remaining points.
	HTTPStatus int     `json:"http_status,omitempty"`
	Err        string  `json:"err,omitempty"`
	UsageReal  bool    `json:"usage_real"`
	StartAbs   float64 `json:"start_abs"`
	FirstAbs   float64 `json:"first_abs"`
	LastAbs    float64 `json:"last_abs"`
	Preview    string  `json:"preview,omitempty"`

	// Forensic artifact references (see payload_store.go): PayloadSHA256 is
	// the sha256 of the exact wire body sent (content-addressed blob under
	// <artifact root>/payloads/), ResponsePath the artifact-root-relative path
	// of the assembled response record. Both empty when artifact persistence
	// is disabled or the write failed.
	PayloadSHA256 string `json:"payload_sha256,omitempty"`
	ResponsePath  string `json:"response_path,omitempty"`
}

// RunSummary represents a high-level summary of a benchmark run
type RunSummary struct {
	RunID        string  `json:"run_id"`
	StartedAt    float64 `json:"started_at"`
	FinishedAt   float64 `json:"finished_at"`
	Model        string  `json:"model"`
	Scenario     string  `json:"scenario"`
	Points       int     `json:"points"`
	AllOK        bool    `json:"all_ok"`
	AvgDecode    float64 `json:"avg_decode_tok_s"`
	AvgPrefill   float64 `json:"avg_prefill_tok_s"`
	BaseURL      string  `json:"base_url"`
	ProviderName string  `json:"provider_name"`
	ProviderKind string  `json:"provider_kind"`
	Status       string  `json:"status"`
	ModelID      string  `json:"model_id"`
	Note         string  `json:"note"`
	// Meta 是 run 级自由键值属性（engine/gpu/量化…）；无属性时省略。
	Meta         map[string]string `json:"meta,omitempty"`
}

// Config represents the configuration for a benchmark run
type Config struct {
	Models        []string `json:"models"`
	Scenarios     []string `json:"scenarios"`
	Contexts      []int    `json:"contexts"`
	Concurrencies []int    `json:"concurrencies"`
	Repeats       int      `json:"repeats"`
	MaxTokens     int      `json:"max_tokens"`
	// Temperature is sent verbatim when >= 0 (0 = explicit deterministic
	// sampling); a negative value omits the field so the gateway default applies.
	Temperature float64 `json:"temperature"`
	CacheMode   string  `json:"cache"`
	ReplyMode   string  `json:"reply_mode"`
	// CorpusDir points at a directory of real corpus material with
	// per-scenario subdirectories (creative/, code/, ...). Empty keeps the
	// built-in synthetic filler streams.
	CorpusDir string `json:"corpus_dir"`
	// Thinking mirrors LLM-SPEED's vocabulary: "auto" (default) sends nothing
	// and follows the server default; "enabled"/"disabled" toggle the
	// reasoning stream via chat_template_kwargs.enable_thinking.
	Thinking   string `json:"thinking"`
	GatewayURL string `json:"gateway_url"`
	TimeoutS   int    `json:"timeout_s"`
	// AutoRecheck opts this run into server-side corrected re-measurement: once
	// it settles, the server re-measures its dirty tiers pass after pass until
	// clean or a guard stops the chain, independent of any open browser tab.
	AutoRecheck bool `json:"auto_recheck,omitempty"`
}
