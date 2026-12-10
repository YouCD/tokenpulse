<template>
  <div class="tokenpulse-app" :data-view="currentView">
    <!-- Background Effects -->
    <div class="bg">
      <div class="bg-base"></div>
      <div class="bg-aurora">
        <div class="blob blob-a"></div>
        <div class="blob blob-b"></div>
        <div class="blob blob-c"></div>
      </div>
      <div class="bg-grid"></div>
      <div class="bg-grain"></div>
    </div>

    <!-- Navigation -->
    <el-header class="nav">
      <div class="nav-in">
        <div class="logo" @click="switchView('bench')" title="回到测速台">
          <div class="logo-mark">
            <el-icon><Lightning /></el-icon>
          </div>
          <div>
            <div class="logo-word">TOKEN<b>PULSE</b></div>
            <div class="logo-sub">LLM INFERENCE BENCH · 推理测速台</div>
          </div>
        </div>

        <el-tabs v-model="currentView" class="nav-tabs" @tab-change="handleTabChange">
          <el-tab-pane label="测速台" name="bench">
            <template #label>
              <span class="tab-label">
                <el-icon><Lightning /></el-icon>
                <span class="tl">测速台</span>
              </span>
            </template>
          </el-tab-pane>
          <el-tab-pane label="结果分析" name="results">
            <template #label>
              <span class="tab-label">
                <el-icon><TrendCharts /></el-icon>
                <span class="tl">结果分析</span>
              </span>
            </template>
          </el-tab-pane>
          <el-tab-pane label="对比实验室" name="compare">
            <template #label>
              <span class="tab-label">
                <el-icon><Switch /></el-icon>
                <span class="tl">对比实验室</span>
              </span>
            </template>
          </el-tab-pane>
        </el-tabs>

        <div class="nav-right">
          <el-button
            class="theme-toggle"
            circle
            :title="theme === 'dark' ? '切换到浅色主题' : '切换到深色主题'"
            @click="toggleTheme"
          >
            <el-icon><Sunny v-if="theme === 'dark'" /><Moon v-else /></el-icon>
          </el-button>

          <el-button
            v-if="liveActive"
            class="live-chip"
            type="success"
            @click="switchView('bench')"
          >
            <span class="pulse-dot"></span>
            <span class="lc-t">测速中</span>
            <span class="mono">{{ liveTime }}s</span>
          </el-button>
        </div>
      </div>
    </el-header>

    <!-- Main Content -->
    <el-main class="main">
      <!-- Bench View -->
      <div v-show="currentView === 'bench'" class="view">
        <BenchView
          :providers="providers"
          :selection="selection"
          :live="live"
          :runs="runs"
          :ui="ui"
          @start-test="startTest"
          @stop-test="stopTest"
          @update-sel="updateSel"
          @add-provider="addProvider"
          @edit-provider="editProvider"
          @del-provider="delProvider"
          @load-models="loadModels"
          @pick-model="pickModel"
        />
      </div>

      <!-- Results View -->
      <div v-show="currentView === 'results'" class="view">
        <ResultsView
          :runs="runs"
          :ui="ui"
          @select-run="selectRun"
          @toggle-compare="toggleCompare"
          @export-run="exportRun"
          @delete-run="deleteRun"
          @bulk-delete="bulkDelete"
          @update-ui="updateUI"
        />
      </div>

      <!-- Compare View -->
      <div v-show="currentView === 'compare'" class="view">
        <CompareView
          :runs="runs"
          :compare-runs="getCompareRuns()"
          :ui="ui"
          @update-metric="updateMetric"
          @remove-compare="removeCompare"
        />
      </div>
    </el-main>

    <!-- Footer -->
    <el-footer class="footer">
      <span class="mono">{{ footerStats }}</span>
      <span class="spacer"></span>
    </el-footer>

    <!-- Drawer -->
    <el-drawer
      v-model="showDrawer"
      :title="drawerTitle"
      direction="rtl"
      size="460px"
      custom-class="tokenpulse-drawer"
    >
      <RequestDetail v-if="selectedRequest" :request="selectedRequest" />
    </el-drawer>

    <!-- Provider Dialog -->
    <ProviderDialog
      v-model="showProviderDialog"
      :title="editingProvider ? '编辑服务商' : '添加服务商'"
      :provider="editingProvider"
      :providers="providers"
      @save="handleProviderSave"
    />

    <!-- Toast Container -->
    <div id="toasts" class="toasts"></div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted, onBeforeUnmount, watch } from 'vue'
import { storeToRefs } from 'pinia'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Lightning, TrendCharts, Switch, Sunny, Moon } from '@element-plus/icons-vue'
import { applyTheme, currentTheme, type Theme } from '../../theme'

import BenchView from './BenchView.vue'
import ResultsView from './ResultsView.vue'
import CompareView from './CompareView.vue'
import RequestDetail from './RequestDetail.vue'
import ProviderDialog from './ProviderDialog.vue'
import { api, pointToRow, type BenchRow, convertStartRunRequest } from './api'
import { runTitle, scenarioShort, toCsv } from './format'
// Provider / Run / Selection / UIState are owned by the store. App.vue used to
// redeclare them locally and the copies drifted (providerKind: string vs a
// union, status missing 'cancelled', rows: Row[] vs any[]), which is where the
// Run-assignability errors came from.
import {
  useTokenPulseStore,
  type Provider,
  type Run,
  type Selection,
  type UIState,
} from './store'
import { useRoute, useRouter } from 'vue-router'

// Row shape is owned by api.ts so the point→row mapping there and here cannot drift.
type Row = BenchRow

// Initialize Pinia store
const store = useTokenPulseStore()

// Theme (dark/light) — persisted; see src/theme.ts
const theme = ref<Theme>(currentTheme())
function toggleTheme() {
  theme.value = theme.value === 'dark' ? 'light' : 'dark'
  applyTheme(theme.value)
}

// Use storeToRefs to get reactive references from the store
const {
  providers,
  runs,
  currentView,
  selection,
  ui,
  liveRun,
  showProviderDialog,
  editingProvider,
  showDrawer,
  drawerTitle,
  selectedRequest,
} = storeToRefs(store)

// Legacy refs for backward compatibility (to be migrated)
const liveActive = computed(() => liveRun.value.active)
const liveRunId = computed(() => liveRun.value.id)
const liveTime = ref(0)

const footerStats = computed(() => {
  const runsCount = runs.value?.length || 0
  const providersCount = providers.value?.length || 0
  return `${runsCount} 组测试 · ${providersCount} 个服务商`
})

const live = ref({
  active: false,
  cancelled: false,
  finalized: false,
  config: null as any,
  preview: '',
  run: null as Run | null,
  cur:
    (null as {
      len: number
      rep: number
      estPf: number
      estTotal: number
      wallT0: number
      scenario?: string
    } | null),
  points: [] as Array<{ t: number; n: number }>,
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
  controller: null as AbortController | null,
  sig: null as AbortSignal | null,
  firstErr: false,
})

onMounted(() => {
  loadState()
  startLoop()
})

// Watch selection and save to localStorage whenever it changes
watch(
  () => selection.value,
  (newSelection) => {
    console.log('Selection changed:', newSelection)
    localStorage.setItem('tokenpulse-selection', JSON.stringify(newSelection))
  },
  { deep: true },
)

onUnmounted(() => {
  stopLoop()
})

function loadState() {
  // Fetch providers and runs from backend API
  loadProvidersFromBackend()
  loadRunsFromBackend()
}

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

async function loadRunsFromBackend() {
  try {
    const response = await fetch('/api/runs')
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
    // The scenario string is kept aside so the title can be rebuilt after user
    // corrections are applied — it is not stored on Run.
    const scenByRun = new Map<string, string>()
    const runsList: Run[] = data.runs.map((run: any, i: number) => {
      scenByRun.set(run.run_id, run.scenario || '')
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
    const annot = store.loadAnnotations()
    for (const r of runsList) {
      const a = annot[r.id]
      if (a) {
        if (a.modelId) r.modelId = a.modelId
        r.note = a.note || ''
      }
      r.name = runTitle(r.modelId, scenByRun.get(r.id) || '', r.createdAt)
    }
    store.setRuns(runsList)
    // The list arrives as stubs (rows: []); drop stale hydration marks so
    // the watch below re-fetches details for the freshly replaced runs.
    hydratedRuns.clear()
    syncLegacyAnnotations(runsList)
    snapshotAnnotations()
    // Re-open the persisted detail panel now that runs exist
    if (ui.value.resultRunId) {
      if (runsList.some((r) => r.id === ui.value.resultRunId)) {
        hydrateRun(ui.value.resultRunId)
      } else {
        store.updateUI({ resultRunId: null })
      }
    }
    maybeReattachRunning()
  } catch (error) {
    console.error('Failed to load runs from backend:', error)
    store.setRuns([])
  }
}

// ===== Annotation sync: persist modelId / note edits to the DB =====
let annotSnapshot: Record<string, string> = {}
function sigOf(r: Run) {
  // r.name is deliberately absent: it is derived from backend data, so
  // including it would report a change that the user never made.
  return `${r.modelId}|${r.note}`
}
function snapshotAnnotations() {
  annotSnapshot = {}
  for (const r of store.runs) annotSnapshot[r.id] = sigOf(r)
}
function putAnnotation(r: Run) {
  fetch(`/api/runs/${r.id}/annotate`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ model_id: r.modelId, note: r.note }),
  }).catch((e) => console.error('annotate persist failed:', e))
}
function syncLegacyAnnotations(list: Run[]) {
  // localStorage overrides made before DB persistence existed: push once.
  // Entries that merely echo the backend's own model are not overrides and are
  // skipped — pushing them re-created rows deleted from the database.
  const annot = store.loadAnnotations()
  for (const r of list) {
    const a = annot[r.id]
    if (a && (a.modelId !== r.backendModelId || a.note)) putAnnotation(r)
  }
}
watch(
  () => store.runs,
  (runs) => {
    for (const r of runs) {
      const sig = sigOf(r)
      if (annotSnapshot[r.id] !== undefined && annotSnapshot[r.id] !== sig) {
        putAnnotation(r)
      }
      annotSnapshot[r.id] = sig
    }
  },
  { deep: true },
)

// After a page refresh the run keeps executing on the backend. If one is
// still "running", reattach the live telemetry: backfill completed points
// via the detail endpoint, then resume the SSE stream.
async function maybeReattachRunning() {
  if (live.value.active || eventSubscription) return
  const running = runs.value.find((r) => r.status === 'running')
  if (!running) return
  try {
    await hydrateRun(running.id)
    const full = runs.value.find((r) => r.id === running.id) || running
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
  }
}

// Backend runs arrive as stubs (rows: []); when the user selects one in
// ResultsView, fetch /api/runs/:id and map points → rows so tiles/charts/
// table can render.
const hydratedRuns = new Set<string>()
async function hydrateRun(id: string | null) {
  if (!id || hydratedRuns.has(id)) return
  const existing = runs.value.find((r) => r.id === id)
  if (!existing) return
  if (existing.rows.length) {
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
      runs.value.map((r) =>
        r.id === id
          ? {
              ...r,
              rows,
              config: {
                ...r.config,
                lengths: d.config?.contexts || [],
                // Scenarios too: without them a rehydrated run looks
                // single-scenario and the per-scenario tables / chips lose
                // their labels mid-run.
                scenarios: d.config?.scenarios || [],
                repeats: d.config?.repeats || 1,
                maxTokens: d.config?.max_tokens || r.config.maxTokens,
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
  () => ui.value.resultRunId,
  (id) => {
    hydrateRun(id)
  },
  { immediate: true },
)

// ===== Hash-router ↔ store sync =====
// The URL carries the active view (#/bench, #/results, #/results/:runId,
// #/compare): refresh, back/forward and deep links all work. Both watchers
// are guarded so route→store and store→route never echo each other.
const route = useRoute()
const routerNav = useRouter()

// route → store
watch(
  () => [route.name, route.params.runId] as const,
  ([name, runId]) => {
    if (!name) return // router not ready yet (START_LOCATION)
    const v = name === 'results-run' ? 'results' : String(name)
    if (v !== 'bench' && v !== 'results' && v !== 'compare') return
    if (store.currentView !== v) store.switchView(v)
    if (v === 'results' && typeof runId === 'string' && runId && ui.value.resultRunId !== runId) {
      store.updateUI({ resultRunId: runId })
    }
  },
  { immediate: true },
)

// store → route
watch(currentView, (v) => {
  if (route.name === v || (route.name === 'results-run' && v === 'results')) return
  routerNav.push('/' + v)
})
watch(
  () => ui.value.resultRunId,
  (id) => {
    if (route.name !== 'results' && route.name !== 'results-run') return
    const target = id ? `/results/${encodeURIComponent(id)}` : '/results'
    if (route.path !== target) routerNav.push(target)
  },
)

// Detail rows are only needed by the results / compare views; hydrate
// lazily when those views open instead of firing /api/runs/:id on boot.
// BenchView's 测试记录 panel shows the most recent run, so that one still
// needs its rows on the bench view.
watch(
  [currentView, runs],
  () => {
    if (currentView.value === 'results' || currentView.value === 'compare') {
      runs.value.forEach((r) => hydrateRun(r.id))
    } else if (runs.value.length) {
      hydrateRun(runs.value[0].id)
    }
  },
  { immediate: true },
)

function switchView(view: string) {
  store.switchView(view)
}

function handleTabChange(view: string) {
  switchView(view)
}

async function startTest() {
  if (liveActive.value) {
    stopTest()
    return
  }

  const sel = selection.value
  const provider = providers.value.find((p) => p.id === sel.providerId)
  if (!provider) {
    ElMessage.warning('请先添加并选择一个服务商')
    return
  }

  if (!sel.modelId.trim()) {
    ElMessage.warning('请选择或输入要测试的模型 ID')
    return
  }

  // Without a scenario the backend would silently coerce the run to "creative"
  // (buildMessages fallback), so an empty selection must be caught here.
  if (!sel.scenarios?.length) {
    ElMessage.warning('至少选择一个测试场景')
    return
  }

  if (!sel.lengths.length) {
    ElMessage.warning('至少选择一个上下文长度')
    return
  }

  try {
    // Convert selection to API request format
    const apiRequest = convertStartRunRequest(sel, provider)

    // Start run via backend API
    const response = await api.startRun(apiRequest)
    const runId = response.run_id

    // Clear the previous run's leftovers immediately: 测试记录 must not keep
    // showing the last run's rows while the new one is starting up (the first
    // point can take seconds to arrive). Reset the same fields onCfg resets.
    live.value.run = null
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

    // Start listening to SSE events
    startEventSubscription(runId)

    // Start the test
    live.value.active = true
    store.updateLiveRun({ id: runId })
    ElMessage.success(`测速任务已启动 (Run ID: ${runId})`)
  } catch (error) {
    ElMessage.error(`启动测速失败: ${error instanceof Error ? error.message : String(error)}`)
  }
}

async function stopTest() {
  if (liveActive.value && liveRunId.value) {
    try {
      // Stop run via backend API
      await api.stopRun(liveRunId.value)

      // Stop event subscription
      if (eventSubscription) {
        eventSubscription()
        eventSubscription = null
      }

      live.value.active = false
      live.value.cancelled = true
      store.updateLiveRun({ id: null })
      ElMessage.info('测速任务已停止')
    } catch (error) {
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

function updateSel(updates: Partial<Selection>) {
  store.updateSelection(updates)
}

function addProvider() {
  store.openProviderDialog()
}

async function handleProviderSave(provider: any, shouldLoadModels: boolean) {
  try {
    if (editingProvider.value) {
      // Edit mode: update existing provider via API
      const response = await fetch(`/api/providers/${editingProvider.value.id}`, {
        method: 'PUT',
        headers: {
          'Content-Type': 'application/json',
        },
        body: JSON.stringify({
          Name: provider.name,
          Kind: provider.kind,
          BaseURL: provider.baseUrl,
          APIKey: provider.apiKey,
        }),
      })

      if (!response.ok) {
        const error = await response.json()
        throw new Error(error.error || '更新供应商失败')
      }

      // Update local state via store
      const providerIndex = providers.value.findIndex((p) => p.id === editingProvider.value!.id)
      if (providerIndex !== -1) {
        providers.value[providerIndex] = {
          ...providers.value[providerIndex],
          name: provider.name,
          kind: provider.kind,
          baseUrl: provider.baseUrl,
          apiKey: provider.apiKey,
        }
      }
      store.closeProviderDialog()
    } else {
      // Add mode: create new provider via API.
      // ProviderID is generated server-side; the response carries it back.
      const response = await fetch('/api/providers', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
        },
        body: JSON.stringify({
          Name: provider.name,
          Kind: provider.kind,
          BaseURL: provider.baseUrl,
          APIKey: provider.apiKey,
        }),
      })

      if (!response.ok) {
        const error = await response.json()
        throw new Error(error.error || '创建供应商失败')
      }

      const createdProvider = await response.json()

      // Add to local state via store
      const newProvider: Provider = {
        id: createdProvider.ProviderID,
        name: createdProvider.Name,
        kind: createdProvider.Kind as 'sim' | 'openai',
        baseUrl: createdProvider.BaseURL,
        apiKey: createdProvider.APIKey,
        models: [],
        status: 'idle',
        err: '',
        loadedAt: 0,
      }
      providers.value.push(newProvider)

      if (shouldLoadModels) {
        // Automatically load models for the new provider
        await loadModels(newProvider.id)
      }

      store.closeProviderDialog()
    }

    ElMessage.success(editingProvider.value ? '供应商已更新' : '供应商已添加')
  } catch (error: any) {
    ElMessage.error(error.message || '操作失败')
  }
}

function editProvider(providerId: string) {
  const provider = providers.value.find((p) => p.id === providerId)
  if (!provider) return

  // Set the provider to edit and show the dialog
  store.openProviderDialog(provider)
}

async function delProvider(providerId: string) {
  ElMessageBox.confirm('确定要删除这个服务商吗？', '确认删除', {
    confirmButtonText: '确定',
    cancelButtonText: '取消',
    type: 'warning',
  }).then(async () => {
    try {
      // Call backend API to delete provider
      const response = await fetch(`/api/providers/${providerId}`, {
        method: 'DELETE',
      })

      if (!response.ok) {
        const error = await response.json()
        throw new Error(error.error || '删除供应商失败')
      }

      // Remove from local state
      const index = providers.value.findIndex((p) => p.id === providerId)
      if (index > -1) {
        providers.value.splice(index, 1)
        ElMessage.success('服务商已删除')
      }
    } catch (error: any) {
      ElMessage.error(error.message || '删除失败')
    }
  })
}

async function loadModels(providerId: string) {
  const provider = providers.value.find((p) => p.id === providerId)
  if (!provider || provider.kind === 'sim') return

  provider.status = 'loading'

  try {
    // Call backend API to load models
    const response = await fetch(`/api/providers/${providerId}/models`, {
      method: 'POST',
    })

    if (!response.ok) {
      const error = await response.json()
      throw new Error(error.error || '加载模型失败')
    }

    const data = await response.json()
    const models = data.models || []

    if (!models.length) {
      throw new Error('返回模型列表为空')
    }

    // Update provider with models
    provider.models = models.sort()
    provider.status = 'ready'
    provider.loadedAt = Date.now()
    provider.err = ''

    ElMessage.success(`已加载 ${models.length} 个模型`)
  } catch (error: any) {
    provider.status = 'error'
    provider.err = friendlyError(error, provider.baseUrl)
    ElMessage.error(provider.err)
  }
}

function pickModel(providerId: string, modelId: string) {
  store.updateSelection({ providerId, modelId })
}

function selectRun(runId: string) {
  store.updateUI({ resultRunId: runId, lengthTab: 'avg' })
  switchView('results')
}

function toggleCompare(runId: string) {
  const ids = ui.value.compareIds
  const index = ids.indexOf(runId)

  if (index > -1) {
    ids.splice(index, 1)
  } else {
    if (ids.length >= 8) {
      ids.shift()
      ElMessage.info('对比最多 8 组，已替换最早一组')
    }
    ids.push(runId)
  }
}

function exportRun(runId: string) {
  const run = runs.value.find((r) => r.id === runId)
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

function deleteRun(runId: string) {
  ElMessageBox.confirm('确定要删除这组测试数据吗？', '确认删除', {
    confirmButtonText: '确定',
    cancelButtonText: '取消',
    type: 'warning',
  }).then(async () => {
    try {
      const res = await fetch(`/api/runs/${runId}`, { method: 'DELETE' })
      if (!res.ok) throw new Error(`delete ${res.status}`)
      store.setRuns(runs.value.filter((r) => r.id !== runId))
      hydratedRuns.delete(runId)
      if (ui.value.resultRunId === runId) store.updateUI({ resultRunId: null })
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
    store.setRuns(runs.value.filter((r) => !okIds.includes(r.id)))
    okIds.forEach((id) => hydratedRuns.delete(id))
    if (ui.value.resultRunId && okIds.includes(ui.value.resultRunId)) {
      store.updateUI({ resultRunId: null })
    }
  }
  const failed = runIds.length - okIds.length
  if (failed) ElMessage.error(`${failed} 组删除失败`)
  else ElMessage.success(`已删除 ${okIds.length} 组数据`)
}

function updateUI(updates: Partial<UIState>) {
  store.updateUI(updates)
}

function updateMetric(metric: string) {
  store.updateUI({ metric })
}

function removeCompare(runId: string) {
  const ids = ui.value.compareIds
  const index = ids.indexOf(runId)
  if (index > -1) {
    ids.splice(index, 1)
  }
}

function getCompareRuns(): Run[] {
  return runs.value.filter((r) => ui.value.compareIds.includes(r.id))
}

function friendlyError(error: any, baseUrl: string): string {
  if (error.name === 'AbortError') return '已中止'

  const msg = String(error.message || error)
  if (/Failed to fetch|NetworkError|Load failed/i.test(msg)) {
    return `网络 / CORS 失败：无法连接 ${baseUrl || '服务端'}。请确认服务已启动并允许跨域`
  }
  if (/401|Unauthorized/i.test(msg)) return '鉴权失败 (401)：请检查 API Key'
  if (/404/.test(msg)) return '接口不存在 (404)：请确认 Base URL 以 /v1 结尾'
  if (/429/.test(msg)) return '请求被限流 (429)：请稍后重试或降低并发'

  return msg
}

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

// SSE event subscription for backend API
let eventSubscription: (() => void) | null = null
// Tracks the last tick's (ctx, req) key so we can restart the live chart
// when a new request / context tier begins.
let lastTickKey: string | null = null

function startEventSubscription(runId: string) {
  // Subscribe to backend SSE events
  eventSubscription = api.subscribeToEvents(runId, {
    onCfg: (data) => {
      console.log('Config event:', data)
      // Update live run config and reset the streaming preview for the new run.
      // The backend wraps the config under data.cfg: {type, started_at, cfg}.
      live.value.config = data.cfg || data
      live.value.preview = ''
      live.value.points = []
      live.value.wallT0 = Date.now()
      lastTickKey = null
    },
    onTick: (data) => {
      console.log('Tick event:', data)
      // Update live metrics based on backend data structure
      // Backend sends: {type, model, scenario, ctx, conc, req, phase, tokens, speed, ttft_ms, elapsed_ms}
      // Frontend live ref: {ttft, speed, tokens, phase, cur, done, total, run}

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

      // Update current context info. scenario carries the tier the current
      // request belongs to, so the preview header can name it during a
      // multi-scenario run.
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
      console.log('Status event:', data)
      // Update phase based on status message
      if (data.msg && data.msg.includes('RTT')) {
        live.value.phase = '校准中'
      }
    },
    onPoint: (data) => {
      console.log('Point event:', data)
      // Same mapping as the detail fetch — pointToRow is the single source.
      const point = data.point || data
      const row = pointToRow(point)

      // Initialize run if it doesn't exist
      if (!live.value.run) {
        // Convert backend cfg (contexts/repeats/max_tokens) into the frontend
        // Run.config format (lengths/repeats/maxTokens) so the progress bar works.
        const cfg = live.value.config || {}
        live.value.run = {
          id: String(Date.now()),
          name: '测速运行',
          providerKind: 'openai',
          color: '#22d3ee',
          providerName: cfg.providerName || '—',
          baseUrl: cfg.baseUrl || '—',
          note: '',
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

      // Add row to run (guard against duplicates when reconnecting:
      // a point may already exist from the detail backfill). len+rep is not
      // unique in a multi-scenario run — the backend emits one point per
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

        // Update progress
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
    onStopped: (data) => {
      console.log('Stopped event:', data)
      live.value.active = false
      live.value.cancelled = true
      store.updateLiveRun({ id: null })
      if (eventSubscription) {
        eventSubscription()
        eventSubscription = null
      }
      // Refresh the run list so the stopped run shows up in 结果分析
      void loadRunsFromBackend()
      ElMessage.info('测速任务已停止')
    },
    onFinished: (data) => {
      console.log('Finished event:', data)
      live.value.active = false
      live.value.finalized = true
      store.updateLiveRun({ id: null })
      if (eventSubscription) {
        eventSubscription()
        eventSubscription = null
      }
      // The backend persists the run before emitting "finished", so the
      // fresh list now contains it — refresh 结果分析 without a page reload.
      void loadRunsFromBackend()
      ElMessage.success(`测速任务完成 (${live.value.run?.rows.length || 0} 个测试点)`)
    },
    onError: (error) => {
      console.error('SSE error:', error)
      ElMessage.error(`连接错误: ${error.message}`)
      live.value.active = false
      store.updateLiveRun({ id: null })
      if (eventSubscription) {
        eventSubscription()
        eventSubscription = null
      }
    },
  })
}

// Cleanup on unmount
onBeforeUnmount(() => {
  if (eventSubscription) {
    eventSubscription()
    eventSubscription = null
  }
})
</script>

<style scoped>

/* Flush panels: :deep() is required because tokenpulse.css and Element Plus
   live outside this component's scope. */
:deep(.el-card__body),
:deep(.el-card__header) {
  padding-left: 0;
  padding-right: 0;
}

/* Detail panel keeps side padding: tiles / meta / tabs / table / actions
   shouldn't touch the card border. */
:deep(.detail-panel .el-card__body) {
  padding-left: 16px;
  padding-right: 16px;
}
/* Context browser card keeps full breathing room (tabs / charts / table). */
:deep(.context-panel .el-card__body) {
  padding: 14px 16px 16px;
}

:deep(.detail-panel .el-card__header) {
  padding-left: 16px;
  padding-right: 16px;
}

:deep(.context-panel .el-card__header) {
  padding-left: 16px;
  padding-right: 16px;
}
:deep(.runs-panel .el-card__body) {
  padding: 12px 16px 16px;
}
:deep(.runs-panel .el-card__header) {
  padding-left: 16px;
  padding-right: 16px;
}

/* Bench view cards: restore side padding zeroed by the global flush rule */
:deep(.providers-panel .el-card__body),
:deep(.config-panel .el-card__body),
:deep(.monitor-panel .el-card__body),
:deep(.live-panel .el-card__body) {
  padding: 12px 16px 16px;
}
:deep(.providers-panel .el-card__header),
:deep(.config-panel .el-card__header),
:deep(.monitor-panel .el-card__header),
:deep(.live-panel .el-card__header) {
  padding-left: 16px;
  padding-right: 16px;
}

/* Compare view cards: restore side padding zeroed by the global flush rule */
:deep(.picker-panel .el-card__body),
:deep(.tables-panel .el-card__body) {
  padding: 12px 16px 16px;
}
:deep(.picker-panel .el-card__header),
:deep(.tables-panel .el-card__header) {
  padding-left: 16px;
  padding-right: 16px;
}

:deep(.chart-panel .el-card__body) {
  padding: 12px 16px 16px;
}
:deep(.chart-panel .el-card__header) {
  padding-left: 16px;
  padding-right: 16px;
}

:deep(.annot-panel .el-card__body) {
  padding: 12px 16px 16px;
}
:deep(.annot-panel .el-card__header) {
  padding-left: 16px;
  padding-right: 16px;
}

/* Theme toggle button in the nav */
.theme-toggle {
  background: var(--btn-bg);
  border: 1px solid var(--line2);
  color: var(--dim);
}
.theme-toggle:hover,
.theme-toggle:focus {
  background: var(--btn-bg);
  border-color: var(--cyan);
  color: var(--cyan);
}
</style>
