// Live-run engine: the `live` telemetry state, SSE event subscription, and
// start/stop of a benchmark run. Extracted from App.vue so the shell only
// wires views together.
//
// UNITS: durations from the backend are milliseconds (ttft_ms / *_ms).
import { ref, computed, onUnmounted } from 'vue'
import { ElMessage } from 'element-plus'
import { api, pointToRow, convertStartRunRequest } from '../api'
import { useTokenPulseStore, type Provider, type Run, type Selection } from '../store'

/** Per-request context info the canvas / stream panels read while running. */
export interface LiveCur {
  len: number
  rep: number
  estPf: number
  estTotal: number
  wallT0: number
  scenario?: string
}

/** All live telemetry state for the currently-running (or last) run. */
export interface LiveState {
  active: boolean
  cancelled: boolean
  finalized: boolean
  config: any
  preview: string
  run: Run | null
  cur: LiveCur | null
  points: Array<{ t: number; n: number }>
  tokens: number
  ttft: number
  speed: number
  phase: string
  done: number
  total: number
  wallT0: number
  buf: string
  lastTokUi: number
  lastSpdUi: number
  controller: AbortController | null
  sig: AbortSignal | null
  firstErr: boolean
  /** Latest engine status lines (probe / calibration), newest last. */
  statusMsgs: string[]
  /** Source run id while the live run is a hidden re-measure; null otherwise.
   *  RecordsPanel keeps showing the source run's table during a re-measure
   *  and turns the target tier's ↻ into a spinner instead of blanking. */
  recheckSrc: string | null
}

export function useLiveRun() {
  const store = useTokenPulseStore()

  const live = ref<LiveState>({
    active: false,
    cancelled: false,
    finalized: false,
    config: null,
    preview: '',
    run: null,
    cur: null,
    points: [],
    tokens: 0,
    ttft: 0,
    speed: 0,
    phase: '准备',
    done: 0,
    total: 0,
    wallT0: Date.now(),
    buf: '',
    lastTokUi: 0,
    lastSpdUi: 0,
    controller: null,
    sig: null,
    firstErr: false,
    statusMsgs: [],
    recheckSrc: null,
  })

  // Single source of truth for “is a run live”: the local live state every
  // handler (start/stop/SSE) mutates. The store copy was never written by
  // anyone, so a guard reading it made the stop button a silent no-op.
  const liveActive = computed(() => live.value.active)
  const liveRunId = computed(() => store.liveRun.id)
  const liveTime = ref(0)

  /** Called when the backend reports finished/stopped, so the caller can
   *  refresh the persisted run list (wired by App to useRunsData.loadRuns). */
  let onRunSettled: (() => Promise<void> | void) | null = null
  function setOnRunSettled(fn: (() => Promise<void> | void) | null) {
    onRunSettled = fn
  }

  /** Swap the SSE placeholder for the persisted record WITHOUT losing rows.
   *  The list object carries rows: [] until hydrateRun's async fetch lands,
   *  and RecordsPanel's multi-scenario filter drops empty tables outright —
   *  a bare swap therefore makes the records table vanish at settle (and the
   *  single-scenario view collapses to a 暂无数据 skeleton). Carrying the
   *  streamed rows over keeps the panel populated; hydrate overwrites with
   *  the authoritative rows afterwards. A hidden re-measure run is absent
   *  from the list: drop the placeholder so records fall back to the source
   *  run, whose rows carry the merged numbers. */
  /** Gap recovery from the REST detail API — the client half of the hub's
   *  delivery contract (see internal/server/events.go: the fan-out is
   *  best-effort, a slow subscriber loses events and the client reconciles
   *  gaps from the detail API). The streamed rows can therefore be missing
   *  points the backend did persist (the 11/12 incident: the last point
   *  event was lost, so the monitor chips, progress and the records table
   *  froze without it while the run was actually 12/12 in the database).
   *  Adopt the persisted points as the authoritative rows at settle. */
  async function reconcileRowsFromDetail(runId: string) {
    try {
      const res = await fetch(`/api/runs/${runId}`)
      if (!res.ok) return
      const d = await res.json()
      const rows = (d.points || []).map(pointToRow)
      if (!rows.length) return
      const run = live.value.run
      if (run && run.id === runId) {
        run.rows = rows
        live.value.done = rows.length
      }
    } catch (e) {
      console.error('Settle reconcile failed:', e)
    }
  }

  /** Transport-level settle recovery: read the run's persisted state and,
   *  when it already ended, adopt its rows/status so a dead SSE connection
   *  never freezes the monitor on a partial picture. Returns true when the
   *  run is terminal (nothing left to stream). */
  async function settleFromDetail(runId: string): Promise<boolean> {
    let d: any = null
    try {
      const res = await fetch(`/api/runs/${runId}`)
      if (!res.ok) return false
      d = await res.json()
    } catch {
      return false
    }
    if (d.status !== 'completed' && d.status !== 'stopped') return false
    live.value.active = false
    live.value.finalized = true
    if (live.value.run) live.value.run.status = d.status === 'completed' ? 'done' : 'cancelled'
    store.updateLiveRun({ id: null })
    swapToPersisted(runId)
    await reconcileRowsFromDetail(runId)
    void onRunSettled?.()
    return true
  }

  function swapToPersisted(runId: string) {
    // The re-measure is over by the time we settle: drop the source marker so
    // the records table falls back to the (merged) source rows and the row
    // spinners clear.
    live.value.recheckSrc = null
    const persisted = store.runs.find((r) => r.id === runId)
    if (!persisted) {
      live.value.run = null
      return
    }
    live.value.run = persisted.rows?.length
      ? persisted
      : { ...persisted, rows: (live.value.run?.rows || []).slice() }
  }

  // SSE event subscription for backend API
  let eventSubscription: (() => void) | null = null
  // Tracks the last tick's (ctx, req) key so we can restart the live chart
  // when a new request / context tier begins.
  let lastTickKey: string | null = null
  // Consecutive SSE transport failures for the current subscription: a blip
  // resubscribes, a run that keeps refusing the stream gives up after a cap.
  let sseErrorRetries = 0

  /** Reset the live state for a brand-new run (called on startTest and on
   *  reattach), so no leftovers of the previous run leak into the panels. */
  function resetLiveForNewRun() {
    live.value.run = null
    live.value.recheckSrc = null
    live.value.config = null
    live.value.preview = ''
    live.value.points = []
    live.value.ttft = 0
    live.value.speed = 0
    live.value.tokens = 0
    live.value.done = 0
    live.value.wallT0 = Date.now()
    live.value.firstErr = false
    lastTickKey = null
  }

  function startEventSubscription(runId: string) {
    eventSubscription = api.subscribeToEvents(runId, {
      onCfg: (data) => {
        // The backend wraps the config under data.cfg: {type, started_at, cfg}.
        // A successful (re)subscription also clears the transport-failure
        // retry budget from a previous blip.
        sseErrorRetries = 0
        live.value.config = data.cfg || data
        live.value.preview = ''
        live.value.statusMsgs = []
        live.value.points = []
        live.value.wallT0 = Date.now()
        lastTickKey = null
      },
      onTick: (data) => {
        // Backend sends: {type, model, scenario, ctx, conc, req, phase, tokens, speed, ttft_ms, elapsed_ms}

        // New request / context tier: restart the live chart from zero so each
        // tier gets its own timeline instead of accumulating the previous one.
        const tickKey = `${data.ctx ?? ''}:${data.req ?? ''}`
        if (lastTickKey !== null && tickKey !== lastTickKey) {
          live.value.points = []
          live.value.ttft = 0
          live.value.speed = 0
          live.value.tokens = 0
          live.value.wallT0 = Date.now()
        }
        lastTickKey = tickKey

        live.value.ttft = data.ttft_ms || 0 // milliseconds
        // "first_token" ticks carry only the TTFT (emitted the moment the first
        // token arrives); don't clobber speed/tokens/progress with their zeros.
        const isFirstToken = data.phase === 'first_token'
        live.value.phase = isFirstToken ? '首 token' : data.phase || '准备'
        if (!isFirstToken) {
          live.value.speed = data.speed || 0
          live.value.tokens = data.tokens || 0
          live.value.done = (data.req || 0) + 1
        }

        // scenario carries the tier the current request belongs to, so the
        // preview header can name it during a multi-scenario run.
        live.value.cur = {
          len: data.ctx || 0,
          rep: 0,
          estPf: 0,
          estTotal: 0,
          wallT0: Date.now(),
          scenario: data.scenario || '',
        }
      },
      onStatus: (data) => {
        if (data.msg && data.msg.includes('RTT')) {
          live.value.phase = '校准中'
        }
        // Engine status lines (density probe, calibration drift, cap
        // detection) surface in the monitor instead of being dropped.
        if (data.msg) {
          live.value.statusMsgs = [...live.value.statusMsgs, String(data.msg)].slice(-3)
        }
      },
      onPoint: (data) => {
        // Same mapping as the detail fetch — pointToRow is the single source.
        const point = data.point || data
        const row = pointToRow(point)

        // Initialize run if it doesn't exist
        if (!live.value.run) {
          // Convert backend cfg (contexts/repeats/max_tokens) into the frontend
          // Run.config format (lengths/repeats/maxTokens) so the progress bar works.
          const cfg = live.value.config || {}
          live.value.run = {
            // The BACKEND run id, not a local Date.now() placeholder: the
            // forensic-artifact endpoints (request-payload / request-response)
            // key on it, and the drawer is reachable from this panel while the
            // run is still executing — a local id matches neither the server's
            // runners map (keyed by the real id) nor the database (rows land
            // only at settle), so every download 404'd mid-run. runId is the
            // subscription's own parameter, always the backend id here.
            id: runId,
            name: '测速运行',
            providerKind: 'openai',
            color: '#22d3ee',
            providerName: cfg.providerName || '—',
            baseUrl: cfg.baseUrl || '—',
            note: '',
            // 运行中的 run 还没有属性（属性是测完在详情页加的）；占位保持
            // Run 形状完整，hydrate 后被后端值覆盖。
            meta: {},
            createdAt: Date.now(),
            status: 'running',
            modelId: point.model || cfg.models?.[0] || '',
            // A run just created from the SSE config has no user correction yet,
            // so the backend value doubles as the baseline isAnnotated compares to.
            backendModelId: point.model || cfg.models?.[0] || '',
            config: {
              lengths: cfg.contexts || [],
              // Needed by the progress chips / per-scenario tables: without it
              // a multi-scenario run looks single-scenario and the chips lose
              // their 写作/开发 prefixes.
              scenarios: cfg.scenarios || [],
              repeats: cfg.repeats || 1,
              maxTokens: cfg.max_tokens || 0,
            },
            rows: [],
          }
        }

        // Add row to run (guard against duplicates when reconnecting: a point
        // may already exist from the detail backfill). len+rep is not unique
        // in a multi-scenario run — the backend emits one point per
        // (scenario, ctx, conc, rep) — so the scenario belongs in the key.
        const run = live.value.run
        if (run) {
          if (
            !run.rows.some(
              (r) => r.len === row.len && r.rep === row.rep && r.scenario === row.scenario,
            )
          ) {
            run.rows.push(row)
          }
          live.value.done = run.rows.length
        }
      },
      onPreview: (data) => {
        // Real-time streaming preview of the model's output
        live.value.preview = data.preview || ''
        live.value.phase = 'decode'
        // Feed the live chart: cumulative approximate token count vs elapsed ms.
        // The /4 chars-per-token estimate matches the backend's fallback heuristic.
        const t = Date.now() - live.value.wallT0
        const n = Math.ceil((data.preview || '').length / 4)
        const pts = live.value.points
        if (!pts.length || pts[pts.length - 1].n !== n) {
          pts.push({ t, n })
          if (pts.length > 4000) pts.splice(0, pts.length - 4000)
        }
      },
      onRunError: (data) => {
        // The engine aborted the run itself (fatal-4xx circuit breaker: the
        // gateway rejects every request — bad model id / auth). Record the
        // message so onFinished doesn't toast "任务完成" right after.
        live.value.firstErr = true
        ElMessage.error(data?.msg || '测速任务被中止')
      },
      onStopped: async () => {
        live.value.active = false
        live.value.cancelled = true
        // The live run object stays the records panel's source until reload;
        // without this its status stays 'running' and the re-measure entries
        // (gated on run-ended) stay hidden until a page refresh.
        if (live.value.run) live.value.run.status = 'cancelled'
        store.updateLiveRun({ id: null })
        if (eventSubscription) {
          eventSubscription()
          eventSubscription = null
        }
        try {
          await onRunSettled?.()
        } catch {
          /* list refresh is best-effort */
        }
        schedulePostSettleRefresh()
        // Swap the SSE placeholder for the persisted record (real run name /
        // status) once the refreshed list contains it, so the records header
        // stops showing the live 测速运行 placeholder after the end.
        // Hidden re-measure runs are absent from the list: swapToPersisted
        // drops the placeholder so records fall back to the source run.
        swapToPersisted(runId)
        // Authoritative rows: see onFinished — a lost point event must not
        // leave a hole in the records table after a stop.
        await reconcileRowsFromDetail(runId)
        ElMessage.info('测速任务已停止')
      },
      onFinished: async () => {
        live.value.active = false
        live.value.finalized = true
        // Same reason as onStopped: flip the live run's status so the
        // end-gated re-measure entries appear without a reload.
        if (live.value.run) live.value.run.status = 'done'
        store.updateLiveRun({ id: null })
        if (eventSubscription) {
          eventSubscription()
          eventSubscription = null
        }
        // The backend persists the run before emitting "finished", so the
        // fresh list now contains it — refresh without a page reload, then
        // swap the placeholder object for the persisted record (same as
        // onStopped) so the header shows the real run name after the end.
        try {
          await onRunSettled?.()
        } catch {
          /* list refresh is best-effort */
        }
        schedulePostSettleRefresh()
        // Read the streamed point count BEFORE the swap drops the placeholder.
        const rowCount = live.value.run?.rows.length || 0
        // Same as onStopped: a hidden re-measure run never appears in the list,
        // so the swap drops the placeholder and lets the source run (merged in
        // place) speak; the streamed rows carry over until hydrate lands.
        swapToPersisted(runId)
        // The swap carries the streamed rows over; if the stream lost any
        // point event along the way, replace them with the persisted points
        // so the chips / progress / records table settle complete.
        await reconcileRowsFromDetail(runId)
        if (live.value.firstErr) {
          // Circuit-breaker abort: the run ended early, "完成" would be a lie.
          ElMessage.error('测速任务已中止，结果仅供参考')
        } else {
          ElMessage.success(`测速任务完成 (${rowCount} 个测试点)`)
        }
      },
      onError: async (error) => {
        console.error('SSE error:', error)
        if (eventSubscription) {
          eventSubscription()
          eventSubscription = null
        }
        // A transport blip must not freeze the monitor on whatever survived
        // the gap: if the run already settled server-side, adopt its rows;
        // otherwise resubscribe (capped) so the live view resumes.
        if (await settleFromDetail(runId)) {
          sseErrorRetries = 0
          return
        }
        sseErrorRetries += 1
        if (sseErrorRetries > 5) {
          ElMessage.error(`连接错误: ${error.message}`)
          live.value.active = false
          store.updateLiveRun({ id: null })
          return
        }
        setTimeout(() => {
          if (live.value.active || store.liveRun.id === runId) startEventSubscription(runId)
        }, 1500)
      },
    })
  }

  function stopEventSubscription() {
    if (eventSubscription) {
      eventSubscription()
      eventSubscription = null
    }
  }

  /** Validate the selection and start a run. Returns false when the user
   *  must fix the selection first (a warning toast is shown). */
  async function startTest(): Promise<boolean> {
    if (liveActive.value) {
      await stopTest()
      return false
    }

    const sel = store.selection
    const provider: Provider | undefined = store.providers.find((p) => p.id === sel.providerId)
    if (!provider) {
      ElMessage.warning('请先添加并选择一个服务商')
      return false
    }
    if (!sel.modelId.trim()) {
      ElMessage.warning('请选择或输入要测试的模型 ID')
      return false
    }
    // Without a scenario the backend would silently coerce the run to
    // "creative" (buildMessages fallback), so an empty selection must be caught here.
    if (!sel.scenarios?.length) {
      ElMessage.warning('至少选择一个测试场景')
      return false
    }
    if (!sel.lengths.length) {
      ElMessage.warning('至少选择一个上下文长度')
      return false
    }

    try {
      const response = await api.startRun(convertStartRunRequest(sel as Selection, provider))
      const runId = response.run_id

      // Clear the previous run's leftovers immediately: 测试记录 must not keep
      // showing the last run's rows while the new one is starting up (the first
      // point can take seconds to arrive).
      resetLiveForNewRun()

      startEventSubscription(runId)

      live.value.active = true
      store.updateLiveRun({ id: runId })
      ElMessage.success(`测速任务已启动 (Run ID: ${runId})`)
      return true
    } catch (error) {
      ElMessage.error(`启动测速失败: ${error instanceof Error ? error.message : String(error)}`)
      return false
    }
  }

  async function stopTest() {
    if (liveActive.value && liveRunId.value) {
      // Optimistic flip: the press must have a visible reaction the instant it
      // happens (button swaps to 开始新测速, monitor freezes), so flip before
      // awaiting and roll back only if the POST actually fails. The backend
      // cancels the run's context on Stop(), so in-flight streams die at once.
      const id = liveRunId.value
      live.value.active = false
      live.value.cancelled = true
      try {
        await api.stopRun(id)
        // Optimistic status flip so the press is visible at once, and keep the
        // SSE subscription alive until the server's 'stopped' event arrives:
        // onStopped is what refreshes the list and swaps the placeholder run
        // for the persisted record. Tearing the subscription down here would
        // leave sidebar/records on the stale running state until a manual
        // refresh — the run stops server-side, the screen just never hears.
        if (live.value.run) live.value.run.status = 'cancelled'
        store.updateLiveRun({ id: null })
        ElMessage.info('测速任务已停止')
      } catch (error) {
        live.value.active = true
        live.value.cancelled = false
        ElMessage.error(`停止测速失败: ${error instanceof Error ? error.message : String(error)}`)
      }
    } else if (liveActive.value) {
      // Fallback for local simulation
      live.value.active = false
      live.value.cancelled = true
      store.updateLiveRun({ id: null })
      ElMessage.info('测速任务已停止')
    }
  }

  // The server-spawned auto re-measure placeholder is inserted just after the
  // finished/stopped event reaches the browser, so the immediate list refresh
  // can still miss it and the screen would declare the run done. A delayed
  // follow-up gives the re-measure discovery (maybeFollowAutoRecheck via
  // /api/rechecks/active) a chance to attach to it — and to the next pass of a
  // multi-pass chain, which the backend needs a second or two to start.
  function schedulePostSettleRefresh() {
    const refresh = onRunSettled
    if (!refresh) return
    setTimeout(() => {
      void Promise.resolve(refresh()).catch(() => {})
    }, 2500)
  }

  // In-flight guards: attachRecheck/reattachRunning are fire-and-forget from
  // several call sites (user recheck buttons, list-refresh follow-ups) and only
  // flip the live state after an await — two concurrent entries would both pass
  // the active/id guards and leak a second SSE subscription. A synchronous flag
  // closes that window; on success the active/id guards take over, on failure
  // the flag clears so a later refresh can retry.
  let reattachInFlight = false
  let recheckAttachInFlight = false

  /** Reattach to a run still executing on the backend after a page refresh.
   *  Backfills completed points via `hydrate` (provided by useRunsData), then
   *  resumes the SSE stream. */
  async function reattachRunning(running: Run, hydrate: (id: string) => Promise<void>) {
    if (live.value.active || liveRunId.value || reattachInFlight) return
    reattachInFlight = true
    try {
      await hydrate(running.id)
      const full = store.runs.find((r) => r.id === running.id) || running
      live.value.run = { ...full, rows: full.rows.slice() }
      live.value.config = null
      live.value.preview = ''
      live.value.points = []
      live.value.ttft = 0
      live.value.speed = 0
      live.value.tokens = 0
      live.value.done = full.rows.length
      live.value.total = (full.config?.lengths?.length || 0) * (full.config?.repeats || 1)
      live.value.wallT0 = Date.now()
      lastTickKey = null
      store.updateLiveRun({ id: running.id })
      live.value.active = true
      startEventSubscription(running.id)
      ElMessage.info(`已重连到进行中的测速任务 (${running.id})`)
    } catch (e) {
      console.error('Reattach failed:', e)
    } finally {
      reattachInFlight = false
    }
  }

  /** Attach live telemetry to a hidden re-measure run. The recheck run never
   *  appears in the run list (recheck_of filter), so after its POST the UI
   *  would otherwise show nothing at all: this puts the monitor into test
   *  state and streams its points. On settle the persisted lookup finds no
   *  hidden run, live.value.run becomes null, and records fall back to the
   *  source run — whose rows have just been merged in place by then.
   *  Returns true when the attach happened, so callers (the auto re-measure
   *  discovery) can announce it without lying on a guarded no-op. */
  async function attachRecheck(runId: string, src?: string | null): Promise<boolean> {
    if (live.value.active || liveRunId.value || recheckAttachInFlight) return false
    recheckAttachInFlight = true
    try {
      const res = await fetch(`/api/runs/${runId}`)
      if (!res.ok) throw new Error(`detail ${res.status}`)
      const d = await res.json()
      const cfg = d.config || {}
      live.value.run = {
        id: runId,
        name: '重测运行',
        color: '',
        providerName: '实测',
        providerKind: 'openai',
        baseUrl: cfg.gateway_url || '',
        modelId: cfg.models?.[0] || '',
        backendModelId: cfg.models?.[0] || '',
        meta: {}, // 占位：重测 run 的属性以 hydrate/annotate 结果为准
        note: '',
        createdAt: Date.now(),
        status: 'running',
        config: {
          lengths: cfg.contexts || [],
          scenarios: cfg.scenarios || [],
          repeats: cfg.repeats || 1,
          maxTokens: cfg.max_tokens || 0,
        },
        rows: [],
      } as Run
      live.value.points = []
      live.value.done = 0
      live.value.total = (cfg.contexts?.length || 0) * (cfg.repeats || 1)
      live.value.wallT0 = Date.now()
      lastTickKey = null
      // Only mark the re-measure source once the attach actually succeeded:
      // a failed fetch must not leave recheckSrc set, or the monitor's
      // persistent 「重测中」 badge would hang on an idle state.
      live.value.recheckSrc = src || null
      store.updateLiveRun({ id: runId })
      live.value.active = true
      startEventSubscription(runId)
      return true
    } catch (e) {
      console.error('attachRecheck failed:', e)
      return false
    } finally {
      recheckAttachInFlight = false
    }
  }

  // Elapsed-time ticker for the nav chip (500ms is plenty for a seconds readout)
  let loopTimer: number | null = null
  function startLoop() {
    loopTimer = window.setInterval(() => {
      if (liveActive.value) {
        liveTime.value = Math.round((Date.now() - live.value.wallT0) / 1000)
      }
    }, 500)
  }
  function stopLoop() {
    if (loopTimer) {
      clearInterval(loopTimer)
      loopTimer = null
    }
  }

  onUnmounted(stopEventSubscription)

  return {
    live,
    liveActive,
    liveRunId,
    liveTime,
    setOnRunSettled,
    startTest,
    stopTest,
    reattachRunning,
    attachRecheck,
    startLoop,
    stopLoop,
    stopEventSubscription,
  }
}
