<template>
  <el-card ref="panelRef" class="panel context-panel" shadow="never">
    <template #header>
      <div class="p-head">
        <el-icon><TrendCharts /></el-icon>
        <div>
          <div class="p-kicker">Context Browser</div>
          <div class="p-title">按上下文长度浏览</div>
        </div>
        <!-- Same layout as the bench records header: model ID ellipsizes when
             long, trailing timestamp stays intact. -->
        <el-tooltip :content="props.run?.name || ''" placement="top">
          <span class="dim run-name" style="font-size: 11.5px">
            <span class="run-name-id">{{ runNameParts.id }}</span>
            <span v-if="runNameParts.time" class="run-name-time">{{ runNameParts.time }}</span>
          </span>
        </el-tooltip>
        <span class="spacer"></span>
        <el-button size="small" :loading="sharing" @click="sharePanel">
          <el-icon><Share /></el-icon>
          分享
        </el-button>
      </div>
    </template>

    <!-- Scenario Switch: only for runs that measured more than one
         scenario. Clicking 写作/开发 scopes the length tabs, charts and
         detail table to that scenario; 全部 clears the filter. -->
    <div v-if="multiScenarioSwitch" class="len-tabs scen-switch">
      <el-button size="small" @click="scenarioFilter = ''">
        <div class="len-tab" :class="{ on: scenarioFilter === '' }">
          <span class="lt-l">全部</span>
        </div>
      </el-button>
      <el-button v-for="sc in runScenarios" :key="sc" size="small" @click="scenarioFilter = sc">
        <div class="len-tab" :class="{ on: scenarioFilter === sc }">
          <span class="lt-l">{{ scenarioShort(sc) }}</span>
        </div>
      </el-button>
    </div>

    <!-- Length Tabs -->
    <div class="len-tabs" style="margin-bottom: 13px">
      <el-button size="small" @click="props.ui.lengthTab = 'avg'">
        <div class="len-tab" :class="{ on: props.ui.lengthTab === 'avg' }">
          <span class="lt-l">综合平均</span>
          <span class="lt-v">{{
            getRunAvgScoped(props.run)?.decTps
              ? formatTps(getRunAvgScoped(props.run)!.decTps) + ' t/s'
              : '—'
          }}</span>
        </div>
      </el-button>

      <el-button
        v-for="len in props.run.config.lengths"
        :key="len"
        size="small"
        @click="props.ui.lengthTab = len"
      >
        <div class="len-tab" :class="{ on: props.ui.lengthTab === len }">
          <span class="lt-l">{{ formatLength(len) }}</span>
          <span class="lt-v">{{
            getLenAvgScoped(props.run, len)?.decTps
              ? formatTps(getLenAvgScoped(props.run, len)!.decTps) + ' t/s'
              : '—'
          }}</span>
        </div>
      </el-button>
    </div>

    <!-- Charts -->
    <div class="charts-row">
      <div class="chart-box">
        <div class="chart-scroll">
          <div ref="ttftChart" style="height: 260px"></div>
        </div>
      </div>

      <div class="chart-box">
        <div class="chart-scroll">
          <div ref="decodeChart" style="height: 260px"></div>
        </div>
      </div>
    </div>

    <div class="table-scroll">
      <PointsTables
        :rows="selectedRows"
        :error-rows="props.run.rows.filter((r: Row) => !r.ok)"
        :run-id="props.run.id"
        :recheck-enabled="recheckEnabled"
        :show-scenario-column="multiScenario && !scenarioFilter"
        @recheck-tier="(p) => $emit('recheck-tier', p)"
        @row-click="(r) => handleRowClick(r)"
      />
    </div>
  </el-card>
</template>

<script setup lang="ts">
// 按上下文长度浏览 panel: scenario switch, length tabs, the two ECharts
// panels, and the detail / error tables. Owns the scenarioFilter state; the
// length tab lives in the shared UI state (props.ui.lengthTab).
import { ref, computed, watch, onMounted, onUnmounted, nextTick } from 'vue'
import { TrendCharts, Share } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import { toPng } from 'html-to-image'
import { formatLength, formatTps, scenarioShort } from '../format'
import { runAvg, type RunAvg } from '../avg'
import { useTokenPulseStore, type Run } from '../store'
import type { BenchRow as Row } from '../api'
import PointsTables from '../common/PointsTables.vue'
import { buildTtftOption, buildDecodeOption, type LenAvg } from './chartOptions'

const store = useTokenPulseStore()

const props = defineProps<{
  run: Run
  ui: any
}>()

// Split the run name at the “·” separator so the model-ID half can ellipsize
// while the timestamp half stays fully visible (same as the bench records).
const runNameParts = computed(() => {
  const n = props.run?.name || ''
  const i = Math.max(n.indexOf('·'), n.indexOf('•'))
  if (i === -1) return { id: n, time: '' }
  return { id: n.slice(0, i).trim(), time: '·' + n.slice(i + 1) }
})

defineEmits<{
  'row-click': [Row]
  'recheck-tier': [payload: { run_id: string; scenario: string; ctx: number }]
}>()

// Re-measure entries open only once the run is over (README 宗旨 #3):
// mid-run rows are half-known and the ledger is still learning.
const recheckEnabled = computed(() => !['pending', 'running'].includes(String(props.run.status)))

const decodeChart = ref<HTMLElement>()
const ttftChart = ref<HTMLElement>()
let decodeInst: any = null
let ttftInst: any = null
let chartRO: ResizeObserver | null = null

/** True when the selected run covers more than one scenario, in which case the
 *  tables gain a 场景 column — len+rep no longer identify a row on their own. */
const multiScenario = computed(() => {
  const rows = (props.run?.rows || []) as Row[]
  return new Set(rows.map((r) => r.scenario).filter(Boolean)).size > 1
})

/** The distinct scenarios the run actually measured, derived from its rows
 *  (see RunDetailPanel for why run.name cannot be used). */
const runScenarios = computed(() => {
  const rows = (props.run?.rows || []) as Row[]
  return [...new Set(rows.map((r) => r.scenario).filter(Boolean))].sort()
})

// Scenario switch for multi-scenario runs: '' = all scenarios, otherwise one
// scenario id. The switch pills render only when there is more than one;
// charts and length-tab averages respect it so every figure on the panel
// describes the selected scenario.
//
// Default for a multi-scenario run is 开发 (code): the two scenarios are
// compared side by side, and picking one up front keeps the length tabs /
// charts / table internally consistent from the first paint instead of
// opening on the blended 全部 view. Falls back to the first measured
// scenario when a run has no code data, and to '' for single-scenario runs.
function defaultScenarioFilter(run: Run | undefined): string {
  const scens = run?.config?.scenarios?.length
    ? run.config.scenarios
    : ([
        ...new Set(((run?.rows || []) as Row[]).map((r) => r.scenario).filter(Boolean)),
      ] as string[])
  if (scens.length <= 1) return ''
  return scens.includes('code') ? 'code' : scens[0]
}

const scenarioFilter = ref(defaultScenarioFilter(props.run))
const multiScenarioSwitch = computed(() => runScenarios.value.length > 1)
watch(
  () => props.run,
  () => {
    scenarioFilter.value = defaultScenarioFilter(props.run)
  },
  // Reset on run change: a scenario id from the previous run may not exist in
  // the new one, and keeping it would silently empty the panel.
)

const selectedRows = computed(() => {
  if (!props.run) return []

  const tab = props.ui.lengthTab
  let rows = props.run.rows

  // Scenario switch: when the run covers several scenarios and the user picked
  // one (or the All pill is on — same thing), the detail table shows only that
  // scenario's rows. '' = all scenarios.
  if (scenarioFilter.value) {
    rows = rows.filter((r: Row) => r.scenario === scenarioFilter.value)
  }

  if (tab === 'avg') {
    return rows
  }

  const len = parseInt(tab)
  return rows.filter((r: Row) => r.len === len)
})

// Thin adapter over the shared runAvg(): the Scoped variants apply the
// scenario switch, so every figure on this panel describes the selected
// scenario.
function scenarioRows(run: Run): Row[] {
  const rows = run.rows as Row[]
  return scenarioFilter.value ? rows.filter((r) => r.scenario === scenarioFilter.value) : rows
}

function getRunAvgScoped(run: Run): RunAvg | null {
  return runAvg(scenarioRows(run))
}

function getLenAvgScoped(run: Run, len: number): any {
  const rows = scenarioRows(run).filter((r) => r.len === len)
  if (!rows.length) return null

  return runAvg(rows)
}

function handleRowClick(row: Row) {
  // Open the request-detail drawer (metrics + forensic artifact downloads);
  // the drawer's payload/response endpoints key on this panel's run.
  store.openDrawer(
    `档位详情 · ${scenarioShort(row.scenario) || row.scenario} · ctx=${row.len}`,
    row,
    props.run.id,
  )
}

// Share button: rasterize this panel (html-to-image embeds the ECharts
// canvases via toDataURL and lets the browser render the modern CSS as-is)
// and hand the PNG to the OS share sheet when the browser supports file
// sharing; otherwise fall back to downloading it.
const panelRef = ref<any>()
const sharing = ref(false)

function shareFileName(): string {
  const sc = scenarioFilter.value ? scenarioShort(scenarioFilter.value) : '全部'
  const tab = props.ui.lengthTab === 'avg' ? '综合平均' : formatLength(Number(props.ui.lengthTab))
  const name = (props.run?.name || 'run').replace(/\s+/g, '-')
  return `tokenpulse-${name}-${sc}-${tab}.png`
}

async function sharePanel() {
  const el = panelRef.value?.$el as HTMLElement | undefined
  if (!el || sharing.value) return
  sharing.value = true
  try {
    // The card paints a gradient over the page bg; fill the canvas with the
    // page color so the PNG reads like the screen in either theme.
    const base = {
      pixelRatio: 2,
      backgroundColor: getComputedStyle(document.body).backgroundColor || '#05070d',
    }
    // html-to-image embeds webfonts by re-fetching the Google Fonts CSS and
    // files; when the CDN is unreachable that rejects and kills the snapshot.
    // Only embed when the page actually loaded the faces (then the fetch hits
    // the HTTP cache), and retry font-free if embedding still fails.
    const fontsLoaded = !!document.fonts?.check?.('12px "JetBrains Mono"')
    // Entrance animations would restart at opacity 0 inside the static SVG
    // snapshot; suppress them for the capture (see .tp-capturing in css).
    el.classList.add('tp-capturing')
    let dataUrl: string
    try {
      dataUrl = await toPng(el, { ...base, skipFonts: !fontsLoaded })
    } catch {
      dataUrl = await toPng(el, { ...base, skipFonts: true })
    } finally {
      el.classList.remove('tp-capturing')
    }
    const blob = await (await fetch(dataUrl)).blob()
    const file = new File([blob], shareFileName(), { type: 'image/png' })
    if (navigator.canShare?.({ files: [file] })) {
      await navigator.share({ files: [file], title: 'TokenPulse · Context Browser' })
    } else {
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = file.name
      a.click()
      // Revoke only after the download has started; revoking synchronously
      // can cancel the blob fetch in some browsers.
      setTimeout(() => URL.revokeObjectURL(url), 4000)
      ElMessage.success('浏览器不支持直接分享，已下载截图 PNG')
    }
  } catch (err: any) {
    // AbortError = the user dismissed the share sheet; not an error to report.
    if (err?.name !== 'AbortError') ElMessage.error('截图分享失败：' + (err?.message || err))
  } finally {
    sharing.value = false
  }
}

function getLenAverages(run: Run): LenAvg[] {
  const out: LenAvg[] = []

  for (const len of run.config.lengths) {
    const avg = getLenAvgScoped(run, len)
    if (avg) {
      out.push({ len, decTps: avg.decTps, ttft: avg.ttft, pfillTps: avg.pfillTps, dec: avg.dec })
    }
  }

  return out
}

function renderCharts(retried = false) {
  if (!props.run || !decodeChart.value || !ttftChart.value) return

  const byLen = getLenAverages(props.run)
  const ttftOption = buildTtftOption(byLen, formatLength)
  const decodeOption = buildDecodeOption(byLen, formatLength)

  // Initialize/reuse chart instances. Re-initializing an already-bound
  // dom produces a dead canvas, and initializing mid view-transition
  // bakes in a wrong size — reuse the instance and resize instead.
  import('echarts')
    .then((echarts) => {
      if (!decodeChart.value || !ttftChart.value) return
      if (!decodeInst || decodeInst.isDisposed?.()) decodeInst = echarts.init(decodeChart.value)
      if (!ttftInst || ttftInst.isDisposed?.()) ttftInst = echarts.init(ttftChart.value)
      decodeInst.setOption(decodeOption, true)
      ttftInst.setOption(ttftOption, true)
      nextTick(() => {
        decodeInst?.resize()
        ttftInst?.resize()
      })
      // The boxes can gain their layout after this tick (view hidden during
      // a transition, background tab, late CSS): echarts.init on a
      // zero-sized dom warns and leaves a dead canvas, so resize whenever
      // the container actually gets a size instead of trusting one tick.
      if (!chartRO) {
        chartRO = new ResizeObserver(() => {
          if (decodeInst && !decodeInst.isDisposed?.()) decodeInst.resize()
          if (ttftInst && !ttftInst.isDisposed?.()) ttftInst.resize()
        })
        chartRO.observe(decodeChart.value)
        chartRO.observe(ttftChart.value)
      }
    })
    .catch(() => {
      // A failed dynamic import (stale module graph after an HMR reload,
      // transient dev-server hiccup) must not leave the boxes empty for the
      // whole session: retry once instead of dying silently.
      if (!retried) setTimeout(() => renderCharts(true), 500)
    })
}

watch(
  () => props.run,
  () => {
    nextTick(() => {
      renderCharts()
    })
  },
)

watch(
  () => props.ui.lengthTab,
  () => {
    nextTick(() => {
      renderCharts()
    })
  },
)

// The scenario switch changes every series on both charts; redraw on change.
watch(scenarioFilter, () => {
  nextTick(() => {
    renderCharts()
  })
})

onMounted(() => {
  nextTick(() => {
    renderCharts()
  })
  window.addEventListener('tp-theme-change', onThemeChange)
})

onUnmounted(() => {
  window.removeEventListener('tp-theme-change', onThemeChange)
  chartRO?.disconnect()
  chartRO = null
  decodeInst?.dispose?.()
  ttftInst?.dispose?.()
  decodeInst = null
  ttftInst = null
})

function onThemeChange() {
  nextTick(() => renderCharts())
}
</script>

<style scoped>
/* Status cell: dot plus any anomaly tags, stacked (see RecordsPanel — the
   same layout so a point's anomalies read identically in both views). */
.st-cell {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 3px;
}

/* Stall trace badge — same shape and colour as RecordsPanel's, so a stalled
   point reads identically in both views. */
.stall-badge {
  font-size: 10.5px;
  color: var(--amber);
  cursor: help;
  white-space: nowrap;
}

/* Single-root wrapper for grouped-column headers whose tooltip trigger is a
   dot + text pair (el-tooltip's ElOnlyChild keeps only one element child). */
.th-head {
  white-space: nowrap;
}

/* All table columns (header + cells) centered */
:deep(.el-table th.el-table__cell .cell),
:deep(.el-table td.el-table__cell .cell) {
  text-align: center;
}

/* Header text stays on a single line (EP's .cell defaults to wrapping;
   .cell already has overflow:hidden + text-overflow:ellipsis, so a too-narrow
   column truncates with "…" instead of wrapping). */
:deep(.el-table th.el-table__cell .cell) {
  white-space: nowrap;
}

/* Tighter column gap: EP small tables pad .cell 0 8px per side (16px between
   columns); halve it to 0 4px (8px between columns). */
:deep(.el-table--small .cell) {
  padding: 0 4px;
}
</style>
