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
        <el-table-column prop="len" label="上下文" width="95">
          <template #default="{ row }">
            <span class="ctx-cell">
              <span class="mono" :title="calibTip(row)" :style="row.calibCpt ? 'cursor: help' : ''">
                {{ formatLength(row.len) }}
              </span>
              <!-- 偏档徽标挂在上下文列：它描述的是本行的档位标签，与长度同列
                   才读得通；状态列只留解码/输出类守卫。 -->
              <el-tooltip v-if="ctxDevAnomaly(row)" placement="top" :show-after="120">
                <template #content>
                  <div style="max-width: 260px; line-height: 1.5">
                    <b>{{ ctxDevAnomaly(row)?.label }}</b>
                    <div>{{ ctxDevAnomaly(row)?.message }}</div>
                  </div>
                </template>
                <el-tag size="small" type="warning" effect="dark" class="ctx-dev-tag">偏档</el-tag>
              </el-tooltip>
            </span>
          </template>
        </el-table-column>
        <el-table-column prop="rep" label="轮次" width="80">
          <template #default="{ row }">
            <span class="mono">{{ roundCount(row) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="Prompt tok" width="110">
          <template #default="{ row }">
            <span class="mono">{{ formatInt(row.promptTokens) }}</span>
          </template>
        </el-table-column>
        <!-- Prefill/Decode 分组与 RecordsPanel 同款（LLM-SPEED 明细表列结构）：
             Prefill 组 = TTFT + 速度（净口径主值）；Decode 组 = 净速（空窗
             校正，带 * 标）/ 均速 / 净耗时 / 总耗时。 -->
        <el-table-column label="Prefill" align="center">
          <el-table-column label="TTFT" width="90">
            <template #header>
              <span class="th-dot" style="background: var(--amber)"></span>TTFT(s)
            </template>
            <template #default="{ row }">
              <span style="color: var(--amber)">{{ formatDuration(row.ttft) }}</span>
            </template>
          </el-table-column>
          <el-table-column width="100" align="center">
            <template #header>
              <el-tooltip
                placement="top"
                content="净口径主值：prompt tokens ÷ (TTFT − RTT)，RTT 扣减封顶为 TTFT 一半；毛口径（不扣 RTT）见单元格悬浮"
              >
                <!-- 单根元素：el-tooltip 触发器经 ElOnlyChild 只保留一个元素子节点，
                     点+文本双根节点会丢文本（截图事故） -->
                <span class="th-head"
                  ><span class="th-dot" style="background: var(--magenta)"></span>速度(tok/s)</span
                >
              </el-tooltip>
            </template>
            <template #default="{ row }">
              <span
                style="color: var(--magenta); cursor: help"
                :title="preCaliberTip(row)"
                >{{ formatTps(row.pfillNetTps || row.pfillTps) }}</span
              >
            </template>
          </el-table-column>
          <el-table-column min-width="90" align="center">
            <template #header>
              <el-tooltip
                placement="top"
                content="未缓存 prefill：扣除网关上报的缓存命中后的净口径 prefill 速率；网关未上报缓存信息时显示 —"
              >
                <span class="th-head"
                  ><span class="th-dot" style="background: var(--cyan)"></span>未缓存(tok/s)</span
                >
              </el-tooltip>
            </template>
            <template #default="{ row }">
              <span
                v-if="row.pfillUncachedTps"
                style="color: var(--cyan); cursor: help"
                :title="`网关上报缓存命中 ${row.cacheHit || 0} tok`"
                >{{ formatTps(row.pfillUncachedTps) }}</span
              >
              <span v-else class="faint">—</span>
            </template>
          </el-table-column>
        </el-table-column>
        <el-table-column label="Decode" align="center">
          <el-table-column width="100" align="center">
            <template #header>
              <el-tooltip
                placement="top"
                content="净口径：completion tokens ÷ 空窗校正窗口（相邻内容块间隔 >1s 的部分逐段封顶，剔除传输/调度停滞拖尾）；发生校正时带 * 标，毛值见悬浮"
              >
                <span class="th-head"
                  ><span class="th-dot" style="background: var(--green)"></span>净速(tok/s)</span
                >
              </el-tooltip>
            </template>
            <template #default="{ row }">
              <span
                style="color: var(--green); cursor: help"
                :title="decNetTip(row)"
                >{{ formatTps(row.decTpsAdj || row.decTps) }}{{ row.gapCorrected ? '*' : '' }}</span
              >
            </template>
          </el-table-column>
          <el-table-column width="100" align="center">
            <template #header>
              <el-tooltip
                placement="top"
                content="均口径：Σ输出 tokens ÷ Σ各请求 decode 窗口（末 token − 首 token），窗口含网络传输/调度停滞（原始口径）"
              >
                <span class="th-head"
                  ><span class="th-dot" style="background: var(--green)"></span>均速(tok/s)</span
                >
              </el-tooltip>
            </template>
            <template #default="{ row }">
              <span style="color: var(--green)">{{ formatTps(row.decTps) }}</span>
            </template>
          </el-table-column>
          <el-table-column width="90" align="center">
            <template #header>
              <el-tooltip placement="top" content="Decode 净耗时 = 输出 tokens ÷ Decode 净速（校正窗口）">
                净耗时(s)
              </el-tooltip>
            </template>
            <template #default="{ row }">
              <span v-if="row.netTime">
                {{ formatDuration(row.netTime) }}{{ row.gapCorrected ? '*' : '' }}
              </span>
              <span v-else class="faint">—</span>
            </template>
          </el-table-column>
          <el-table-column width="90" align="center">
            <template #header>
              <el-tooltip
                placement="top"
                content="Decode 总耗时 = Σ各请求 decode 窗口（原始口径，含停滞）；conc=1 时 = 输出 tokens ÷ 均速"
              >
                总耗时(s)
              </el-tooltip>
            </template>
            <template #default="{ row }">
              <span v-if="row.decTime">{{ formatDuration(row.decTime) }}</span>
              <span v-else class="faint">—</span>
            </template>
          </el-table-column>
        </el-table-column>
        <el-table-column label="输出tok" width="80">
          <template #header>
            <span class="th-dot" style="background: var(--cyan)"></span>输出tok
          </template>
          <template #default="{ row }">
            <span style="color: var(--cyan)">{{ formatInt(row.out) }}</span>
          </template>
        </el-table-column>
        <el-table-column label="状态" width="96">
          <template #default="{ row }">
            <div class="st-cell">
              <span class="st-dot" :class="row.ok ? 'st-ok' : 'st-err'"></span>
              <AnomalyTags :anomalies="statusAnomalies(row)" />
              <el-tooltip v-if="row.ok && row.stallMs > 0" placement="top" :content="stallTip(row)">
                <span class="stall-badge">⚠停滞 {{ formatDuration(row.stallMs) }}</span>
              </el-tooltip>
              <!-- 重测入口：run 内只标记不自动重测；带上下文标记的成功行
                   在此给 ↻（失败行在下方失败表给）。 -->
              <el-tooltip
                v-if="recheckEnabled && row.ok && ctxMarked(row)"
                placement="top"
                content="重测此档（新建单档 run；run 结束后台账已含本轮观测，重测即按完整上下文收敛）"
              >
                <el-button
                  size="small"
                  class="recheck-btn"
                  @click.stop="$emit('recheck-tier', { run_id: props.run.id, scenario: row.scenario, ctx: row.len })"
                >
                  <el-icon><RefreshRight /></el-icon>
                </el-button>
              </el-tooltip>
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
            <span class="mono" :title="calibTip(row)" :style="row.calibCpt ? 'cursor: help' : ''">
              {{ formatLength(row.len) }}
            </span>
          </template>
        </el-table-column>
        <el-table-column prop="rep" label="轮次" width="80">
          <template #default="{ row }">
            <span class="mono">{{ roundCount(row) }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="err" label="错误信息" />
        <el-table-column v-if="recheckEnabled" label="" width="52" align="center">
          <template #default="{ row }">
            <el-tooltip content="重测此档（新建单档 run；run 结束后台账已含本轮观测，重测即按完整上下文收敛）" placement="top">
              <el-button
                size="small"
                class="recheck-btn"
                @click.stop="$emit('recheck-tier', { run_id: props.run.id, scenario: row.scenario, ctx: row.len })"
              >
                <el-icon><RefreshRight /></el-icon>
              </el-button>
            </el-tooltip>
          </template>
        </el-table-column>
      </el-table>
    </div>
  </el-card>
</template>

<script setup lang="ts">
// 按上下文长度浏览 panel: scenario switch, length tabs, the two ECharts
// panels, and the detail / error tables. Owns the scenarioFilter state; the
// length tab lives in the shared UI state (props.ui.lengthTab).
import { ref, computed, watch, onMounted, onUnmounted, nextTick } from 'vue'
import { TrendCharts, Warning, RefreshRight } from '@element-plus/icons-vue'
import {
  formatDuration,
  formatInt,
  formatLength,
  formatTps,
  scenarioShort,
} from '../format'
import { calibTip, decNetTip, preCaliberTip, stallTip } from '../caliberTips'
import { runAvg, type RunAvg } from '../avg'
import AnomalyTags from '../common/AnomalyTags.vue'
import type { Run } from '../store'
import type { BenchRow as Row } from '../api'
import { ctxDevAnomaly, ctxMarked, roundCount, statusAnomalies } from '../api'
import { buildTtftOption, buildDecodeOption, type LenAvg } from './chartOptions'

const props = defineProps<{
  run: Run
  ui: any
}>()

defineEmits<{
  'row-click': [Row]
  'recheck-tier': [payload: { run_id: string; scenario: string; ctx: number }]
}>()

// Re-measure entries open only once the run is over (README 宗旨 #3):
// mid-run rows are half-known and the ledger is still learning.
const recheckEnabled = computed(() =>
  !['pending', 'running'].includes(String(props.run.status)),
)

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
    n ? formatTps(avg((r) => r.pfillNetTps || r.pfillTps)) : dash,
    n ? formatTps(avg((r) => r.decTpsAdj || r.decTps)) : dash,
    n ? formatTps(avg((r) => r.decTps)) : dash,
    n ? formatDuration(avg((r) => r.netTime)) : dash,
    n ? formatDuration(avg((r) => r.decTime || r.dec)) : dash,
    n ? formatInt(avg((r) => r.out)) : dash,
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