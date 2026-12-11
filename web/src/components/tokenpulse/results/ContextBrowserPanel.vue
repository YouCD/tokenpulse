<template>
  <el-card class="panel context-panel" shadow="never">
    <template #header>
      <div class="p-head">
        <el-icon><TrendCharts /></el-icon>
        <div>
          <div class="p-kicker">Context Browser</div>
          <div class="p-title">按上下文长度浏览</div>
        </div>
        <span class="spacer"></span>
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

    <!-- Detailed Table -->
    <div class="table-scroll">
      <el-table
        :data="selectedRows"
        stripe
        size="small"
        show-summary
        :summary-method="summarizeDetail"
        class="detail-table"
        @row-click="handleRowClick"
      >
        <el-table-column
          v-if="multiScenario && !scenarioFilter"
          label="场景"
          width="64"
          align="center"
        >
          <template #default="{ row }">
            <span class="mono">{{ scenarioShort(row.scenario) }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="len" label="上下文" width="75">
          <template #default="{ row }">
            <span class="mono">{{ formatLength(row.len) }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="rep" label="轮次" width="80" />
        <el-table-column label="Prompt tok" width="110">
          <template #default="{ row }">
            <span class="mono">{{ formatInt(row.promptTokens) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="TTFT" width="80">
          <template #header>
            <span class="th-dot" style="background: var(--amber)"></span>TTFT
          </template>
          <template #default="{ row }">
            <span style="color: var(--amber)">{{ formatDuration(row.ttft) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="Prefill" width="100">
          <template #default="{ row }">
            {{ formatDuration(row.prefill) }}
          </template>
        </el-table-column>
        <el-table-column label="Prefill(tok/s)" width="110">
          <template #header>
            <span class="th-dot" style="background: var(--magenta)"></span>Prefill(tok/s)
          </template>
          <template #default="{ row }">
            <span style="color: var(--magenta)">{{ formatTps(row.pfillTps) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="Decode" width="100">
          <template #default="{ row }">
            {{ formatDuration(row.dec) }}
          </template>
        </el-table-column>
        <el-table-column label="Decode(tok/s)" width="110">
          <template #header>
            <span class="th-dot" style="background: var(--green)"></span>Decode(tok/s)
          </template>
          <template #default="{ row }">
            <span style="color: var(--green)">{{ formatTps(row.decTps) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="输出tok" width="80">
          <template #header>
            <span class="th-dot" style="background: var(--cyan)"></span>输出tok
          </template>
          <template #default="{ row }">
            <span style="color: var(--cyan)">{{ formatInt(row.out) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="总耗时" width="100">
          <template #default="{ row }">
            {{ formatDuration(row.total) }}
          </template>
        </el-table-column>
        <el-table-column label="状态" width="60">
          <template #default="{ row }">
            <div class="st-cell">
              <span class="st-dot" :class="row.ok ? 'st-ok' : 'st-err'"></span>
              <AnomalyTags :anomalies="row.anomalies" />
            </div>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <!-- Error Rows -->
    <div v-if="props.run.rows.some((r) => !r.ok)" class="err-rows">
      <div class="p-head" style="margin-top: 14px">
        <el-icon style="color: var(--err)"><Warning /></el-icon>
        <div class="p-title" style="font-size: 13px">失败记录</div>
        <span class="spacer"></span>
        <span class="dim" style="font-size: 10.5px">点击查看完整错误信息</span>
      </div>
      <el-table
        :data="props.run.rows.filter((r) => !r.ok)"
        stripe
        size="small"
        class="err-table"
        @row-click="handleRowClick"
      >
        <el-table-column
          v-if="multiScenario && !scenarioFilter"
          label="场景"
          width="64"
          align="center"
        >
          <template #default="{ row }">
            <span class="mono">{{ scenarioShort(row.scenario) }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="len" label="上下文" width="75">
          <template #default="{ row }">
            <span class="mono">{{ formatLength(row.len) }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="rep" label="轮次" width="80" />
        <el-table-column prop="err" label="错误信息" />
      </el-table>
    </div>
  </el-card>
</template>

<script setup lang="ts">
// 按上下文长度浏览 panel: scenario switch, length tabs, the two ECharts
// panels, and the detail / error tables. Owns the scenarioFilter state; the
// length tab lives in the shared UI state (props.ui.lengthTab).
import { ref, computed, watch, onMounted, onUnmounted, nextTick } from 'vue'
import { TrendCharts, Warning } from '@element-plus/icons-vue'
import {
  formatDuration,
  formatInt,
  formatLength,
  formatTps,
  scenarioShort,
} from '../format'
import { runAvg, type RunAvg } from '../avg'
import AnomalyTags from '../common/AnomalyTags.vue'
import type { Run } from '../store'
import type { BenchRow as Row } from '../api'
import { buildTtftOption, buildDecodeOption, type LenAvg } from './chartOptions'

const props = defineProps<{
  run: Run
  ui: any
}>()

defineEmits<{
  'row-click': [Row]
}>()

const decodeChart = ref<HTMLElement>()
const ttftChart = ref<HTMLElement>()
let decodeInst: any = null
let ttftInst: any = null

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
  const scens =
    run?.config?.scenarios?.length
      ? run.config.scenarios
      : ([...new Set(((run?.rows || []) as Row[]).map((r) => r.scenario).filter(Boolean))] as string[])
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
  // Emit event to show drawer with request details
  console.log('Row clicked:', row)
}

// Summary footer for the detail table (平均值)
function summarizeDetail(): string[] {
  const rows = selectedRows.value
  const n = rows.length
  const avg = (pick: (r: Row) => number) => (n ? rows.reduce((s, r) => s + pick(r), 0) / n : 0)
  const dash = '—'
  return [
    // Mirrors the template's conditional 场景 column (hidden once a single
    // scenario is picked); el-table zips this onto the visible columns, so a
    // mismatch shifts every later cell left by one.
    ...(multiScenario.value && !scenarioFilter.value ? [''] : []),
    '平均值',
    '',
    '',
    n ? formatDuration(avg((r) => r.ttft)) : dash,
    n ? formatDuration(avg((r) => r.prefill)) : dash,
    n ? formatTps(avg((r) => r.pfillTps)) : dash,
    n ? formatDuration(avg((r) => r.dec)) : dash,
    n ? formatTps(avg((r) => r.decTps)) : dash,
    n ? formatInt(avg((r) => r.out)) : dash,
    n ? formatDuration(avg((r) => r.total)) : dash,
    '',
  ]
}

function getLenAverages(
  run: Run,
): LenAvg[] {
  const out: LenAvg[] = []

  for (const len of run.config.lengths) {
    const avg = getLenAvgScoped(run, len)
    if (avg) {
      out.push({ len, decTps: avg.decTps, ttft: avg.ttft, pfillTps: avg.pfillTps, dec: avg.dec })
    }
  }

  return out
}

function renderCharts() {
  if (!props.run || !decodeChart.value || !ttftChart.value) return

  const byLen = getLenAverages(props.run)
  const ttftOption = buildTtftOption(byLen, formatLength)
  const decodeOption = buildDecodeOption(byLen, formatLength)

  // Initialize/reuse chart instances. Re-initializing an already-bound
  // dom produces a dead canvas, and initializing mid view-transition
  // bakes in a wrong size — reuse the instance and resize instead.
  import('echarts').then((echarts) => {
    if (!decodeChart.value || !ttftChart.value) return
    if (!decodeInst || decodeInst.isDisposed?.()) decodeInst = echarts.init(decodeChart.value)
    if (!ttftInst || ttftInst.isDisposed?.()) ttftInst = echarts.init(ttftChart.value)
    decodeInst.setOption(decodeOption, true)
    ttftInst.setOption(ttftOption, true)
    nextTick(() => {
      decodeInst?.resize()
      ttftInst?.resize()
    })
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