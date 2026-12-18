<template>
  <el-card ref="chartCardRef" class="panel chart-panel" shadow="never">
    <template #header>
      <div class="p-head">
        <el-icon><TrendCharts /></el-icon>
        <div>
          <div class="p-kicker">Metric Trend</div>
          <div class="p-title">对比折线图</div>
        </div>
        <span class="spacer"></span>
        <el-radio-group
          :model-value="props.metric"
          size="small"
          @update:model-value="(v: any) => $emit('update:metric', v)"
        >
          <el-radio-button value="decTps">Decode</el-radio-button>
          <el-radio-button value="ttft">TTFT</el-radio-button>
          <el-radio-button value="pfillTps">Prefill</el-radio-button>
          <el-radio-button value="total">总耗时</el-radio-button>
        </el-radio-group>
        <!-- Per-card share: PNGs this card alone (same contract as the
             results view's 分享). -->
        <el-button size="small" :loading="sharing" @click="shareCard">
          <el-icon><Share /></el-icon>
          分享
        </el-button>
      </div>
    </template>
    <!-- Grouped HTML legend: ECharts' built-in legend is a flat series list,
         which is unreadable once multi-scenario runs split into one line per
         scenario. Here each run is a group (colored dot + name) and its
         scenarios are toggleable chips underneath. -->
    <div v-if="legendGroups.length" class="cmp-legend">
      <div v-for="g in legendGroups" :key="g.runId" class="cmp-legend-group">
        <span class="clg-run">
          <span class="clg-dot" :style="{ background: g.color }"></span>
          <b>{{ g.model }}</b>
          <span class="clg-time">{{ g.time }}</span>
        </span>
        <button
          v-for="item in g.items"
          :key="item.name"
          class="clg-item"
          :class="{ off: hiddenSeries.has(item.name) }"
          :style="{ '--c': g.color }"
          @click="toggleSeries(item.name)"
        >
          <span class="clg-swatch" :style="{ background: g.color }"></span>
          {{ item.label }}
        </button>
      </div>
    </div>
    <div class="cmp-chart" ref="cmpChart"></div>
  </el-card>
</template>

<script setup lang="ts">
// 对比折线图 panel: one ECharts line per comparison entry, metric switchable
// via the header radio group. Owns the chart instance lifecycle and theme
// redraw; series data comes from the shared compareData derivations.
import { ref, computed, onMounted, onUnmounted, nextTick, watch } from 'vue'
import { TrendCharts, Share } from '@element-plus/icons-vue'
import { useShareShot } from '../composables/useShareShot'
import { cssVar, chartTooltipStyle } from '../../../theme'
import { formatLength, formatStampShort, scenarioShort } from '../format'
import { METRICS, type CmpEntry } from './compareData'

const props = defineProps<{
  entries: CmpEntry[]
  metric: string
}>()

defineEmits<{
  'update:metric': [string]
}>()

// Per-card share (user's pick): this card alone, same contract as the
// results view's ContextBrowserPanel 分享 button.
const chartCardRef = ref<any>()
const { sharing, shareShot } = useShareShot()
function shareCard() {
  const metric = METRICS[props.metric]?.label || props.metric
  shareShot(
    chartCardRef.value?.$el,
    `tokenpulse-对比折线图-${metric}.png`,
    'TokenPulse · 对比折线图',
  )
}

const cmpChart = ref<HTMLElement>()
let cmpInst: any = null

/** De-dup series names: entries with identical names would collapse into a
 *  single legend entry, making extra lines look missing. Shared by the chart
 *  renderer and the HTML legend so both address a series by the same key. */
function buildSeriesNames(entries: CmpEntry[]): Map<CmpEntry, string> {
  const nameCount = new Map<string, number>()
  const out = new Map<CmpEntry, string>()
  for (const entry of entries) {
    const base = entry.name
    const n = nameCount.get(base) || 0
    nameCount.set(base, n + 1)
    out.set(entry, n ? `${base} · ${n + 1}` : base)
  }
  return out
}

// Toggled-off series, keyed by the deduped series name. Filtering happens at
// render time (setOption with notMerge) rather than through ECharts' legend
// selection: the built-in legend is replaced by the grouped HTML one above.
const hiddenSeries = ref(new Set<string>())

/** Legend grouped by run: one group per compared run (colored dot + name),
 *  scenario chips underneath. Single-scenario runs get one chip. */
const legendGroups = computed(() => {
  const names = buildSeriesNames(props.entries)
  const groups: Array<{
    runId: string
    model: string
    time: string
    color: string
    items: Array<{ name: string; label: string }>
  }> = []
  for (const [entry, seriesName] of names) {
    let g = groups.find((x) => x.runId === entry.run.id)
    if (!g) {
      // Two columns like the chart tooltip: model ID left, test time right —
      // the middle dot that used to glue them together hid both.
      g = {
        runId: entry.run.id,
        model: entry.run.modelId || entry.run.name,
        time: formatStampShort(entry.run.createdAt),
        color: entry.color,
        items: [],
      }
      groups.push(g)
    }
    const sc = entry.rows[0]?.scenario
    g.items.push({ name: seriesName, label: sc ? scenarioShort(sc) : '—' })
  }
  return groups
})

function toggleSeries(name: string) {
  const next = new Set(hiddenSeries.value)
  if (next.has(name)) next.delete(name)
  else next.add(name)
  hiddenSeries.value = next
  void renderCmpChart()
}

/** Resolve a hex color into an "r,g,b" string for rgba() gradients. */
function hexToRGB(hex: string, fallback = '143,163,200'): string {
  const m = (hex || '').trim().match(/^#([0-9a-f]{6})$/i)
  if (!m) return fallback
  const h = m[1]
  return [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16)).join(',')
}

/** Vertical gradient area fill, matching the results-view charts. */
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
  if (!cmpChart.value || !props.entries.length) return
  const echarts = await import('echarts')
  if (!cmpInst || cmpInst.isDisposed?.()) cmpInst = echarts.init(cmpChart.value)
  const entries = props.entries
  const lens = [
    ...new Set(entries.flatMap((e) => e.rows.filter((x) => x.ok).map((x) => x.len))),
  ].sort((a, b) => a - b)
  const metric = props.metric
  const isMs = metric === 'ttft' || metric === 'total'
  const unit = isMs ? 's' : 'tok/s'
  // Series list excludes toggled-off entries (the grouped HTML legend owns
  // visibility now). nameToEntry still maps every series back to its entry so
  // the tooltip formatter can group rows by run.
  const names = buildSeriesNames(entries)
  const nameToEntry = new Map<string, CmpEntry>()
  const series = entries
    .filter((entry) => !hiddenSeries.value.has(names.get(entry)!))
    .map((entry) => {
      const seriesName = names.get(entry)!
      nameToEntry.set(seriesName, entry)
      return {
        name: seriesName,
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
      // top: room for the y-axis unit name ("tok/s" / "s") — at 20 the
      // canvas edge clipped its first line.
      grid: { left: 56, right: 20, top: 34, bottom: 30 },
      // Built-in legend replaced by the grouped HTML legend (see template).
      legend: { show: false },
      tooltip: {
        trigger: 'axis',
        ...chartTooltipStyle(),
        formatter: (params: any) => {
          const arr = Array.isArray(params) ? params : [params]
          if (!arr.length) return ''
          const meta = (METRICS as any)[metric]
          const head = `${arr[0].axisValue} · ${meta?.label || metric}`

          // Grouped layout: one run can contribute several series (a
          // multi-scenario run is split into one column per scenario), and the
          // flat list used to repeat "model · scenario · timestamp" on every
          // line — five nearly identical rows and the actual comparison
          // (which scenario, what value) buried at the end. Now: the run is
          // the header, each of its scenarios is an indented row with just the
          // label and value, and the header itself is two columns — model ID
          // on the left, test time on the right — so both stay scannable
          // without the middle dot gluing them together.
          const groups: Array<{ marker: string; model: string; time: string; rows: string[] }> = []
          const byRun = new Map<
            string,
            { marker: string; model: string; time: string; rows: string[] }
          >()
          for (const p of arr) {
            const entry = nameToEntry.get(p.seriesName)
            const run = entry?.run
            const val =
              p.value == null
                ? '—'
                : isMs
                  ? `${p.value} s`
                  : `${p.value} ${meta?.unit || ''}`.trim()
            if (!run) {
              // No entry match (should not happen): fall back to a flat row.
              groups.push({ marker: p.marker, model: p.seriesName, time: '', rows: [val] })
              continue
            }
            let g = byRun.get(run.id)
            if (!g) {
              g = {
                marker: p.marker,
                model: run.modelId || run.name,
                time: formatStampShort(run.createdAt),
                rows: [],
              }
              byRun.set(run.id, g)
              groups.push(g)
            }
            // The scenario distinguishes the rows under one run header; a
            // single-scenario run has just one unlabelled row.
            const sc = entry?.rows[0]?.scenario
            g.rows.push(`${sc ? scenarioShort(sc) + ' ' : ''}${val}`)
          }

          return (
            `<div style="margin-bottom:6px;color:#8fa3c8">${head}</div>` +
            groups
              .map(
                (g) =>
                  `<div style="margin-top:6px;display:flex;justify-content:space-between;gap:18px;align-items:baseline">` +
                  // Fixed-width model column (115px text + marker, same as
                  // the legend) so the timestamps of runs line up vertically.
                  `<span style="display:flex;align-items:center;gap:6px;width:135px;min-width:0">${g.marker}<b style="min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">${g.model}</b></span>` +
                  (g.time
                    ? `<span style="color:#8fa3c8;font-family:var(--mono);font-size:11px;white-space:nowrap">${g.time}</span>`
                    : '') +
                  `</div>` +
                  g.rows
                    .map((r) => `<div style="padding-left:18px;font-family:var(--mono)">${r}</div>`)
                    .join(''),
              )
              .join('')
          )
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

// Self-healing resize: echarts.init captures the container size at call
// time; when the compare view mounts mid-layout (picker/table still
// settling) the instance is frozen at a collapsed width and every tier
// squeezes into one pixel column — the "compare chart shows only a squiggle"
// incident. A ResizeObserver re-syncs the canvas whenever the box changes.
let cmpRO: ResizeObserver | null = null

onMounted(() => {
  nextTick(() => {
    renderCmpChart()
    if (cmpChart.value && typeof ResizeObserver !== 'undefined') {
      cmpRO = new ResizeObserver(() => cmpInst?.resize?.())
      cmpRO.observe(cmpChart.value)
    }
  })
  window.addEventListener('tp-theme-change', onThemeChange)
})

onUnmounted(() => {
  window.removeEventListener('tp-theme-change', onThemeChange)
  cmpRO?.disconnect?.()
  cmpRO = null
  cmpInst?.dispose?.()
  cmpInst = null
})

function onThemeChange() {
  nextTick(() => renderCmpChart())
}
watch(
  () => [props.entries, props.metric],
  () => nextTick(() => renderCmpChart()),
  { deep: true },
)
</script>

<style scoped>
:deep(.el-card__body) {
  padding: 12px 16px 16px;
}
:deep(.el-card__header) {
  padding-left: 16px;
  padding-right: 16px;
}

/* ===== Grouped HTML legend (replaces the flat ECharts legend) ===== */
/* Two legend groups per row (user's pick): the vertical list used to burn a
   screen row per run; a 2-col grid halves its height. */
.cmp-legend {
  display: grid;
  /* Content-sized columns packed to the left (user's pick): 1fr columns
     stretched the second entry to the middle of the card, leaving a big
     empty gutter between the two legend columns. */
  grid-template-columns: repeat(2, auto);
  justify-content: start;
  gap: 6px 48px;
  margin-bottom: 10px;
}

@media (max-width: 720px) {
  .cmp-legend {
    grid-template-columns: 1fr;
  }
}

.cmp-legend-group {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 10px;
}

/* Run header: dot + model ID (left column) + test time (right column),
   one per compared run. The model ID truncates; the time never does. */
.clg-run {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 11.5px;
  color: var(--ink);
  min-width: 0;
}

/* Fixed-width model column so the time column lines up across legend
   rows; longer IDs truncate instead of pushing the time around. */
.clg-run b {
  width: 115px;
  flex: none;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.clg-time {
  margin-left: 12px;
  font-family: var(--mono);
  font-size: 11px;
  color: var(--dim, #8fa3c8);
  white-space: nowrap;
  flex: none;
}

.clg-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  flex: none;
}

/* Scenario chip: click toggles that series. The swatch doubles as the line
   color swatch; .off dims it so a hidden series reads as switched-off. */
.clg-item {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 9px;
  border: 1px solid var(--line2);
  border-radius: 999px;
  background: var(--btn-bg);
  color: var(--dim);
  font-family: var(--mono);
  font-size: 10.5px;
  cursor: pointer;
  transition: all 0.15s;
}

.clg-item:hover {
  border-color: var(--c);
  color: var(--ink);
}

.clg-swatch {
  width: 10px;
  height: 3px;
  border-radius: 2px;
  flex: none;
}

.clg-item.off {
  opacity: 0.4;
}

.clg-item.off .clg-swatch {
  background: var(--faint) !important;
}
</style>
