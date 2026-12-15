// Backend data layer: provider list, run list, run hydration, annotation
// persistence, and run-level actions (export / delete / bulk delete).
// Extracted from App.vue so the shell only wires views together.
//
// The live-run engine (composables/useLiveRun.ts) needs loadRunsFromBackend
// (SSE finished/stopped → refresh the persisted list) while loadRunsFromBackend
// needs the live engine's reattach machinery (maybeReattachRunning). To keep
// the two composables acyclic, the live side is injected here as parameters.
import { watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { pointToRow, type BenchRow } from '../api'
import { runTitleParts, scenarioShort, toCsv } from '../format'
import { useTokenPulseStore, type Provider, type Run } from '../store'

type Row = BenchRow

export interface LiveRunDeps {
  /** Resume live telemetry for a run that is still executing on the backend.
   *  Implemented by useLiveRun (backfills via `hydrate`, resets the chart
   *  timeline, re-subscribes to SSE). */
  reattachRunning: (running: Run, hydrate: (id: string) => Promise<void>) => Promise<void>
  /** Puts the monitor into test state for a hidden re-measure run.
   *  Resolves true when the attach happened (false on a guarded no-op). */
  attachRecheck?: (runId: string, src?: string) => Promise<boolean>
}

export function useRunsData(deps: LiveRunDeps) {
  const store = useTokenPulseStore()

  // ===== Providers =====
  async function loadProvidersFromBackend() {
    try {
      const response = await fetch('/api/providers')
      if (!response.ok) throw new Error(`Failed to fetch providers: ${response.status}`)
      const providersData = await response.json()
      const providersList: Provider[] = providersData.map((p: any) => ({
        id: p.ProviderID,
        name: p.Name,
        kind: p.Kind as 'sim' | 'openai',
        baseUrl: p.BaseURL,
        apiKey: p.APIKey,
        models: p.Models ? JSON.parse(p.Models) : [],
        status: p.Status as 'idle' | 'loading' | 'ready' | 'error',
        err: p.Err,
        loadedAt: new Date(p.UpdatedAt).getTime(),
      }))
      store.setProviders(providersList)
    } catch (error) {
      console.error('Failed to load providers from backend:', error)
      store.setProviders([])
    }
  }

  // ===== Runs =====
  async function loadRunsFromBackend() {
    try {
      // 属性过滤在服务端做（?attr=key:value，AND）：前端只拿得到 ≤50 条，
      // 客户端过滤会把分面计数和筛选结果截断在分页窗口里。
      const params = new URLSearchParams()
      for (const f of store.ui.metaFilters || []) {
        params.append('attr', `${f.key}:${f.value}`)
      }
      const qs = params.toString()
      const response = await fetch('/api/runs' + (qs ? `?${qs}` : ''))
      if (!response.ok) throw new Error(`Failed to fetch runs: ${response.status}`)
      const data = await response.json()
      const RUN_COLORS = [
        '#22d3ee',
        '#f472b6',
        '#a78bfa',
        '#fbbf24',
        '#34d399',
        '#60a5fa',
        '#fb7185',
        '#facc15',
      ]
      const runsList: Run[] = data.runs.map((run: any, i: number) => {
        return {
          id: run.run_id,
          name: '',
          color: RUN_COLORS[i % RUN_COLORS.length],
          providerName: run.provider_name || '—',
          providerKind: (run.provider_kind === 'sim'
            ? 'sim'
            : run.provider_kind === 'openai'
              ? 'openai'
              : 'unknown') as 'sim' | 'openai' | 'unknown',
          baseUrl: run.base_url || '—',
          modelId: run.model_id || run.model,
          // Kept so isAnnotated can tell a user correction from this fallback.
          backendModelId: run.model_id || run.model,
          note: run.note || '',
          meta: run.meta || {},
          createdAt: run.started_at * 1000,
          status:
            run.status === 'completed'
              ? 'done'
              : run.status === 'stopped'
                ? 'cancelled'
                : run.status === 'running'
                  ? 'running'
                  : run.status === 'failed'
                    ? 'error'
                    : run.points > 0
                      ? 'done'
                      : 'error',
          config: {
            lengths: [],
            // Scenario ids are known from the list endpoint's scenario string
            // ("creative, code"). Seeding them here lets the run cards show
            // 写作/开发 tags without waiting for the detail hydration.
            scenarios: (run.scenario || '')
              .split(',')
              .map((s: string) => s.trim())
              .filter(Boolean),
            repeats: 1,
            maxTokens: 512,
          },
          rows: [],
        }
      })
      // Re-apply user corrections (modelId / note) persisted earlier, then build
      // each title. The title is derived, never stored, so there is no name to
      // restore here — but it is built *after* the corrections because a corrected
      // model id must show up in the title, not only in the model-id field.
      // Scenarios are deliberately absent from the title: they render as tags
      // on the card's metrics row, and repeating them here would duplicate them.
      const annot = store.loadAnnotations()
      for (const r of runsList) {
        const a = annot[r.id]
        if (a) {
          if (a.modelId) r.modelId = a.modelId
          r.note = a.note || ''
        }
        r.name = runTitleParts(r.modelId, [], r.createdAt)
      }
      // Carry hydrated detail rows over the fresh stubs. A list refresh (run
      // settle, auto re-measure chain, delete) replaces every run with a
      // rows:[] stub; blanking already-hydrated rows mid-render makes the
      // compare/results views show empty or partial data for selected groups
      // until each hydrate lands (the incident: after a re-measure, the compare
      // lab rendered only the tiers whose run had re-hydrated in time).
      // hydrateRun still re-fetches below (hydratedRuns is cleared), so the
      // carried rows are a render floor, not a cache.
      const prevById = new Map(store.runs.map((r) => [r.id, r]))
      for (const r of runsList) {
        const prev = prevById.get(r.id)
        if (prev?.rows?.length) {
          r.rows = prev.rows
          r.scenarioSpans = prev.scenarioSpans
          r.config = { ...r.config, ...prev.config }
        }
      }
      store.setRuns(runsList)
      // The list arrives as stubs (rows: []); drop stale hydration marks so
      // the watch below re-fetches details for the freshly replaced runs.
      hydratedRuns.clear()
      syncLegacyAnnotations(runsList)
      snapshotAnnotations()
      // Re-open the persisted detail panel now that runs exist
      if (store.ui.resultRunId) {
        if (runsList.some((r) => r.id === store.ui.resultRunId)) {
          hydrateRun(store.ui.resultRunId)
        } else {
          store.updateUI({ resultRunId: null })
        }
      }
      // Sequence the two follow-ups: a still-running normal run takes the live
      // monitor first; the auto re-measure follow-up only attaches when nothing
      // else did (attachRecheck refuses while live). Serializing also closes the
      // race where both checks pass before either side sets the live state.
      void maybeReattachRunning().then(() => maybeFollowAutoRecheck())
    } catch (error) {
      console.error('Failed to load runs from backend:', error)
      store.setRuns([])
    }
  }

  // ===== Annotation sync: persist modelId / note / meta edits to the DB =====
  let annotSnapshot: Record<string, string> = {}
  let metaSnap: Record<string, string> = {}
  function metaSig(meta: Record<string, string> | undefined) {
    if (!meta || !Object.keys(meta).length) return ''
    // 键排序后再拼：属性在对象里的插入顺序不是语义，重排不应触发持久化。
    return Object.keys(meta)
      .sort()
      .map((k) => `${k}=${meta[k]}`)
      .join('&')
  }
  function sigOf(r: Run) {
    // r.name is deliberately absent: it is derived from backend data, so
    // including it would report a change that the user never made.
    return `${r.modelId}|${r.note}|${metaSig(r.meta)}`
  }
  function snapshotAnnotations() {
    annotSnapshot = {}
    metaSnap = {}
    for (const r of store.runs) {
      annotSnapshot[r.id] = sigOf(r)
      metaSnap[r.id] = metaSig(r.meta)
    }
  }
  async function putAnnotation(r: Run): Promise<void> {
    try {
      await fetch(`/api/runs/${r.id}/annotate`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        // meta 总是整体替换：前端持有完整属性表，删到空即清空。
        body: JSON.stringify({ model_id: r.modelId, note: r.note, meta: r.meta || {} }),
      })
    } catch (e) {
      console.error('annotate persist failed:', e)
    }
  }
  function syncLegacyAnnotations(list: Run[]) {
    // localStorage overrides made before DB persistence existed: push once.
    // Entries that merely echo the backend's own model are not overrides and are
    // skipped — pushing them re-created rows deleted from the database.
    const annot = store.loadAnnotations()
    for (const r of list) {
      const a = annot[r.id]
      if (!a) continue
      // Run values are seeded from the backend, so a localStorage override
      // that equals the current DB state has already been persisted: pushing
      // it again on every list reload is exactly the "annotate update without
      // edits" the user saw. Only push when localStorage still carries
      // something newer than what the database holds (self-healing: a failed
      // push retries on the next load until the values converge).
      if (a.modelId === r.modelId && (a.note || '') === (r.note || '')) continue
      putAnnotation(r)
    }
  }
  watch(
    () => store.runs,
    (runs) => {
      const metaPuts: Promise<void>[] = []
      for (const r of runs) {
        const sig = sigOf(r)
        const metaChanged = metaSnap[r.id] !== undefined && metaSnap[r.id] !== metaSig(r.meta)
        if (annotSnapshot[r.id] !== undefined && annotSnapshot[r.id] !== sig) {
          const p = putAnnotation(r)
          if (metaChanged) metaPuts.push(p)
        }
        annotSnapshot[r.id] = sig
        if (metaChanged) metaSnap[r.id] = metaSig(r.meta)
      }
      // 属性变了才重拉分面（候选键值/计数）；modelId/note 编辑不触发。
      // 等 annotate PUT 落库后再拉：fetch 若先于 PUT 提交，下拉会带着
      // 刚删掉的旧候选值回来。
      if (metaPuts.length) void Promise.all(metaPuts).then(() => loadMetaFacets())
    },
    { deep: true },
  )

  // 属性筛选变化 → 服务端重拉（筛选是服务端的，不在客户端过滤）。
  watch(
    () => JSON.stringify(store.ui.metaFilters || []),
    () => {
      void loadRunsFromBackend()
    },
  )

  // After a page refresh the run keeps executing on the backend. If one is
  // still "running", reattach the live telemetry: backfill completed points
  // via the detail endpoint, then resume the SSE stream.
  async function maybeReattachRunning() {
    const running = store.runs.find((r) => r.status === 'running')
    if (!running) return
    await deps.reattachRunning(running, hydrateRun)
  }

  // Server-driven auto re-measure discovery: the auto chain
  // (internal/server/auto_recheck.go) starts corrected runs without any browser
  // round-trip, and re-measure runs never appear in /api/runs (ListRuns filters
  // recheck_of) — so a plain list refresh cannot surface them and the monitor
  // silently drops back to IDLE after the source run settles. Ask the backend
  // which re-measures are executing and attach the live monitor to the newest,
  // giving an auto re-measure the same live state a user-initiated one gets.
  // Runs on every list refresh (run settle, the delayed post-settle refresh,
  // boot), so a multi-pass chain is followed pass after pass: each pass
  // settling triggers the next refresh, which discovers the next pass.
  async function maybeFollowAutoRecheck() {
    // The live guard mirrors attachRecheck's own: while the user watches a run,
    // the auto re-measure stays in the background.
    if (!deps.attachRecheck || store.liveRun.id) return
    try {
      const res = await fetch('/api/rechecks/active')
      if (!res.ok) return
      const data = await res.json()
      const list: Array<{ run_id: string; source_run_id: string }> = data.rechecks || []
      if (!list.length) return
      const attached = await deps.attachRecheck(list[0].run_id, list[0].source_run_id)
      if (attached) ElMessage.info('后端自动重测进行中，已接入实时状态')
    } catch {
      /* discovery is best-effort; the next list refresh retries */
    }
  }

  // Backend runs arrive as stubs (rows: []); when the user selects one in
  // ResultsView, fetch /api/runs/:id and map points → rows so tiles/charts/
  // table can render.
  const hydratedRuns = new Set<string>()
  async function hydrateRun(id: string | null) {
    if (!id || hydratedRuns.has(id)) return
    const existing = store.runs.find((r) => r.id === id)
    if (!existing) return
    // Skip the fetch only for the live-streaming run (its rows are being
    // appended by SSE). Carried-over or previously hydrated rows must NOT
    // short-circuit: server-side merges (recheck) change a completed run's
    // points, and the refresh has to pull the authoritative rows in.
    if (existing.rows.length && store.liveRun.id === id) {
      hydratedRuns.add(id)
      return
    }
    hydratedRuns.add(id)
    try {
      const res = await fetch(`/api/runs/${id}`)
      if (!res.ok) throw new Error(`detail fetch ${res.status}`)
      const d = await res.json()
      const rows: Row[] = (d.points || []).map(pointToRow)
      store.setRuns(
        store.runs.map((r) =>
          r.id === id
            ? {
                ...r,
                rows,
                scenarioSpans: d.scenario_spans || [],
                config: {
                  ...r.config,
                  lengths: d.config?.contexts || [],
                  // Scenarios too: without them a rehydrated run looks
                  // single-scenario and the per-scenario tables / chips lose
                  // their labels mid-run.
                  scenarios: d.config?.scenarios || [],
                  repeats: d.config?.repeats || 1,
                  maxTokens: d.config?.max_tokens || r.config.maxTokens,
                  replyMode: d.config?.reply_mode || 'free',
                  thinking: d.config?.thinking || 'auto',
                },
              }
            : r,
        ),
      )
    } catch {
      hydratedRuns.delete(id)
    }
  }

  watch(
    () => store.ui.resultRunId,
    (id) => {
      hydrateRun(id)
    },
    { immediate: true },
  )

  // Detail rows are only needed by the results / compare views; hydrate
  // lazily when those views open instead of firing /api/runs/:id on boot.
  // BenchView's 测试记录 panel shows the most recent run, so that one still
  // needs its rows on the bench view.
  watch(
    () => [store.currentView, store.runs] as const,
    ([view, runs]) => {
      if (view === 'results' || view === 'compare') {
        runs.forEach((r) => hydrateRun(r.id))
      } else if (runs.length) {
        hydrateRun(runs[0].id)
      }
    },
    { immediate: true },
  )

  // ===== Run actions =====
  function exportRun(runId: string) {
    const run = store.runs.find((r) => r.id === runId)
    if (!run) return

    // The 场景 column appears only when the run actually covers more than one
    // scenario, matching the tables: a single-scenario export would otherwise
    // carry a column of one repeated value.
    const rows = run.rows as Row[]
    const multi = new Set(rows.map((r) => r.scenario).filter(Boolean)).size > 1

    // Export as CSV
    const headers = [
      ...(multi ? ['场景'] : []),
      '上下文',
      '轮次',
      'TTFT(s)',
      'Prefill(s)',
      'Prefill(tok/s)',
      'Decode(s)',
      'Decode(tok/s)',
      '输出tok',
      '总耗时(s)',
      '状态',
    ]
    const body = rows.map((r) => [
      ...(multi ? [scenarioShort(r.scenario)] : []),
      r.len,
      r.rep,
      r.ok ? r.ttft.toFixed(3) : '—',
      r.ok ? r.prefill.toFixed(3) : '—',
      r.ok ? r.pfillTps.toFixed(1) : '—',
      r.ok ? r.dec.toFixed(2) : '—',
      r.ok ? r.decTps.toFixed(1) : '—',
      r.ok ? r.out : '—',
      r.ok ? r.total.toFixed(2) : '—',
      r.ok ? '成功' : '失败',
    ])

    const csv = toCsv([headers, ...body])
    const blob = new Blob([csv], { type: 'text/csv;charset=utf-8;' })
    const link = document.createElement('a')
    link.href = URL.createObjectURL(blob)
    link.download = `${run.name}_${new Date(run.createdAt).toISOString().slice(0, 19)}.csv`
    link.click()

    ElMessage.success('CSV 导出成功')
  }

  // User-initiated corrected re-measurement: the engine never re-measures by
  // itself (README 设计宗旨 #3), so the run list offers a button that asks the
  // backend to scale deviating tiers' filler and start a fresh run.
  function recheckRun(runId: string) {
    ElMessageBox.confirm(
      '将按该 run 实测偏差校正填充字符并新建一次测速；结束后结果就地并入原 run 的档位行（旧读数存档 point_revisions），重测 run 不进列表。偏差 ≤5% 的 run 会被拒绝。',
      '校正重测',
      { confirmButtonText: '开始重测', cancelButtonText: '取消', type: 'info' },
    )
      .then(async () => {
        try {
          const res = await fetch(`/api/runs/${runId}/recheck-deviation`, { method: 'POST' })
          const data = await res.json()
          if (!res.ok) throw new Error(data?.error || `recheck ${res.status}`)
          ElMessage.success(`校正重测 run 已创建：${data.run_id}`)
          void deps.attachRecheck?.(data.run_id, runId)
          void loadRunsFromBackend()
        } catch (e) {
          ElMessage.error(e instanceof Error ? e.message : '校正重测启动失败')
        }
      })
      .catch(() => {})
  }

  // Single-tier re-measurement: a fresh run covering exactly one
  // (scenario, ctx) tier. Failed tiers (hard 400 overflow) produce no ledger
  // observation, so they cannot converge on their own — this button is the
  // entry point that gives them a retry path (with the overflow rescale).
  function recheckTier(runId: string, scenario: string, ctx: number) {
    ElMessageBox.confirm(
      `将新建一次单档测速重测 ${scenario} / ${ctx} 档；结束后结果就地并入原 run 该档行（旧读数存档 point_revisions），重测 run 不进列表。台账已含本轮观测，重测按完整上下文收敛。`,
      '重测此档',
      { confirmButtonText: '开始重测', cancelButtonText: '取消', type: 'info' },
    )
      .then(async () => {
        try {
          const res = await fetch(`/api/runs/${runId}/recheck-tier`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ scenario, ctx }),
          })
          const data = await res.json()
          if (!res.ok) throw new Error(data?.error || `recheck-tier ${res.status}`)
          ElMessage.success(`单档重测 run 已创建：${data.run_id}`)
          void deps.attachRecheck?.(data.run_id, runId)
          void loadRunsFromBackend()
        } catch (e) {
          ElMessage.error(e instanceof Error ? e.message : '单档重测启动失败')
        }
      })
      .catch(() => {})
  }

  // Run-level failed-tier re-measurement: one fresh run covering exactly the
  // failed tiers of the source run (backend refuses mixed-scenario failures).
  function recheckFailed(runId: string) {
    ElMessageBox.confirm(
      '将新建一次 run 重测该组全部失败档位；结束后结果就地并入原 run 对应档位行（旧读数存档 point_revisions），重测 run 不进列表。台账已含本轮观测，重测按完整上下文收敛。',
      '重测失败档',
      { confirmButtonText: '开始重测', cancelButtonText: '取消', type: 'info' },
    )
      .then(async () => {
        try {
          const res = await fetch(`/api/runs/${runId}/recheck-failed`, { method: 'POST' })
          const data = await res.json()
          if (!res.ok) throw new Error(data?.error || `recheck-failed ${res.status}`)
          ElMessage.success(`失败档重测 run 已创建：${data.run_id}`)
          void deps.attachRecheck?.(data.run_id, runId)
          void loadRunsFromBackend()
        } catch (e) {
          ElMessage.error(e instanceof Error ? e.message : '失败档重测启动失败')
        }
      })
      .catch(() => {})
  }

  function deleteRun(runId: string) {
    ElMessageBox.confirm('确定要删除这组测试数据吗？', '确认删除', {
      confirmButtonText: '确定',
      cancelButtonText: '取消',
      type: 'warning',
    }).then(async () => {
      try {
        const res = await fetch(`/api/runs/${runId}`, { method: 'DELETE' })
        if (!res.ok) throw new Error(`delete ${res.status}`)
        store.setRuns(store.runs.filter((r) => r.id !== runId))
        hydratedRuns.delete(runId)
        if (store.ui.resultRunId === runId) store.updateUI({ resultRunId: null })
        ElMessage.success('测试数据已删除')
      } catch {
        ElMessage.error('删除失败')
      }
    })
  }

  async function bulkDelete(runIds: string[]) {
    const results = await Promise.allSettled(
      runIds.map((id) => fetch(`/api/runs/${id}`, { method: 'DELETE' })),
    )
    const okIds = runIds.filter((_, i) => results[i].status === 'fulfilled')
    if (okIds.length) {
      store.setRuns(store.runs.filter((r) => !okIds.includes(r.id)))
      okIds.forEach((id) => hydratedRuns.delete(id))
      if (store.ui.resultRunId && okIds.includes(store.ui.resultRunId)) {
        store.updateUI({ resultRunId: null })
      }
    }
    const failed = runIds.length - okIds.length
    if (failed) ElMessage.error(`${failed} 组删除失败`)
    else ElMessage.success(`已删除 ${okIds.length} 组数据`)
  }

  // ===== Meta facets: server-aggregated attribute key/value candidates =====
  async function loadMetaFacets() {
    try {
      const response = await fetch('/api/meta/facets')
      if (!response.ok) return
      store.setMetaFacets(await response.json())
    } catch (e) {
      console.error('Failed to load meta facets:', e)
    }
  }

  /** Boot: fetch both lists from the backend. */
  function loadState() {
    loadProvidersFromBackend()
    loadRunsFromBackend()
    loadMetaFacets()
  }

  return {
    loadState,
    loadProvidersFromBackend,
    loadRunsFromBackend,
    loadMetaFacets,
    hydrateRun,
    maybeReattachRunning,
    exportRun,
    deleteRun,
    bulkDelete,
    recheckRun,
    recheckTier,
    recheckFailed,
  }
}
