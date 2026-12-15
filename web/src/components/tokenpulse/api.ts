// API Service for TokenPulse Frontend
// Integrates with Go backend API endpoints

import { formatTps } from './format'

/** Wire shape of models.RunSummary (GET /api/runs items, run detail summary). */
export interface ApiRun {
  run_id: string
  started_at: number
  finished_at: number
  model: string
  scenario: string
  points: number
  all_ok: boolean
  avg_decode_tok_s: number
  avg_prefill_tok_s: number
  base_url: string
  provider_name: string
  provider_kind: string
  status: string
  model_id: string
  note: string
  /** Run 级自由键值属性（engine/gpu/量化…）；无属性时省略。 */
  meta?: Record<string, string>
}

/** Wire shape of models.Config (POST /api/runs body, run detail config). */
export interface ApiConfig {
  models: string[]
  scenarios: string[]
  contexts: number[]
  concurrencies: number[]
  repeats: number
  max_tokens: number
  temperature: number
  cache: string
  reply_mode: string
  corpus_dir?: string
  thinking?: string
  gateway_url: string
  timeout_s: number
}

/** Wire shape of models.RequestResult (one entry of ApiPoint.reqs). */
export interface ApiRequestResult {
  req_i: number
  prompt_tokens: number
  out_tokens: number
  ttft_ms: number
  decode_window_ms: number
  decode_tok_s: number
  /** Gap-corrected decode window (ms): every inter-block gap capped at 1s.
   *  conc=1 only; absent/0 under a concurrent batch or legacy archives. */
  decode_window_adj_ms?: number
  /** Net decode speed = out_tokens ÷ corrected window. conc=1 only. */
  decode_tok_s_adj?: number
  /** Longest single inter-block gap (ms), cumulative stall time (ms) and its
   *  count (gaps ≥ 0.5s). Advisory diagnostics, never flip all_ok. */
  max_gap_ms?: number
  stall_ms?: number
  stall_count?: number
  finish_reason: string
  err?: string
  usage_real: boolean
  start_abs: number
  first_abs: number
  last_abs: number
  preview?: string
  /** Forensic artifact references (server data dir relative): sha256 of the
   *  exact wire body sent, and the path of the assembled response record.
   *  Absent when artifact persistence was disabled or the write failed. */
  payload_sha256?: string
  response_path?: string
}

/** Wire shape of models.AnomalyInfo (an entry of ApiPoint.anomalies). */
export interface ApiAnomaly {
  type: string
  label: string
  message: string
  severity: 'warning' | 'error'
  details?: Record<string, unknown>
  is_retryable: boolean
}

/** Wire shape of models.Point. Keys are snake_case because they come straight
 *  from the Go json tags — a PascalCase field here reads as undefined. */
export interface ApiPoint {
  model: string
  scenario: string
  ctx: number
  conc: number
  rep: number
  all_ok: boolean
  prompt_tokens: number
  ttft_ms: number
  /** Gross prefill speed: prompt tokens ÷ TTFT. */
  prefill_tok_s: number
  /** Net prefill speed: prompt tokens ÷ (TTFT − RTT), deduction capped at
   *  half of TTFT. Absent/0 when the RTT probe failed — fall back to
   *  prefill_tok_s. */
  prefill_net_tok_s?: number
  /** Mean gateway-reported cached prompt tokens across the requests that
   *  reported them; 0/absent when the gateway reports no cache info. */
  cache_hit?: number
  /** Prefill rate over the *uncached* remainder (net caliber). Absent when
   *  no cache info was reported. */
  prefill_uncached_tok_s?: number
  /** Construction coefficient (chars/token) used to size this point's filler. */
  calib_cpt?: number
  /** Provenance of the coefficient: prior / probe / run. */
  calib_src?: string
  /** Filler scale applied (corrected re-measurement); absent = none. */
  ctx_scale?: number
  /** User-initiated re-measurements merged over this point in place;
   *  absent/0 = none. Superseded values archived server-side. */
  revision?: number
  /** Net decode speed: mean of the per-request gap-corrected rates (conc=1
   *  only). Fall back to decode_tok_s. */
  decode_tok_s_adj?: number
  /** Decode total time = Σ per-request decode windows (ms). */
  decode_time_ms?: number
  /** RTT baseline (ms) behind the net figures, quoted in tooltips. */
  rtt_ms?: number
  /** Stall diagnostics (conc=1): cumulative stall time (ms), count and the
   *  single longest gap (ms). */
  stall_ms?: number
  stall_count?: number
  max_gap_ms?: number
  /** Σout_tokens / Σdecode_window (raw windows, stalls included). */
  decode_tok_s: number
  reqs: ApiRequestResult[]
  total_ms: number
  err?: string
  /** Detector findings for this point (early stop, stalls, …). Advisory —
   *  the row can be ok and still carry them. */
  anomalies?: ApiAnomaly[]
}

export interface ApiRunDetail {
  run_id: string
  status: string
  config: ApiConfig
  summary: ApiRun
  points: ApiPoint[]
  started_at: number
  finished_at: number
}

export interface StartRunRequest {
  models: string[]
  scenarios: string[]
  contexts: number[]
  concurrencies: number[]
  repeats: number
  max_tokens: number
  temperature: number
  reply_mode: string
  thinking: string
  gateway_url: string
  api_key: string
  auto_recheck?: boolean
}

export interface ApiRunGroup {
  id: string
  name: string
  run_ids: string[]
}

/**
 * readErrorDetail pulls the human-readable reason out of a failed response.
 *
 * The backend reports problems as {"error": "..."}; anything else (a proxy's
 * HTML page, an empty body) falls back to the raw text so no information is
 * lost. Never throws: this runs on an error path, where a second failure would
 * replace the one the caller is trying to report.
 */
async function readErrorDetail(response: Response): Promise<string> {
  let text = ''
  try {
    text = await response.text()
  } catch {
    return `HTTP ${response.status}`
  }
  if (!text) return `HTTP ${response.status}`
  try {
    const parsed: unknown = JSON.parse(text)
    if (parsed && typeof parsed === 'object' && 'error' in parsed) {
      const err = (parsed as { error: unknown }).error
      if (typeof err === 'string' && err) return err
    }
  } catch {
    // Not JSON — fall through to the raw text.
  }
  return text
}

class ApiService {
  private baseUrl: string

  constructor(baseUrl: string = '/api') {
    this.baseUrl = baseUrl
  }

  // ===== Run groups (persisted in the backend) =====
  async listGroups(): Promise<ApiRunGroup[]> {
    const response = await fetch(`${this.baseUrl}/groups`)
    if (!response.ok) throw new Error(`List groups failed: ${response.status}`)
    return response.json()
  }

  async createGroup(name: string, runIds: string[] = []): Promise<ApiRunGroup> {
    const response = await fetch(`${this.baseUrl}/groups`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name, run_ids: runIds }),
    })
    if (!response.ok) throw new Error(`Create group failed: ${response.status}`)
    return response.json()
  }

  async updateGroup(
    id: string,
    updates: { name?: string; run_ids?: string[] },
  ): Promise<ApiRunGroup> {
    const response = await fetch(`${this.baseUrl}/groups/${encodeURIComponent(id)}`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(updates),
    })
    if (!response.ok) throw new Error(`Update group failed: ${response.status}`)
    return response.json()
  }

  async deleteGroup(id: string): Promise<void> {
    const response = await fetch(`${this.baseUrl}/groups/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    })
    if (!response.ok) throw new Error(`Delete group failed: ${response.status}`)
  }

  // Health check
  async health(): Promise<{ status: string; version: string }> {
    const response = await fetch(`${this.baseUrl}/health`)
    if (!response.ok) throw new Error(`Health check failed: ${response.status}`)
    return response.json()
  }

  // List runs with pagination and filtering
  async listRuns(params?: { limit?: number; offset?: number; status?: string }): Promise<{
    runs: ApiRun[]
    total: number
    limit: number
    offset: number
  }> {
    const query = new URLSearchParams()
    if (params?.limit) query.set('limit', params.limit.toString())
    if (params?.offset) query.set('offset', params.offset.toString())
    if (params?.status) query.set('status', params.status)

    const response = await fetch(`${this.baseUrl}/runs?${query}`)
    if (!response.ok) throw new Error(`List runs failed: ${response.status}`)
    return response.json()
  }

  // Get run details
  async getRun(runId: string): Promise<ApiRunDetail> {
    const response = await fetch(`${this.baseUrl}/runs/${runId}`)
    if (!response.ok) throw new Error(`Get run failed: ${response.status}`)
    return response.json()
  }

  // Start a new run
  async startRun(config: StartRunRequest): Promise<{ run_id: string }> {
    // The backend now returns JSON immediately with run_id
    const response = await fetch(`${this.baseUrl}/runs`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
      },
      body: JSON.stringify(config),
    })

    if (!response.ok) {
      // Surface the server's own message rather than the raw body. A rejected
      // scenario arrives as {"error":"unknown scenario(s): ..."} and printing
      // the whole envelope buries the reason in JSON syntax.
      const detail = await readErrorDetail(response)
      throw new Error(detail || `Start run failed: ${response.status}`)
    }

    // Parse JSON response directly
    return response.json()
  }

  // Stop a running run
  async stopRun(runId: string): Promise<{ message: string }> {
    const response = await fetch(`${this.baseUrl}/runs/${runId}/stop`, {
      method: 'POST',
    })
    if (!response.ok) throw new Error(`Stop run failed: ${response.status}`)
    return response.json()
  }

  // SSE events stream
  subscribeToEvents(
    runId: string,
    callbacks: {
      onCfg?: (data: any) => void
      onTick?: (data: any) => void
      onStatus?: (data: any) => void
      onPoint?: (data: any) => void
      onPreview?: (data: any) => void
      onStopped?: (data: any) => void
      onFinished?: (data: any) => void
      // Backend "error" event: the engine aborted the run itself (e.g. the
      // fatal-4xx circuit breaker). Distinct from onError, which is a
      // transport-level SSE failure.
      onRunError?: (data: any) => void
      onError?: (error: Error) => void
    },
  ): () => void {
    const eventSource = new EventSource(`${this.baseUrl}/events/${runId}`)

    // NOTE: The Go backend streams raw `data: {...}` frames WITHOUT an `event:`
    // field, so the browser EventSource delivers every frame as a generic
    // `message` event. Named listeners ('cfg'/'tick'/...) would never fire.
    // We therefore dispatch on the `type` field inside each JSON payload.
    const dispatch = (data: any) => {
      switch (data.type) {
        case 'cfg':
          callbacks.onCfg?.(data.cfg ?? data)
          break
        case 'tick':
          callbacks.onTick?.(data)
          break
        case 'status':
          callbacks.onStatus?.(data)
          break
        case 'point':
          callbacks.onPoint?.(data)
          break
        case 'preview':
          callbacks.onPreview?.(data)
          break
        case 'stopped':
          callbacks.onStopped?.(data)
          break
        case 'error':
          callbacks.onRunError?.(data)
          break
        case 'finished':
          callbacks.onFinished?.(data)
          eventSource.close()
          break
        default:
          // Contract guard: unknown SSE types are loud, never silently dropped
          // (bare data: frames give the browser no native routing, so the
          // type switch above is the whole protocol — see DESIGN.md §7/§10.4).
          console.warn('[tokenpulse] unknown SSE event type:', (data as { type?: string }).type)
          break
      }
    }

    eventSource.onmessage = (event) => {
      try {
        dispatch(JSON.parse(event.data))
      } catch {
        callbacks.onError?.(new Error(`Failed to parse SSE event: ${event.data}`))
      }
    }

    // Also support named `event:` frames if the backend adds them later.
    eventSource.addEventListener('cfg', (event) => dispatch(JSON.parse(event.data)))
    eventSource.addEventListener('tick', (event) => dispatch(JSON.parse(event.data)))
    eventSource.addEventListener('status', (event) => dispatch(JSON.parse(event.data)))
    eventSource.addEventListener('point', (event) => dispatch(JSON.parse(event.data)))
    eventSource.addEventListener('preview', (event) => dispatch(JSON.parse(event.data)))
    eventSource.addEventListener('stopped', (event) => dispatch(JSON.parse(event.data)))
    eventSource.addEventListener('finished', (event) => dispatch(JSON.parse(event.data)))
    // NOTE: no addEventListener('error') — EventSource's own 'error' event is
    // the connection-failure event (its data is not JSON), and the backend
    // sends run-error frames as plain `data:` messages handled in dispatch().

    eventSource.onerror = (error) => {
      callbacks.onError?.(new Error(`SSE connection error: ${error}`))
      eventSource.close()
    }

    // Return cleanup function
    return () => {
      eventSource.close()
    }
  }
}

// Singleton instance
export const api = new ApiService()

// Helper functions to convert API data to frontend format

/** One row of the results / compare tables and the live token stream.
 *  Durations are milliseconds, matching the backend's *_ms fields. */
export interface BenchRow {
  /** Scenario id ('creative' | 'code'). Required to tell rows apart when a
   *  single run covers several scenarios — the backend emits one point per
   *  (model, scenario, ctx, conc, rep), so len+rep alone are ambiguous. */
  scenario: string
  len: number
  /** Concurrency of the point (needed to address per-request forensic
   *  artifacts: the payload/response endpoints key on the full tuple). */
  conc: number
  /** Per-request results (wire shape of models.RequestResult), including the
   *  forensic artifact references; empty only for legacy archives. */
  reqs: ApiRequestResult[]
  rep: number
  ok: boolean
  promptTokens: number
  ttft: number
  prefill: number
  /** Gross prefill speed (prompt tokens ÷ TTFT). */
  pfillTps: number
  /** Net prefill speed (RTT deducted); 0 falls back to pfillTps. */
  pfillNetTps: number
  /** Mean gateway-reported cached prompt tokens (0 = none reported). */
  cacheHit: number
  /** Prefill speed over the uncached remainder; 0 = no cache info reported. */
  pfillUncachedTps: number
  /** Construction coefficient (chars/token) for the point's filler. */
  calibCpt: number
  /** Provenance of the coefficient: prior / probe / run. */
  calibSrc: string
  /** Filler scale applied (corrected re-measurement); 0 = none. */
  ctxScale: number
  /** RTT baseline in ms behind the net figures (0 = probe failed). */
  rttMs: number
  dec: number
  /** Raw decode speed: Σout_tokens ÷ Σdecode windows. */
  decTps: number
  /** Net decode speed (gap-corrected); 0 falls back to decTps. */
  decTpsAdj: number
  /** Whether gap correction changed the reading (drives the * marker). */
  gapCorrected: boolean
  /** Decode total time = Σ decode windows (ms). */
  decTime: number
  /** Decode net time = out ÷ net decode speed (ms); 0 without a net rate. */
  netTime: number
  /** Stall diagnostics (conc=1): cumulative stall ms, count, longest gap ms. */
  stallMs: number
  stallCount: number
  maxGapMs: number
  /** finish_reason of the point's requests: 'length' when any request was
   *  capped at max_tokens — the status column surfaces a 截断 badge for it. */
  finish_reason: string
  out: number
  total: number
  preview: string
  err: string
  anomalies: ApiAnomaly[]
  /** Wall-clock window of this point's requests (Unix seconds): earliest
   *  start_abs, latest last_abs. Scenario table headers derive their start
   *  time and total duration from these (same aggregation the run detail's
   *  scenario_spans uses). */
  startAbs: number
  lastAbs: number
  /** Latest first-token time (Unix seconds, 0 when none streamed): the
   *  fallback end for attempts that died before completing (400 rejects). */
  firstAbs: number
  /** User-initiated re-measurements merged over this point in place; 0 = none.
   *  Superseded values are archived server-side (point_revisions). */
  revision: number
}

/** Map a backend point (SSE `point` event or GET /api/runs/:id) to a BenchRow.
 *
 *  Single source of truth for that mapping: both the live stream and the
 *  detail fetch produce models.Point, so they must agree.
 *  `out` sums every concurrent request — the backend computes
 *  decode_tok_s as Σout_tokens / Σdecode_window, so only the sum turns back
 *  into a correct decode duration.
 */
/** The context-tier deviation tag describes the row's tier label, so it
 *  renders beside the length figure in the 上下文 column instead of sitting in
 *  the status pile with the decode/output guards. Status shows the rest. */
export function ctxDevAnomaly(r: BenchRow): ApiAnomaly | undefined {
  return (r.anomalies || []).find((a) => a.type === 'ctx_deviation')
}

/** Rows whose context tier is marked off: deviation / overflow / legacy
 *  auto-correct provenance. These are the rows the user may re-measure once
 *  the run has ended — the ledger then holds this run's observations (including
 *  the token count a rejected build reported), so the re-measure converges. */
export function ctxShortAnomaly(r: BenchRow): ApiAnomaly | undefined {
  return (r.anomalies || []).find((a) => a.type === 'ctx_short')
}

export function ctxMarked(r: BenchRow): boolean {
  return (r.anomalies || []).some(
    (a) =>
      a.type === 'ctx_deviation' ||
      a.type === 'ctx_short' ||
      a.type === 'ctx_overflow' ||
      a.type === 'ctx_retry'
  )
}

/** Round count for a row: the tier's test count per the user's definition —
 *  repeats required by the config enumerate 0…N-1, and each in-place
 *  re-measure merge adds +1. */
export function roundCount(r: BenchRow): number {
  return r.rep + r.revision
}

/** Anomalies for the status column: everything except the tier-label tags
 *  (deviation / short), which render beside the length figure in the 上下文
 *  column so the tier story reads in one place. */
export function statusAnomalies(r: BenchRow): ApiAnomaly[] {
  return (r.anomalies || []).filter(
    (a) => a.type !== 'ctx_deviation' && a.type !== 'ctx_short'
  )
}

export function pointToRow(p: ApiPoint): BenchRow {
  const reqs = p.reqs || []
  const out = reqs.reduce((s, r) => s + (r.out_tokens || 0), 0)
  const errReq = reqs.find((r) => r.err)
  const decTpsAdj = p.decode_tok_s_adj || 0

  // Wall-clock window of the point's requests: earliest start, latest finish.
  let startAbs = 0
  let lastAbs = 0
  let firstAbs = 0
  for (const r of reqs) {
    if (r.start_abs > 0 && (startAbs === 0 || r.start_abs < startAbs)) startAbs = r.start_abs
    if (r.last_abs > lastAbs) lastAbs = r.last_abs
    if (r.first_abs > firstAbs) firstAbs = r.first_abs
  }

  return {
    startAbs,
    lastAbs,
    firstAbs,
    revision: p.revision || 0,
    scenario: p.scenario || '',
    len: p.ctx,
    conc: p.conc || 1,
    reqs,
    rep: p.rep,
    ok: !!p.all_ok,
    promptTokens: p.prompt_tokens || 0,
    ttft: p.ttft_ms || 0,
    prefill: p.prefill_tok_s ? ((p.prompt_tokens || 0) / p.prefill_tok_s) * 1000 : 0,
    pfillTps: p.prefill_tok_s || 0,
    pfillNetTps: p.prefill_net_tok_s || 0,
    cacheHit: p.cache_hit || 0,
    pfillUncachedTps: p.prefill_uncached_tok_s || 0,
    calibCpt: p.calib_cpt || 0,
    calibSrc: p.calib_src || '',
    ctxScale: p.ctx_scale || 0,
    rttMs: p.rtt_ms || 0,
    dec: p.decode_tok_s ? (out / p.decode_tok_s) * 1000 : 0,
    decTps: p.decode_tok_s || 0,
    decTpsAdj,
    // Gap correction changed the reading ⇔ the two rates display differently
    // after rounding. Float noise alone must not raise the * marker: when no
    // gap exceeded the 1s cap the net and raw rates are equal by construction,
    // and legacy archives without the adj field simply fall back everywhere.
    gapCorrected: !!(
      decTpsAdj &&
      p.decode_tok_s &&
      formatTps(decTpsAdj) !== formatTps(p.decode_tok_s)
    ),
    // Σ decode windows: the persisted figure when present, the out ÷ rate
    // back-derivation as the legacy-archive fallback (identical at conc=1).
    decTime: p.decode_time_ms || (p.decode_tok_s ? (out / p.decode_tok_s) * 1000 : 0),
    netTime: decTpsAdj && out ? (out / decTpsAdj) * 1000 : 0,
    stallMs: p.stall_ms || 0,
    stallCount: p.stall_count || 0,
    maxGapMs: p.max_gap_ms || 0,
    out,
    total: p.total_ms || 0,
    preview: reqs[0]?.preview || '',
    err: errReq?.err || p.err || '',
    anomalies: p.anomalies || [],
    // Truncation visibility: the point hit max_tokens when any of its
    // requests ended with finish_reason=length. Repeats/concurrency can mix
    // stop and length; one truncated request means the budget capped this
    // tier's reading, which is what the status badge surfaces.
    finish_reason: reqs.some((r) => r.finish_reason === 'length')
      ? 'length'
      : reqs.find((r) => r.finish_reason)?.finish_reason || '',
  }
}

export function convertStartRunRequest(sel: any, provider: any): StartRunRequest {
  return {
    models: [sel.modelId],
    scenarios: sel.scenarios?.length ? [...sel.scenarios] : ['creative'],
    contexts: sel.lengths,
    concurrencies: [1],
    repeats: sel.repeats,
    max_tokens: sel.maxTokens,
    // LLM-SPEED parity: no user-facing knob, deterministic sampling fixed.
    temperature: 0,
    reply_mode: sel.replyMode || 'free',
    // corpus_dir omitted on purpose: the corpus compiled into the binary
    // (embedded) is the default; the backend field stays for old configs.
    thinking: sel.thinking || 'auto',
    gateway_url: provider.baseUrl,
    api_key: provider.apiKey || '',
    // Server drives the corrected re-measure chain once this run settles.
    auto_recheck: !!sel.autoRecheck,
  }
}
