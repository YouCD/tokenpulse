<template>
  <div class="compare-view">
    <div class="view-head">
      <div>
        <div class="view-title">对比<em>实验室</em></div>
        <div class="view-sub">多组数据同屏对比 · 指标切换 · 差异高亮 · 预设组合</div>
      </div>
    </div>

    <div class="compare-grid">
      <!-- Run Picker -->
      <el-card class="panel picker-panel" shadow="never">
        <template #header>
          <div class="p-head">
            <el-icon><Switch /></el-icon>
            <div>
              <div class="p-kicker">Compare Runs</div>
              <div class="p-title">选择对比组</div>
            </div>
            <span class="spacer"></span>
            <span class="dim" style="font-size: 11px">最多 8 组</span>
          </div>
        </template>

        <!-- Presets -->
        <div class="preset-row">
          <span class="dim" style="font-size: 11px">预设组合:</span>
          <el-button
            v-for="preset in props.ui.presets"
            :key="preset.id"
            size="small"
            class="preset"
            @click="applyPreset(preset)"
          >
            {{ preset.name }}
            <el-icon class="px" @click.stop="removePreset(preset.id)"><CircleClose /></el-icon>
          </el-button>
          <el-button size="small" @click="savePreset">
            <el-icon><Plus /></el-icon>
            保存当前组合
          </el-button>
        </div>

        <!-- Run Chips -->
        <div v-if="props.runs.length" class="cmp-groups">
          <div v-for="g in orderedGroups" :key="g.key" class="cmp-group">
            <div class="cmp-group-head" @click="toggleGroup(g.key)">
              <el-icon class="cmp-caret" :class="{ 'is-open': !collapsedGroups[g.key] }">
                <ArrowRight />
              </el-icon>
              <span class="cmp-group-name">{{ g.name }}</span>
              <span class="cmp-group-count">{{ g.runs.length }}</span>
            </div>
            <el-row v-show="!collapsedGroups[g.key]" class="cmp-picker" :gutter="10">
              <el-col v-for="run in g.runs" :key="run.id" :xs="24" :sm="8" :md="8" :lg="8">
                <el-tooltip :content="'测试时间 ' + fmtStamp(run.createdAt)" placement="top">
                  <el-button
                    size="small"
                    class="cmp-chip"
                    :class="{ 'is-active': props.ui.compareIds.includes(run.id) }"
                    :style="{ '--c': run.color }"
                    @click="toggleCompare(run.id)"
                  >
                    <span class="cc-dot" :style="{ background: run.color }"></span>
                    <span class="cc-name">{{ run.name }}</span>
                    <el-icon v-if="props.ui.compareIds.includes(run.id)"><CircleClose /></el-icon>
                  </el-button>
                </el-tooltip>
              </el-col>
            </el-row>
          </div>
        </div>
        <div v-if="!props.runs.length" class="empty">
          <el-icon size="24"><Switch /></el-icon>
          暂无数据组 — 请先在测速台运行测试
        </div>
      </el-card>

      <!-- Metric Line Chart -->
      <el-card v-if="compareRuns.length" class="panel chart-panel" shadow="never">
        <template #header>
          <div class="p-head">
            <el-icon><TrendCharts /></el-icon>
            <div>
              <div class="p-kicker">Metric Trend</div>
              <div class="p-title">对比折线图</div>
            </div>
            <span class="spacer"></span>
            <el-radio-group v-model="props.ui.metric" size="small">
              <el-radio-button value="decTps">Decode 速度</el-radio-button>
              <el-radio-button value="ttft">TTFT</el-radio-button>
              <el-radio-button value="pfillTps">Prefill 速度</el-radio-button>
              <el-radio-button value="total">总耗时</el-radio-button>
            </el-radio-group>
          </div>
        </template>
        <div class="cmp-chart" ref="cmpChart"></div>
      </el-card>

      <!-- Comparison Tables -->
      <el-card v-if="compareRuns.length" class="panel tables-panel" shadow="never">
        <template #header>
          <div class="p-head">
            <el-icon><List /></el-icon>
            <div>
              <div class="p-kicker">Comparison Tables</div>
              <div class="p-title">对比表格</div>
            </div>
            <span class="spacer"></span>
            <el-button size="small" @click="exportComparison">
              <el-icon><Download /></el-icon>
              导出对比报告
            </el-button>
          </div>
        </template>

        <div class="pivot-wrap">
          <!-- Overall averages -->
          <section class="pivot-sec">
            <div class="pivot-head">
              <span class="ph-t">综合平均对比 <span class="dim">· 全指标</span></span>
              <span class="spacer"></span>
              <span class="dim ph-h">绿色高亮 = 该行最优</span>
            </div>
            <table class="pivot">
              <thead>
                <tr>
                  <th class="pv-metric">指标</th>
                  <th v-for="e in cmpSeries" :key="e.key" :style="{ color: e.color }">
                    <span class="pv-dot" :style="{ background: e.color }"></span>{{ e.name }}
                  </th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="d in overallTable" :key="d.key">
                  <td class="pv-label" :style="{ color: d.color }">
                    {{ d.label }} <span class="pv-unit">{{ d.unit }}</span>
                  </td>
                  <td v-for="c in d.cells" :key="c.entry.key" :class="{ best: c.best }">
                    <span class="pv-v">{{ c.text }}</span>
                    <span v-if="c.best && d.better !== 'none'" class="pv-badge">最优</span>
                  </td>
                </tr>
              </tbody>
            </table>
          </section>

          <!-- Per context length -->
          <section class="pivot-sec">
            <div class="pivot-head">
              <span class="ph-t"
                >按上下文长度对比 <span class="dim">·</span> <em class="ph-m"
                  >{{ metricMeta.label }}（{{ metricMeta.unitLabel }}）</em
                ></span
              >
            </div>
            <table class="pivot">
              <thead>
                <tr>
                  <th class="pv-metric">上下文</th>
                  <th v-for="e in cmpSeries" :key="e.key" :style="{ color: e.color }">
                    <span class="pv-dot" :style="{ background: e.color }"></span>{{ e.name }}
                  </th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="row in lengthTable"
                  :key="row.len ?? 'avg'"
                  :class="{ avg: row.len == null }"
                >
                  <td class="pv-label">
                    {{ row.len == null ? '平均' : formatLength(row.len) }}
                  </td>
                  <td v-for="c in row.cells" :key="c.entry.key" :class="{ best: c.best }">
                    <span class="pv-v">{{ c.text }}</span>
                  </td>
                </tr>
              </tbody>
            </table>
          </section>
        </div>
      </el-card>

      <!-- Annotations -->
      <el-card v-if="compareRuns.length" class="panel annot-panel" shadow="never">
        <template #header>
          <div class="p-head">
            <el-icon><Notebook /></el-icon>
            <div>
              <div class="p-kicker">Annotations</div>
              <div class="p-title">数据组标注 — 备注</div>
            </div>
            <span class="spacer"></span>
            <span class="dim" style="font-size: 11px">修改即时生效 · 本地标注</span>
          </div>
        </template>
        <div class="annot-grid">
          <div
            v-for="run in compareRuns"
            :key="run.id"
            class="annot-card"
            :style="{ '--c': run.color }"
          >
            <div class="annot-head">
              <span class="pv-dot" :style="{ background: run.color }"></span>
              <b>{{ run.name }}</b>
            </div>
            <div class="meta-l">模型 ID</div>
            <el-input v-model="run.modelId" size="small" />
            <div class="meta-l">备注</div>
            <el-input
              v-model="run.note"
              type="textarea"
              :rows="3"
              placeholder="硬件 / 量化 / 结论…"
            />
          </div>
        </div>
      </el-card>

      <div v-else class="empty">
        <el-icon size="24"><Switch /></el-icon>
        请从上方选择至少一组数据进行对比
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, computed, onMounted, onUnmounted, nextTick, watch } from 'vue'
import { cssVar, chartTooltipStyle } from '../../theme'
import { ElMessage, ElMessageBox } from 'element-plus'
import { formatDuration, runTitleParts, scenarioShort, toCsv } from './format'
import { useTokenPulseStore, type Run } from './store'
import type { BenchRow as Row } from './api'

function fmtStamp(ts: number): string {
  if (!ts) return '—'
  const d = new Date(ts)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}/${p(d.getMonth() + 1)}/${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}
import {
  Switch,
  List,
  Download,
  Plus,
  CircleClose,
  TrendCharts,
  Notebook,
  ArrowRight,
} from '@element-plus/icons-vue'

const store = useTokenPulseStore()

// ===== Grouped & collapsible chip sections =====
const collapsedGroups = reactive<Record<string, boolean>>({})
function toggleGroup(key: string) {
  collapsedGroups[key] = !collapsedGroups[key]
}
interface ChipGroup {
  key: string
  name: string
  runs: Run[]
}

const props = defineProps<{
  runs: Run[]
  compareRuns: Run[]
  ui: any
}>()

const orderedGroups = computed<ChipGroup[]>(() => {
  const gs = [...store.groups].sort((a, b) => a.name.localeCompare(b.name, 'zh'))
  const out: ChipGroup[] = []
  for (const g of gs) {
    const runs = props.runs.filter((r) => g.runIds.includes(r.id))
    if (runs.length) out.push({ key: g.id, name: g.name, runs })
  }
  const grouped = new Set<string>(gs.flatMap((g) => g.runIds))
  const rest = props.runs.filter((r) => !grouped.has(r.id))
  if (rest.length) out.push({ key: '__none__', name: '未分组', runs: rest })
  return out
})

const METRICS = {
  ttft: { label: 'TTFT', unit: '', better: 'low', fmt: (v: number) => formatDuration(v) },
  pfillTps: {
    label: 'Prefill 速度',
    unit: 'tok/s',
    better: 'high',
    fmt: (v: number) => formatTps(v),
  },
  decTps: { label: 'Decode 速度', unit: 'tok/s', better: 'high', fmt: (v: number) => formatTps(v) },
  dec: { label: 'Decode 耗时', unit: '', better: 'low', fmt: (v: number) => formatDuration(v) },
  out: { label: '输出 Tokens', unit: 'tok', better: 'none', fmt: (v: number) => formatInt(v) },
  total: { label: '总耗时', unit: '', better: 'low', fmt: (v: number) => formatDuration(v) },
}

function formatLength(n: number): string {
  return n >= 1024 ? n / 1024 + 'k' : '' + n
}

function formatInt(n: number): string {
  return Math.round(n).toLocaleString('en-US')
}

function formatTps(v: number): string {
  if (v == null) return '—'
  return v >= 1000 ? formatInt(v) : v.toFixed(1)
}

const metricMeta = computed(() => {
  const map: Record<string, { label: string; unit: string; unitLabel: string }> = {
    decTps: { label: 'Decode 速度', unit: 'tok/s', unitLabel: 'TOK/S' },
    ttft: { label: 'TTFT', unit: 's', unitLabel: 'S' },
    pfillTps: { label: 'Prefill 速度', unit: 'tok/s', unitLabel: 'TOK/S' },
    total: { label: '总耗时', unit: 's', unitLabel: 'S' },
  }
  return map[props.ui.metric] || map.decTps
})

/** One comparable column. A run that ticked several scenarios is split into one
 *  entry per scenario: the backend emits a point per (model, scenario, ctx,
 *  conc, rep), so averaging a multi-scenario run's rows by ctx alone would
 *  blend 写作 and 开发 into a single number with nothing on screen to say so.
 *  `key` stays unique across the split; `run` still points at the real run so
 *  the annotation cards can keep binding to it. */
interface CmpEntry {
  key: string
  run: Run
  name: string
  color: string
  rows: Row[]
}

/** Whether any compared run carries more than one scenario. Drives the conditional
 *  场景 column: a single-scenario comparison would otherwise show a column of
 *  identical values, which is noise. */
const multiScenario = computed(() =>
  props.compareRuns.some((r) => {
    const set = new Set((r.rows as Row[]).map((x) => x.scenario).filter(Boolean))
    return set.size > 1
  }),
)

const cmpSeries = computed<CmpEntry[]>(() => {
  const out: CmpEntry[] = []
  for (const run of props.compareRuns) {
    const rows = (run.rows || []) as Row[]
    const scens = [...new Set(rows.map((r) => r.scenario).filter(Boolean))].sort()
    if (scens.length <= 1) {
      // Single scenario: keep the run's own name, one column, unchanged.
      out.push({ key: run.id, run, name: run.name, color: run.color, rows })
      continue
    }
    for (const sc of scens) {
      out.push({
        key: `${run.id}::${sc}`,
        run,
        // Rebuilt through runTitleParts rather than appended to run.name, which
        // lists every scenario at once ("… · 写作 · 开发 · 12/10 11:02") —
        // appending would read "… · 12/10 11:02 · 写作". Same shape as the
        // single-scenario branch, and the timestamp is what separates two runs
        // of the same model and scenario instead of collapsing them to "· 2".
        name: runTitleParts(run.modelId, [sc], run.createdAt),
        color: run.color,
        rows: rows.filter((r) => r.scenario === sc),
      })
    }
  }
  return out
})

function overallOf(rows: Row[]) {
  const ok = rows.filter((r) => r.ok)
  const avg = (f: (r: Row) => number) =>
    ok.length ? ok.reduce((s, r) => s + f(r), 0) / ok.length : null
  return {
    ttft: avg((r) => r.ttft),
    pfillTps: avg((r) => r.pfillTps),
    decTps: avg((r) => r.decTps),
    dec: avg((r) => r.dec),
    out: avg((r) => r.out),
    total: avg((r) => r.total),
    okRate: rows.length ? (ok.length / rows.length) * 100 : null,
    okText: `${ok.length}/${rows.length}`,
  }
}

type Cell = { entry: CmpEntry; v: number | null; text: string; best?: boolean }

const overallTable = computed(() => {
  const entries = cmpSeries.value
  const defs: Array<{
    key: string
    label: string
    unit: string
    color: string
    better: 'high' | 'low' | 'none'
    fmt: (v: number) => string
    get: (o: ReturnType<typeof overallOf>) => number | null
  }> = [
    {
      key: 'ttft',
      label: 'TTFT',
      unit: 's',
      color: 'var(--amber)',
      better: 'low',
      fmt: (v) => formatDuration(v),
      get: (o) => o.ttft,
    },
    {
      key: 'pfillTps',
      label: 'Prefill 速度',
      unit: 'tok/s',
      color: 'var(--magenta)',
      better: 'high',
      fmt: formatTps,
      get: (o) => o.pfillTps,
    },
    {
      key: 'decTps',
      label: 'Decode 速度',
      unit: 'tok/s',
      color: 'var(--green)',
      better: 'high',
      fmt: formatTps,
      get: (o) => o.decTps,
    },
    {
      key: 'dec',
      label: 'Decode 耗时',
      unit: 's',
      color: 'var(--blue)',
      better: 'low',
      fmt: (v) => formatDuration(v),
      get: (o) => o.dec,
    },
    {
      key: 'out',
      label: '输出 Tokens',
      unit: 'tok',
      color: 'var(--cyan)',
      better: 'none',
      fmt: formatInt,
      get: (o) => o.out,
    },
    {
      key: 'total',
      label: '总耗时',
      unit: 's',
      color: 'var(--amber)',
      better: 'low',
      fmt: (v) => formatDuration(v),
      get: (o) => o.total,
    },
    {
      key: 'okRate',
      label: '成功率',
      unit: '%',
      color: 'var(--green)',
      better: 'high',
      fmt: (v) => v.toFixed(1) + '%',
      get: (o) => o.okRate,
    },
    {
      key: 'okText',
      label: '有效请求',
      unit: '',
      color: 'var(--dim)',
      better: 'none',
      fmt: () => '',
      get: () => null,
    },
  ]
  return defs.map((d) => {
    const cells: Cell[] = entries.map((entry) => {
      const o = overallOf(entry.rows)
      if (d.key === 'okText') return { entry, v: null, text: o.okText }
      const v = d.get(o)
      return { entry, v, text: v == null ? '—' : d.fmt(v) }
    })
    let best: number | null = null
    if (d.better !== 'none') {
      const vals = cells.map((c) => c.v).filter((v): v is number => v != null)
      if (vals.length) best = d.better === 'high' ? Math.max(...vals) : Math.min(...vals)
    }
    if (best != null)
      cells.forEach((c) => {
        c.best = c.v !== null && Math.abs(c.v - best!) < 1e-9
      })
    return { ...d, cells }
  })
})

const lengthTable = computed(() => {
  const entries = cmpSeries.value
  const metric = props.ui.metric
  const lens = [...new Set(entries.flatMap((e) => e.rows.map((x) => x.len)))].sort((a, b) => a - b)
  const build = (len: number | null) => {
    const cells: Cell[] = entries.map((entry) => {
      // Filtered within one scenario's rows, so a split run's 写作 and 开发
      // rows can never land in the same cell.
      const rows = entry.rows.filter((r) => r.ok && (len == null || r.len === len))
      if (!rows.length) return { entry, v: null, text: '—' }
      const v = rows.reduce((s, r) => s + (r as any)[metric], 0) / rows.length
      const text = metric === 'ttft' || metric === 'total' ? (v / 1000).toFixed(2) : formatTps(v)
      return { entry, v, text }
    })
    const better = metric === 'ttft' || metric === 'total' ? 'low' : 'high'
    let best: number | null = null
    const vals = cells.map((c) => c.v).filter((v): v is number => v != null)
    if (vals.length) best = better === 'high' ? Math.max(...vals) : Math.min(...vals)
    if (best != null)
      cells.forEach((c) => {
        c.best = c.v !== null && Math.abs(c.v - best!) < 1e-9
      })
    return { len, cells }
  }
  return [...lens.map(build), build(null)]
})

function toggleCompare(runId: string) {
  const ids = props.ui.compareIds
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

function applyPreset(preset: any) {
  props.ui.compareIds = [...preset.ids]
  props.ui.metric = preset.metric
  ElMessage.success(`已应用预设: ${preset.name}`)
}

function removePreset(presetId: string) {
  const index = props.ui.presets.findIndex((p: any) => p.id === presetId)
  if (index > -1) {
    props.ui.presets.splice(index, 1)
    ElMessage.success('预设已删除')
  }
}

function savePreset() {
  if (!props.ui.compareIds.length) {
    ElMessage.warning('请先选择至少一组数据进行对比')
    return
  }

  ElMessageBox.prompt('请输入预设名称', '保存预设', {
    confirmButtonText: '确定',
    cancelButtonText: '取消',
    inputPattern: /.+/,
    inputErrorMessage: '名称不能为空',
  }).then(({ value }) => {
    const preset = {
      id: `pre-${Date.now()}`,
      name: value,
      ids: [...props.ui.compareIds],
      metric: props.ui.metric,
    }
    props.ui.presets.push(preset)
    ElMessage.success('预设已保存')
  })
}

const cmpChart = ref<HTMLElement>()
let cmpInst: any = null

/** Resolve a hex color into an "r,g,b" string for rgba() gradients. */
function hexToRGB(hex: string, fallback = '143,163,200'): string {
  const m = (hex || '').trim().match(/^#([0-9a-f]{6})$/i)
  if (!m) return fallback
  const h = m[1]
  return [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16)).join(',')
}

/** Vertical gradient area fill, matching the ResultsView charts. */
function mkArea(hex: string) {
  const rgb = hexToRGB(hex)
  return {
    color: {
      type: 'linear',
      x: 0,
      y: 0,
      x2: 0,
      y2: 1,
      colorStops: [
        { offset: 0, color: `rgba(${rgb},.22)` },
        { offset: 1, color: `rgba(${rgb},0)` },
      ],
    },
  }
}

async function renderCmpChart() {
  if (!cmpChart.value || !props.compareRuns.length) return
  const echarts = await import('echarts')
  if (!cmpInst || cmpInst.isDisposed?.()) cmpInst = echarts.init(cmpChart.value)
  const entries = cmpSeries.value
  const lens = [
    ...new Set(entries.flatMap((e) => e.rows.filter((x) => x.ok).map((x) => x.len))),
  ].sort((a, b) => a - b)
  const metric = props.ui.metric
  const isMs = metric === 'ttft' || metric === 'total'
  const unit = isMs ? 's' : 'tok/s'
  // De-dup series names: entries with identical names would collapse into a
  // single legend entry, making extra lines look missing.
  const nameCount = new Map<string, number>()
  const series = entries.map((entry) => {
    const base = entry.name
    const n = nameCount.get(base) || 0
    nameCount.set(base, n + 1)
    return {
      name: n ? `${base} · ${n + 1}` : base,
      type: 'line',
      smooth: true,
      symbol: 'circle',
      symbolSize: 7,
      connectNulls: true,
      lineStyle: { width: 2.5, color: entry.color },
      itemStyle: { color: entry.color },
      areaStyle: mkArea(entry.color),
      data: lens.map((len) => {
        const rows = entry.rows.filter((r) => r.len === len && r.ok)
        if (!rows.length) return null
        const avg = rows.reduce((acc: number, r: any) => acc + r[metric], 0) / rows.length
        return isMs ? +(avg / 1000).toFixed(3) : +avg.toFixed(1)
      }),
    }
  })
  cmpInst.setOption(
    {
      backgroundColor: 'transparent',
      grid: { left: 56, right: 20, top: 42, bottom: 30 },
      legend: {
        top: 8,
        textStyle: { color: cssVar('--dim', '#8fa3c8'), fontSize: 11 },
        itemWidth: 14,
      },
      tooltip: {
        trigger: 'axis',
        ...chartTooltipStyle(),
        formatter: (params: any) => {
          const arr = Array.isArray(params) ? params : [params]
          if (!arr.length) return ''
          const meta = (METRICS as any)[metric]
          const head = `${arr[0].axisValue} · ${meta?.label || metric}`
          const rows = arr.map((p: any) => {
            if (p.value == null) return `${p.marker}${p.seriesName}: —`
            const val = isMs ? `${p.value} s` : `${p.value} ${meta?.unit || ''}`.trim()
            return `${p.marker}${p.seriesName}: ${val}`
          })
          return `<div style="margin-bottom:4px;color:#8fa3c8">${head}</div>${rows.join('<br>')}`
        },
      },
      xAxis: {
        type: 'category',
        data: lens.map(formatLength),
        axisLabel: {
          color: cssVar('--dim', '#8fa3c8'),
          fontSize: 10,
          fontFamily: 'JetBrains Mono, monospace',
        },
        axisLine: { lineStyle: { color: cssVar('--line', '#1c2a45') } },
      },
      yAxis: {
        type: 'value',
        name: unit,
        nameTextStyle: { color: cssVar('--dim', '#8fa3c8'), fontSize: 10 },
        axisLabel: {
          color: cssVar('--dim', '#8fa3c8'),
          fontSize: 10,
          fontFamily: 'JetBrains Mono, monospace',
        },
        splitLine: { lineStyle: { color: cssVar('--soft-line', 'rgba(28,42,69,.55)') } },
      },
      series,
    },
    true,
  )
}

onMounted(() => {
  nextTick(() => renderCmpChart())
  window.addEventListener('tp-theme-change', onThemeChange)
})

onUnmounted(() => {
  window.removeEventListener('tp-theme-change', onThemeChange)
})

function onThemeChange() {
  nextTick(() => renderCmpChart())
}
watch([() => props.compareRuns, () => props.ui.metric], () => nextTick(() => renderCmpChart()))

function exportComparison() {
  if (!props.compareRuns.length) {
    ElMessage.warning('请先选择对比数据')
    return
  }

  // Export as CSV. Walks cmpSeries rather than compareRuns so the export matches
  // the on-screen table: a dual-scenario run is already split there.
  const headers = [
    '组名',
    '模型',
    ...(multiScenario.value ? ['场景'] : []),
    '上下文',
    '轮次',
    'TTFT(s)',
    'Prefill(tok/s)',
    'Decode(tok/s)',
    '输出tok',
    '总耗时(s)',
    '状态',
  ]
  const rows: string[][] = []

  cmpSeries.value.forEach((e) => {
    e.rows.forEach((r) => {
      rows.push([
        e.name,
        e.run.modelId,
        ...(multiScenario.value ? [scenarioShort(r.scenario)] : []),
        formatLength(r.len),
        r.rep.toString(),
        r.ok ? (r.ttft / 1000).toFixed(3) : '—',
        r.ok ? formatTps(r.pfillTps) : '—',
        r.ok ? formatTps(r.decTps) : '—',
        r.ok ? r.out.toString() : '—',
        r.ok ? (r.total / 1000).toFixed(2) : '—',
        r.ok ? '成功' : '失败',
      ])
    })
  })

  const csv = toCsv([headers, ...rows])
  const blob = new Blob([csv], { type: 'text/csv;charset=utf-8;' })
  const link = document.createElement('a')
  link.href = URL.createObjectURL(blob)
  link.download = `对比报告_${new Date().toISOString().slice(0, 19)}.csv`
  link.click()

  ElMessage.success('对比报告导出成功')
}
</script>

