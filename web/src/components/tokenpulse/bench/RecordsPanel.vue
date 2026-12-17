<template>
  <el-card class="panel live-panel" shadow="never">
    <template #header>
      <div class="p-head">
        <el-icon><List /></el-icon>
        <div>
          <div class="p-kicker">Records</div>
          <div class="p-title">测试记录</div>
        </div>
        <el-tag :type="live.active ? 'success' : 'info'" size="small">
          {{ live.active ? '进行中' : '上次结果' }}
        </el-tag>
        <!-- 失败档位的 run 级入口：记录面板显示的那组 run 若有失败档，
             头部直接给一个重测按钮（新建 run 只跑失败档）。 -->
        <el-tooltip
          v-if="failedCount && recheckEnabled"
          content="括号 = 本 run 中 all_ok=0 的档位数（如 400 被拒）。偏档/偏短只是标记、档位本身成功，不计入此按钮；重测它们用行内 ↻。新建 run 只跑失败档"
          placement="top"
        >
          <el-button
            size="small"
            class="recheck-failed-btn"
            @click="$emit('recheck-failed', recordsRun?.id)"
          >
            重测失败档（{{ failedCount }}）
          </el-button>
        </el-tooltip>
        <el-tooltip :content="recordsRun?.name || '测试运行'" placement="top">
          <!-- Long model IDs ellipsize first; the trailing timestamp half is
               flex-none so it never truncates. -->
          <span class="dim run-name" style="font-size: 11.5px">
            <span class="run-name-id">{{ runNameParts.id }}</span>
            <span v-if="runNameParts.time" class="run-name-time">{{ runNameParts.time }}</span>
          </span>
        </el-tooltip>
        <span class="spacer"></span>
        <!-- Same branch as the live badge above: the label used to be a
             hardcoded 实测, so a sim-engine run was tagged as measured.
             Also drops the `:type="'success'"` literal binding. -->
        <el-tag :type="recordsRun?.providerKind === 'sim' ? 'info' : 'success'" size="small">
          {{ recordsRun?.providerKind === 'sim' ? '模拟引擎' : '实测' }}
        </el-tag>
      </div>
    </template>

    <!-- One table per scenario: a multi-scenario run used to merge both
         scenarios into one table with a 场景 column, which interleaved
         写作/开发 rows and mixed their averages in the footer. Each
         scenario now gets its own titled table. -->
    <div v-for="table in recordTables" :key="table.scenario || 'single'" class="record-table-group">
      <!-- Scenario header: name on the left, measured wall-clock window on the
           right (start clock → end clock · total duration), derived from the
           rows' own request timestamps — same aggregation as the run detail's
           scenario_spans, so live and persisted views agree. -->
      <div v-if="table.label || spanFor(table)" class="record-table-label mono">
        <span>{{ table.label || scenarioShort(spanFor(table)!.scenario) }}</span>
        <span v-if="spanFor(table)" class="scen-span">
          {{ formatClock(spanFor(table)!.start) }} · 耗时
          {{ formatDuration((spanFor(table)!.end - spanFor(table)!.start) * 1000) }}
        </span>
      </div>
      <PointsTables
        :rows="table.rows"
        :run-id="recordsRun?.id || ''"
        :recheck-enabled="recheckEnabled"
        :rechecking-tiers="recheckingTiers"
        @recheck-tier="(p) => $emit('recheck-tier', p)"
        @row-click="(r) => handleRowClick(r)"
      />
    </div>

    <div v-if="!recordsRun" class="empty">
      <el-icon size="24"><List /></el-icon>
      暂无测试记录 — 点击「开始测速」生成第一组数据
    </div>
  </el-card>
</template>

<script setup lang="ts">
// 测试记录 panel: the most recent (or currently running) run's rows, split
// into one table per scenario so each 平均值 footer covers exactly one
// scenario. Pure view.
import { computed } from 'vue'
import { List } from '@element-plus/icons-vue'
import { formatClock, formatDuration, scenarioShort } from '../format'
import { useTokenPulseStore, type Run } from '../store'
import type { BenchRow as Row } from '../api'
import type { LiveState } from '../composables/useLiveRun'
import PointsTables from '../common/PointsTables.vue'

const store = useTokenPulseStore()

const props = defineProps<{
  live: LiveState
  runs: Run[]
}>()

defineEmits<{
  'recheck-tier': [payload: { run_id: string; scenario: string; ctx: number }]
  'recheck-failed': [string]
}>()

// Failed tiers of the run this panel shows: drives the header re-measure button.
const failedCount = computed(
  () => ((recordsRun.value?.rows || []) as { ok: boolean }[]).filter((r) => !r.ok).length,
)

// Re-measure entries open only once the run is over: mid-run rows are
// half-known (the ledger is still learning), and the user's decision point is
// the end of the run (README 宗旨 #3).
const recheckEnabled = computed(
  () =>
    !!recordsRun.value &&
    !props.live.active &&
    !['pending', 'running'].includes(String(recordsRun.value.status)),
)

// The 测试记录 panel is labelled 上次结果, so it must show the most recent
// persisted run — but it used to read only `live.run`, which is the in-browser
// SSE object and is null after a reload. Result: a finished run with points in
// the database still rendered "暂无测试记录" while the header (which reads
// runs[0]) showed its name. Fall back to runs[0]; it arrives newest-first.
//
// … once a run is active (or has just started), the live run owns the panel:
// falling back to props.runs[0] would keep showing the previous run's rows
// while the new one spins up, and after startTest clears live.run they would
// resurface it entirely. Only idle pages fall back to history.
// … and while a hidden re-measure is live the panel keeps the SOURCE run's
// rows: swapping in the recheck placeholder's empty rows used to blank the
// table until the re-measure settled (the records table must never disappear
// mid re-measure; the target tier's ↻ spins instead — see recheckingTiers).
const recordsRun = computed<any>(() => {
  if (props.live.recheckSrc) {
    return props.runs.find((r) => r.id === props.live.recheckSrc) || props.runs[0] || null
  }
  // A live run that has been deleted from the persisted list (e.g. in the
  // results view) must not keep owning the panel: `live.run` is an in-memory
  // SSE object that survives deletion, so without this check the bench would
  // keep rendering the removed run's rows. Fall back to history instead.
  const lr = props.live.run
  // An active run owns the panel even before it appears in the persisted list
  // (the in-session run isn't refetched into props.runs until it settles), so
  // membership alone would blank the tables mid-run. Deleted runs are not
  // active and not persisted, so they still fall through to history.
  const liveAlive = !!lr && (props.live.active || props.runs.some((r) => r.id === lr.id))
  return (liveAlive ? lr : null) || (props.live.active ? null : props.runs[0]) || null
})

// Split the run name at the “•” separator so the model-ID half can ellipsize
// while the timestamp half stays fully visible.
const runNameParts = computed(() => {
  const n = recordsRun.value?.name || '测试运行'
  const i = Math.max(n.indexOf('·'), n.indexOf('•'))
  if (i === -1) return { id: n, time: '' }
  return { id: n.slice(0, i).trim(), time: '·' + n.slice(i + 1) }
})

/** Tiers under a live re-measure: their row ↻ renders as a spinner and stays
 *  unclickable until the merged rows land in the table. */
const recheckingTiers = computed<Set<string> | null>(() => {
  if (!props.live.recheckSrc || !props.live.active) return null
  const run = props.live.run
  if (!run) return new Set<string>()
  const scens = (run.config?.scenarios?.length ? run.config.scenarios : ['']) as string[]
  const lens = (run.config?.lengths || []) as number[]
  const s = new Set<string>()
  for (const sc of scens) for (const l of lens) s.add(`${sc}:${l}`)
  return s
})

/** Distinct scenarios present in the current run. A run spans several when the
 *  user ticked more than one box; the backend emits one point per
 *  (model, scenario, ctx, conc, rep), so len+rep alone no longer identify a row. */
const recordsScenarios = computed(() => {
  const rows = (recordsRun.value?.rows || []) as Row[]
  return [...new Set(rows.map((r) => r.scenario))].filter(Boolean).sort()
})

// One table per scenario. A single-scenario run yields one entry with an empty
// scenario (no table label); a multi-scenario run splits its rows so each
// table — and its 平均值 footer — covers exactly one scenario.
const recordTables = computed(() => {
  if (!recordsRun.value) return []
  const rows = (recordsRun.value?.rows || []) as Row[]

  // Prefer the run's configured scenario list over the rows' observed ones:
  // mid-run the first point belongs to one scenario only, and deriving from
  // rows would render a single unlabelled table that flips shape as points
  // land. The config is complete from the start, so each scenario gets its
  // titled table (possibly empty until its points arrive).
  const scens = ((recordsRun.value as any)?.config?.scenarios || []) as string[]
  const list = scens.length > 1 ? scens : recordsScenarios.value

  if (list.length <= 1) {
    // Single scenario: no label — the run already names it in the panel title.
    return [{ scenario: '', label: '', rows }]
  }
  // Only tables that actually hold rows render: mid-run the next scenario's
  // table would otherwise sit there as a bare 暂无数据 skeleton until its
  // first point arrives.
  return list
    .map((sc) => ({
      scenario: sc,
      label: scenarioShort(sc),
      rows: rows.filter((r) => r.scenario === sc),
    }))
    .filter((t) => t.rows.length)
})

/** Wall-clock window of one scenario table: earliest request start and latest
 *  finish across its rows (Unix seconds). Null until the first point lands.
 *  Single-scenario runs carry scenario='' on the table, so fall back to the
 *  rows' own scenario label. Pure view over rows that already carry the
 *  backend's per-request timestamps. */
function spanFor(table: {
  scenario: string
  rows: Row[]
}): { scenario: string; start: number; end: number } | null {
  const scen = table.scenario || table.rows[0]?.scenario || ''
  if (!scen) return null
  let start = 0
  let end = 0
  for (const r of table.rows) {
    if (r.startAbs > 0 && (start === 0 || r.startAbs < start)) start = r.startAbs
    // End of attempt: completion when it streamed, else first token, else the
    // start — a failure-only tier (e.g. a hard 400) still gets an honest window.
    const rowEnd = r.lastAbs > 0 ? r.lastAbs : r.firstAbs > 0 ? r.firstAbs : r.startAbs
    if (rowEnd > end) end = rowEnd
  }
  if (!start || !end) return null
  return { scenario: scen, start, end }
}

function handleRowClick(row: Row) {
  // Open the request-detail drawer (metrics + forensic artifact downloads):
  // the drawer's payload/response endpoints key on the owning run, which here
  // is the panel's current run.
  store.openDrawer(
    `档位详情 · ${scenarioShort(row.scenario) || row.scenario} · ctx=${row.len}`,
    row,
    recordsRun.value?.id || '',
  )
}
</script>
