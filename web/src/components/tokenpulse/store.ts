import { defineStore } from 'pinia'
import { ref, computed, watch } from 'vue'
import { isValidLength, isValidScenario } from './format'
import { api } from './api'

// Types
export interface Provider {
  id: string
  name: string
  kind: 'sim' | 'openai'
  baseUrl: string
  apiKey: string
  models: string[]
  status: 'idle' | 'loading' | 'ready' | 'error'
  err: string
  loadedAt: number
}

export interface Selection {
  providerId: string
  modelId: string
  scenarios: string[]
  lengths: number[]
  repeats: number
  maxTokens: number
  /** 'free' = 自由生成; 'echo' = 模版续写 (assistant prefill). */
  replyMode: string
  /** 'auto' (default, same as LLM-SPEED) = follow server default. */
  thinking: string
  /** Auto re-measure: when a live run settles, failed tiers or context
   *  deviation/anomalies trigger one automatic recheck pass (results merge
   *  into the source run in place). Opt-in; off keeps rechecks manual. */
  autoRecheck: boolean
}

export interface RunGroup {
  id: string
  name: string
  runIds: string[]
}

/** 一个属性过滤条件（attr=key:value），多个条件 AND。 */
export interface MetaFilter {
  key: string
  value: string
}

/** 属性分面：服务端聚合的键值候选（筛选下拉与编辑器候选共用）。
 *  线上形态见 GET /api/meta/facets。 */
export interface MetaFacets {
  keys: { key: string; values: { value: string; count: number }[] }[]
}

/** Maximum number of runs the compare lab holds at once; picking beyond this
 *  evicts the earliest selection. Shared by the results sidebar and the
 *  compare picker so the cap can never drift between the two. */
export const MAX_COMPARE = 5

export interface UIState {
  view: string
  resultRunId: string | null
  compareIds: string[]
  metric: string
  lengthTab: string
  search: string
  sort: string
  groupBy: string
  /** 服务端属性过滤（?attr=key:value，AND）；持久化，刷新后保留。 */
  metaFilters: MetaFilter[]
  bulk: string[]
  presets: any[]
  /** Bench config sidebar folded to its narrow rail (persisted). */
  configCollapsed: boolean
  /** Results runs sidebar folded to its narrow rail (persisted). */
  runsCollapsed: boolean
}

/** Whether a run carries an annotation the user actually made.
 *
 *  Run.modelId is seeded with the backend's own value so the UI always has
 *  something to show, which means "modelId is set" cannot be read as "the user
 *  typed it". Comparing against backendModelId is what separates the two.
 *
 *  Without this test every run qualified as annotated the moment it loaded, and
 *  a value deleted from the database came straight back out of localStorage. */
export function isAnnotated(r: Run): boolean {
  return r.modelId !== r.backendModelId || r.note !== ''
}

export interface Run {
  id: string
  name: string
  color: string
  providerName: string
  providerKind: 'sim' | 'openai' | 'unknown'
  baseUrl: string
  modelId: string
  /** The backend's own model id, before any user correction.
   *
   *  modelId is seeded from this so the UI always has something to display, so
   *  "modelId is non-empty" cannot mean "the user typed it". Keeping the
   *  original is the only way to tell a real annotation from the fallback. */
  backendModelId: string
  note: string
  /** Run 级自由键值属性（engine/gpu/量化…）。键开放，加维度就是加键；
   *  无属性时为空对象。写入走 annotate（整体替换语义）。 */
  meta: Record<string, string>
  createdAt: number
  // 'cancelled' comes from a backend 'stopped' run; App.vue's run mapper produces it.
  status: 'pending' | 'running' | 'done' | 'error' | 'cancelled'
  config: {
    lengths: number[]
    /** Scenario ids the run measured. Optional: persisted runs loaded from
     *  the DB may predate it — consumers treat a missing list as single. */
    scenarios?: string[]
    repeats: number
    maxTokens: number
  }
  rows: any[]
  /** Scenario wall-clock windows, derived read-side by the backend
   *  (min start_abs → max last_abs over each scenario's request rows).
   *  Absent on runs hydrated before this field existed. */
  scenarioSpans?: { scenario: string; start_abs: number; end_abs: number; span_s: number }[]
}

export interface LiveRun {
  id: string | null
  providerName: string
  providerKind: 'sim' | 'openai' | 'unknown'
  modelId: string
  status: 'pending' | 'running' | 'done' | 'error'
  wallT0: number
  config: any
  metrics: {
    ttft: number
    prefill: number
    decTps: number
  }
  rows: any[]
}

export const useTokenPulseStore = defineStore('tokenpulse', () => {
  // State
  const providers = ref<Provider[]>([])
  const runs = ref<Run[]>([])
  const currentView = ref('bench')
  const selection = ref<Selection>({
    providerId: '',
    modelId: '',
    scenarios: ['creative'],
    lengths: [4096],
    repeats: 1,
    maxTokens: 1024,
    replyMode: 'echo',
    thinking: 'auto',
    autoRecheck: false,
  })

  // Load selection from localStorage on store initialization
  const savedSelection = localStorage.getItem('tokenpulse-selection')
  if (savedSelection) {
    try {
      const parsed = JSON.parse(savedSelection)
      selection.value = { ...selection.value, ...parsed }
      // Sanitize: drop "ghost" lengths that are not rendered as checkboxes
      // (older defaults like 512/2048 would otherwise persist forever and
      // be sent to the backend while invisible in the UI).
      if (Array.isArray(selection.value.lengths)) {
        const kept = selection.value.lengths.filter(isValidLength)
        selection.value.lengths = kept.length ? kept.sort((a, b) => a - b) : [4096]
      }
      // Same idea for scenarios: an id the UI no longer renders (or a value the
      // backend would silently coerce to "creative") must not survive a reload.
      if (Array.isArray(selection.value.scenarios)) {
        const kept = selection.value.scenarios.filter((s: unknown) => isValidScenario(String(s)))
        selection.value.scenarios = kept.length ? kept : ['creative']
      }
      // Older persisted selections predate the flag: coerce to boolean.
      selection.value.autoRecheck = selection.value.autoRecheck === true
      console.log('Loaded selection from localStorage:', selection.value)
    } catch (e) {
      console.warn('Failed to load selection from localStorage:', e)
    }
  }
  const ui = ref<UIState>({
    view: 'bench',
    resultRunId: null,
    compareIds: [],
    metric: 'pfillTps',
    lengthTab: 'avg',
    search: '',
    sort: 'newest',
    groupBy: 'none',
    metaFilters: [],
    bulk: [],
    presets: [],
    configCollapsed: false,
    runsCollapsed: false,
  })

  // Persist the active nav view so a page refresh lands on the same page
  const VIEW_KEY = 'tokenpulse-view'
  try {
    const savedView = localStorage.getItem(VIEW_KEY)
    if (savedView === 'bench' || savedView === 'results' || savedView === 'compare') {
      ui.value.view = savedView
      currentView.value = savedView
    }
  } catch {
    /* private mode — stay on default view */
  }
  watch(
    () => ui.value.view,
    (v) => {
      try {
        localStorage.setItem(VIEW_KEY, v)
      } catch {
        /* ignore */
      }
    },
  )

  // Remember whether the bench config sidebar is folded: the rail state is a
  // workspace preference, so a refresh should not spring it open mid-run.
  const CFG_COLLAPSED_KEY = 'tokenpulse-config-collapsed'
  try {
    ui.value.configCollapsed = localStorage.getItem(CFG_COLLAPSED_KEY) === '1'
  } catch {
    /* private mode — stay expanded */
  }
  watch(
    () => ui.value.configCollapsed,
    (v) => {
      try {
        localStorage.setItem(CFG_COLLAPSED_KEY, v ? '1' : '0')
      } catch {
        /* ignore */
      }
    },
  )

  // Same preference for the results sidebar: a refresh should not spring the
  // rail open and steal width from the detail column.
  const RUNS_COLLAPSED_KEY = 'tokenpulse-runs-collapsed'
  try {
    ui.value.runsCollapsed = localStorage.getItem(RUNS_COLLAPSED_KEY) === '1'
  } catch {
    /* private mode — stay expanded */
  }
  watch(
    () => ui.value.runsCollapsed,
    (v) => {
      try {
        localStorage.setItem(RUNS_COLLAPSED_KEY, v ? '1' : '0')
      } catch {
        /* ignore */
      }
    },
  )

  // Persist the attribute filter: it is a workspace state like the selected
  // run — a refresh should not silently widen the list back to everything.
  const METAF_KEY = 'tokenpulse-meta-filters'
  try {
    const savedMetaF = JSON.parse(localStorage.getItem(METAF_KEY) || 'null')
    if (Array.isArray(savedMetaF)) {
      ui.value.metaFilters = savedMetaF.filter(
        (f: any) => f && typeof f.key === 'string' && typeof f.value === 'string',
      )
    }
  } catch {
    /* private mode / corrupt blob — start unfiltered */
  }
  watch(
    () => ui.value.metaFilters,
    (v) => {
      try {
        localStorage.setItem(METAF_KEY, JSON.stringify(v || []))
      } catch {
        /* ignore */
      }
    },
    { deep: true },
  )

  // Persist the selected run so a refresh re-opens its detail panel
  const RESULT_KEY = 'tokenpulse-result-run'
  try {
    const saved = localStorage.getItem(RESULT_KEY)
    if (saved) ui.value.resultRunId = saved
  } catch {
    /* ignore */
  }
  watch(
    () => ui.value.resultRunId,
    (v) => {
      try {
        if (v) localStorage.setItem(RESULT_KEY, v)
        else localStorage.removeItem(RESULT_KEY)
      } catch {
        /* ignore */
      }
    },
  )

  // Persist the compare lab's selection and saved presets: they were the only
  // UIState pieces that vanished on refresh, so a built-up comparison (and any
  // named preset) was lost the moment the page reloaded. Stale run ids are
  // pruned by App.vue once the run list is known.
  const CMP_KEY = 'tokenpulse-compare'
  try {
    const savedCmp = JSON.parse(localStorage.getItem(CMP_KEY) || 'null')
    if (savedCmp && typeof savedCmp === 'object') {
      if (Array.isArray(savedCmp.compareIds)) ui.value.compareIds = savedCmp.compareIds
      if (Array.isArray(savedCmp.presets)) ui.value.presets = savedCmp.presets
    }
  } catch {
    /* private mode / corrupt blob — start empty */
  }
  watch(
    [() => ui.value.compareIds, () => ui.value.presets],
    () => {
      try {
        localStorage.setItem(
          CMP_KEY,
          JSON.stringify({ compareIds: ui.value.compareIds, presets: ui.value.presets }),
        )
      } catch {
        /* ignore */
      }
    },
    { deep: true },
  )

  const liveRun = ref<LiveRun>({
    id: null,
    providerName: '',
    providerKind: 'openai',
    modelId: '',
    status: 'pending',
    wallT0: 0,
    config: null,
    metrics: {
      ttft: 0,
      prefill: 0,
      decTps: 0,
    },
    rows: [],
  })
  // ===== Per-run annotations (modelId / note), persisted =====
  const ANNOT_KEY = 'tokenpulse-annot'
  function loadAnnotations(): Record<string, { modelId?: string; note?: string }> {
    try {
      return JSON.parse(localStorage.getItem(ANNOT_KEY) || '{}')
    } catch {
      return {}
    }
  }
  function persistAnnotations() {
    // name is not stored: it is derived from model, scenario and timestamp, so
    // writing it would persist a value the backend can already compute — which
    // is exactly what made display_name indistinguishable from its own fallback.
    //
    // isAnnotated rather than "modelId || note" for the same reason: modelId is
    // seeded with the backend's value, so the loose test was true for every run
    // and stored all of them as annotations.
    const map: Record<string, { modelId: string; note: string }> = {}
    for (const r of runs.value) {
      if (isAnnotated(r)) {
        map[r.id] = { modelId: r.modelId, note: r.note }
      }
    }
    try {
      localStorage.setItem(ANNOT_KEY, JSON.stringify(map))
    } catch {
      /* quota / private mode — annotations stay in-memory */
    }
  }
  watch(runs, persistAnnotations, { deep: true })

  // ===== Run attribute facets (GET /api/meta/facets) =====
  // 键值候选由服务端聚合（含计数），筛选下拉与属性编辑器候选共用。
  const metaFacets = ref<MetaFacets>({ keys: [] })
  function setMetaFacets(f: MetaFacets) {
    metaFacets.value = f
  }

  // ===== Custom run groups (persisted in the backend) =====
  const groups = ref<RunGroup[]>([])

  // Fetch groups from the backend on startup; migrates legacy
  // localStorage groups once, then restores the saved group filter.
  async function fetchGroups(): Promise<void> {
    try {
      const list = await api.listGroups()
      groups.value = list.map((g) => ({ id: g.id, name: g.name, runIds: g.run_ids }))
    } catch (e) {
      console.warn('Failed to load groups from backend:', e)
      return
    }
    // One-time migration of legacy localStorage groups
    const legacyRaw = localStorage.getItem('tokenpulse-groups')
    if (legacyRaw && groups.value.length === 0) {
      try {
        const legacy: RunGroup[] = JSON.parse(legacyRaw)
        if (Array.isArray(legacy)) {
          for (const g of legacy) {
            const created = await api.createGroup(g.name, g.runIds || [])
            groups.value = [
              ...groups.value,
              { id: created.id, name: created.name, runIds: created.run_ids },
            ]
          }
        }
        localStorage.removeItem('tokenpulse-groups')
      } catch {
        /* keep legacy data untouched on failure */
      }
    }
    // Restore the saved group filter now that groups are known
    try {
      const savedGroup = localStorage.getItem(GROUP_KEY)
      if (savedGroup && savedGroup !== 'none' && groups.value.some((g) => g.id === savedGroup)) {
        ui.value.groupBy = savedGroup
      }
    } catch {
      /* private mode — stay on default group view */
    }
  }

  // Persist the active run-group filter so a refresh keeps showing the same group
  const GROUP_KEY = 'tokenpulse-group'
  watch(
    () => ui.value.groupBy,
    (v) => {
      try {
        if (v && v !== 'none') localStorage.setItem(GROUP_KEY, v)
        else localStorage.removeItem(GROUP_KEY)
      } catch {
        /* ignore */
      }
    },
  )

  // Persist the sort preference so a refresh keeps the same ordering
  const SORT_KEY = 'tokenpulse-sort'
  try {
    const savedSort = localStorage.getItem(SORT_KEY)
    if (savedSort) ui.value.sort = savedSort
  } catch {
    /* private mode — stay on default sort */
  }
  watch(
    () => ui.value.sort,
    (v) => {
      try {
        localStorage.setItem(SORT_KEY, v)
      } catch {
        /* ignore */
      }
    },
  )
  // Group mutations: optimistic local update first, best-effort sync
  // with the backend afterwards (falls back to local-only when the
  // API is unreachable, matching the old localStorage behaviour).
  function localGroupId(): string {
    return 'g' + Date.now().toString(36) + Math.random().toString(36).slice(2, 7)
  }
  async function createGroup(name: string): Promise<RunGroup> {
    let g: RunGroup = { id: localGroupId(), name, runIds: [] }
    try {
      const created = await api.createGroup(name)
      g = { id: created.id, name: created.name, runIds: created.run_ids }
    } catch (e) {
      console.warn('createGroup: backend sync failed, kept locally:', e)
    }
    groups.value = [...groups.value, g]
    return g
  }
  async function renameGroup(id: string, name: string) {
    groups.value = groups.value.map((g) => (g.id === id ? { ...g, name } : g))
    try {
      await api.updateGroup(id, { name })
    } catch (e) {
      console.warn('renameGroup: backend sync failed:', e)
    }
  }
  async function deleteGroup(id: string) {
    groups.value = groups.value.filter((g) => g.id !== id)
    if (ui.value.groupBy === id) ui.value = { ...ui.value, groupBy: 'none' }
    try {
      await api.deleteGroup(id)
    } catch (e) {
      console.warn('deleteGroup: backend sync failed:', e)
    }
  }
  async function addRunsToGroup(groupId: string, runIds: string[]) {
    const g = groups.value.find((x) => x.id === groupId)
    if (!g) return
    const merged = [...new Set([...g.runIds, ...runIds])]
    groups.value = groups.value.map((x) => (x.id === groupId ? { ...x, runIds: merged } : x))
    try {
      await api.updateGroup(groupId, { run_ids: merged })
    } catch (e) {
      console.warn('addRunsToGroup: backend sync failed:', e)
    }
  }
  async function removeRunsFromGroup(groupId: string, runIds: string[]) {
    const g = groups.value.find((x) => x.id === groupId)
    if (!g) return
    const rest = g.runIds.filter((id) => !runIds.includes(id))
    groups.value = groups.value.map((x) => (x.id === groupId ? { ...x, runIds: rest } : x))
    try {
      await api.updateGroup(groupId, { run_ids: rest })
    } catch (e) {
      console.warn('removeRunsFromGroup: backend sync failed:', e)
    }
  }

  // Load persisted groups from the backend (fire-and-forget)
  void fetchGroups()

  const showProviderDialog = ref(false)
  const editingProvider = ref<Provider | null>(null)
  const showDrawer = ref(false)
  const drawerTitle = ref('')
  const selectedRequest = ref<any | null>(null)
  // run_id owning the open drawer: the forensic-artifact endpoints
  // (GET /api/runs/:run_id/request-payload|response) key on it, and the
  // drawer can be opened from either the bench records panel (latest run)
  // or the results context browser (selected run), so it travels with the
  // drawer rather than being re-derived at render time.
  const drawerRunId = ref('')

  // Getters
  const currentProvider = computed(() =>
    providers.value.find((p) => p.id === selection.value.providerId),
  )

  const footerStats = computed(() => ({
    runs: runs.value.length,
    providers: providers.value.length,
  }))

  // Actions
  function setProviders(newProviders: Provider[]) {
    providers.value = newProviders
  }

  function setRuns(newRuns: Run[]) {
    runs.value = newRuns
  }

  function updateSelection(updates: Partial<Selection>) {
    selection.value = { ...selection.value, ...updates }
    // Save selection to localStorage
    localStorage.setItem('tokenpulse-selection', JSON.stringify(selection.value))
  }

  function updateUI(updates: Partial<UIState>) {
    ui.value = { ...ui.value, ...updates }
  }

  function switchView(view: string) {
    currentView.value = view
    ui.value.view = view
  }

  function setLiveRun(run: LiveRun) {
    liveRun.value = run
  }

  function updateLiveRun(updates: Partial<LiveRun>) {
    liveRun.value = { ...liveRun.value, ...updates }
  }

  function openProviderDialog(provider: Provider | null = null) {
    editingProvider.value = provider
    showProviderDialog.value = true
  }

  function closeProviderDialog() {
    showProviderDialog.value = false
    editingProvider.value = null
  }

  function openDrawer(title: string, request: any, runId = '') {
    drawerTitle.value = title
    selectedRequest.value = request
    drawerRunId.value = runId
    showDrawer.value = true
  }

  function closeDrawer() {
    showDrawer.value = false
    selectedRequest.value = null
    drawerRunId.value = ''
  }

  return {
    loadAnnotations,
    // State
    providers,
    runs,
    metaFacets,
    setMetaFacets,
    groups,
    createGroup,
    renameGroup,
    deleteGroup,
    addRunsToGroup,
    removeRunsFromGroup,
    currentView,
    selection,
    ui,
    liveRun,
    showProviderDialog,
    editingProvider,
    showDrawer,
    drawerTitle,
    selectedRequest,
    drawerRunId,

    // Getters
    currentProvider,
    footerStats,

    // Actions
    setProviders,
    setRuns,
    updateSelection,
    updateUI,
    switchView,
    setLiveRun,
    updateLiveRun,
    openProviderDialog,
    closeProviderDialog,
    openDrawer,
    closeDrawer,
  }
})
