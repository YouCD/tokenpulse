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
	PrefillTokS  float64 `json:"prefill_tok_s"` // PromptTokens / TTFTS
	DecodeTokS   float64 `json:"decode_tok_s"`  // Σout_tokens / Σdecode_window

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
	FinishReason string  `json:"finish_reason"`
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
}

// Config represents the configuration for a benchmark run
type Config struct {
	Models        []string `json:"models"`
	Scenarios     []string `json:"scenarios"`
	Contexts      []int    `json:"contexts"`
	Concurrencies []int    `json:"concurrencies"`
	Repeats       int      `json:"repeats"`
	MaxTokens     int      `json:"max_tokens"`
	Temperature   float64  `json:"temperature"`
	CacheMode     string   `json:"cache"`
	ReplyMode     string   `json:"reply_mode"`
	GatewayURL    string   `json:"gateway_url"`
	TimeoutS      int      `json:"timeout_s"`
}
