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
        <el-tooltip content="回到测速台" placement="bottom">
          <div class="logo" @click="switchView('bench')">
            <!-- Brand SVG (same file as the favicon): the gradient tile,
                 token bars and pulse waveform are baked into the graphic,
                 so .logo-mark no longer paints its own background. -->
            <img class="logo-img" src="/static/favicon.svg" alt="Token Pulse" />
            <div>
              <div class="logo-word">TOKEN<b>PULSE</b></div>
              <div class="logo-sub">LLM INFERENCE BENCH · 推理测速台</div>
            </div>
          </div>
        </el-tooltip>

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
          <el-tooltip
            :content="theme === 'dark' ? '切换到浅色主题' : '切换到深色主题'"
            placement="bottom"
          >
            <el-button class="theme-toggle" circle @click="toggleTheme">
              <el-icon><Sunny v-if="theme === 'dark'" /><Moon v-else /></el-icon>
            </el-button>
          </el-tooltip>

          <el-button
            v-if="liveActive"
            class="live-chip"
            type="success"
            @click="switchView('bench')"
          >
            <span class="pulse-dot"></span>
            <span class="lc-t">{{ live.recheckSrc ? '重测中' : '测速中' }}</span>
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
          @recheck-tier="recheckTier"
          @recheck-failed="recheckFailed"
          @add-provider="addProvider"
          @edit-provider="editProvider"
          @del-provider="delProvider"
          @load-models="loadModels"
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
          @recheck-run="recheckRun"
          @recheck-tier="recheckTier"
          @recheck-failed="recheckFailed"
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
      <RequestDetail v-if="selectedRequest" :request="selectedRequest" :run-id="drawerRunId" />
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
// App shell: theme, navigation, and the wiring between the three views and
// the app-level logic. All heavy lifting lives in composables/:
//   useLiveRun    — live telemetry state, SSE subscription, start/stop
//   useRunsData   — providers/runs fetching, hydration, annotations, CSV/delete
//   useProviders  — provider CRUD + model-list loading
import { ref, computed, onMounted, onUnmounted, watch } from 'vue'
import { storeToRefs } from 'pinia'
import { ElMessage } from 'element-plus'
import { Lightning, TrendCharts, Switch, Sunny, Moon } from '@element-plus/icons-vue'
import { applyTheme, currentTheme, type Theme } from '../../theme'

import BenchView from './bench/BenchView.vue'
import ResultsView from './results/ResultsView.vue'
import CompareView from './compare/CompareView.vue'
import RequestDetail from './common/RequestDetail.vue'
import ProviderDialog from './common/ProviderDialog.vue'
import { useTokenPulseStore, MAX_COMPARE, type Run, type Selection, type UIState } from './store'
import { useRoute, useRouter } from 'vue-router'
import { useLiveRun } from './composables/useLiveRun'
import { useRunsData } from './composables/useRunsData'
import { useProviders } from './composables/useProviders'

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
  showProviderDialog,
  editingProvider,
  showDrawer,
  drawerTitle,
  selectedRequest,
  drawerRunId,
} = storeToRefs(store)

// ===== App logic composables =====
// useRunsData needs the live engine's reattach hook, useLiveRun needs the
// run-list refresh on finished/stopped; the cycle is broken by wiring the two
// callbacks after construction.
const liveRun = useLiveRun()
const runsData = useRunsData({
  reattachRunning: liveRun.reattachRunning,
  attachRecheck: liveRun.attachRecheck,
})
liveRun.setOnRunSettled(async () => {
  await runsData.loadRunsFromBackend()
})

const { handleProviderSave, editProvider, delProvider, loadModels } = useProviders()
// Auto re-measure is owned by the server (auto_recheck on the run config,
// internal/server/auto_recheck.go): it drives the corrected re-measure chain
// once a run settles, independent of any open tab. The UI surfaces the opt-in
// toggle, refreshes the run list, and follows the chain's live progress: re-
// measure runs stay hidden from /api/runs, so useRunsData polls
// /api/rechecks/active on each list refresh and attaches the monitor to a
// running auto re-measure (same live state as a user-initiated one).
const {
  exportRun,
  deleteRun,
  bulkDelete,
  recheckRun,
  recheckTier: recheckTierApi,
  recheckFailed,
} = runsData

// Single-tier re-measurement entry point: failed tiers (e.g. a hard 400
// overflow, which produces no ledger observation) get a fresh single-tier run
// instead of waiting for a whole-matrix re-run.
function recheckTier(p: { run_id: string; scenario: string; ctx: number }) {
  recheckTierApi(p.run_id, p.scenario, p.ctx)
}

const live = liveRun.live
const liveActive = liveRun.liveActive
const liveTime = liveRun.liveTime

const footerStats = computed(() => {
  const runsCount = runs.value?.length || 0
  const providersCount = providers.value?.length || 0
  return `${runsCount} 组测试 · ${providersCount} 个服务商`
})

onMounted(() => {
  runsData.loadState()
  liveRun.startLoop()
})

// Watch selection and save to localStorage whenever it changes
watch(
  () => selection.value,
  (newSelection) => {
    localStorage.setItem('tokenpulse-selection', JSON.stringify(newSelection))
  },
  { deep: true },
)

onUnmounted(() => {
  liveRun.stopLoop()
})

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

function switchView(view: string) {
  store.switchView(view)
}

function handleTabChange(view: string) {
  switchView(view)
}

async function startTest() {
  if (liveActive.value) {
    await liveRun.stopTest()
    return
  }
  await liveRun.startTest()
}

function stopTest() {
  void liveRun.stopTest()
}

function updateSel(updates: Partial<Selection>) {
  store.updateSelection(updates)
}

function addProvider() {
  store.openProviderDialog()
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
    if (ids.length >= MAX_COMPARE) {
      ids.shift()
      ElMessage.info(`对比最多 ${MAX_COMPARE} 组，已替换最早一组`)
    }
    ids.push(runId)
  }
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

// The compare selection now survives refreshes; deleted runs must not linger
// in it — the 8-slot cap would let a stale id crowd out a real one.
watch(runs, (list) => {
  const alive = new Set((list || []).map((r) => r.id))
  const kept = ui.value.compareIds.filter((id) => alive.has(id))
  if (kept.length !== ui.value.compareIds.length) ui.value.compareIds = kept
})

function getCompareRuns(): Run[] {
  return runs.value.filter((r) => ui.value.compareIds.includes(r.id))
}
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
