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
        <el-tooltip :content="recordsRun?.name || '测试运行'" placement="top">
          <span
            class="dim"
            style="
              font-size: 11.5px;
              overflow: hidden;
              text-overflow: ellipsis;
              white-space: nowrap;
              max-width: 280px;
            "
          >
            {{ recordsRun?.name || '测试运行' }}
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
      <div v-if="table.label" class="record-table-label mono">
        {{ table.label }}
      </div>
      <el-table
        :data="table.rows"
        stripe
        size="small"
        show-summary
        :summary-method="() => summarizeRows(table.rows)"
        class="live-table"
        @row-click="handleRowClick"
      >
        <el-table-column prop="len" label="上下文" min-width="50" align="center">
          <template #default="{ row }">
            <span class="mono">{{ formatLength(row.len) }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="rep" label="轮次" min-width="40" align="center" />
        <!-- Prefill/Decode 分组沿用 LLM-SPEED 明细表的列结构：Prefill 组 =
             TTFT + 速度（净口径主值，扣 RTT，毛值收悬浮）；Decode 组 =
             净速（空窗校正，带 * 标）/ 均速（原始窗口）/ 净耗时 / 总耗时。
             conc=1 时净耗时/总耗时同源可互验。 -->
        <el-table-column label="Prefill" align="center">
          <el-table-column label="TTFT" min-width="84" align="center">
            <template #header>
              <span class="th-dot" style="background: var(--amber)"></span>TTFT(s)
            </template>
            <template #default="{ row }">
              <span v-if="row.ok" style="color: var(--amber)">{{ formatDuration(row.ttft) }}</span>
              <span v-else class="faint">—</span>
            </template>
          </el-table-column>
          <el-table-column min-width="90" align="center">
            <template #header>
              <el-tooltip
                placement="top"
                content="净口径主值：prompt tokens ÷ (TTFT − RTT)，RTT 扣减封顶为 TTFT 一半；毛口径（不扣 RTT）见单元格悬浮"
              >
                <!-- 单根元素：el-tooltip 的触发器经 ElOnlyChild 只保留一个元素子节点，
                     点+文本两个根节点会把文本丢掉（截图事故） -->
                <span class="th-head"
                  ><span class="th-dot" style="background: var(--magenta)"></span>速度(tok/s)</span
                >
              </el-tooltip>
            </template>
            <template #default="{ row }">
              <span
                v-if="row.ok"
                style="color: var(--magenta); cursor: help"
                :title="preCaliberTip(row)"
                >{{ formatTps(row.pfillNetTps || row.pfillTps) }}</span
              >
              <span v-else class="faint">—</span>
            </template>
          </el-table-column>
        </el-table-column>
        <el-table-column label="Decode" align="center">
          <el-table-column min-width="90" align="center">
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
                v-if="row.ok"
                style="color: var(--green); cursor: help"
                :title="decNetTip(row)"
                >{{ formatTps(row.decTpsAdj || row.decTps) }}{{ row.gapCorrected ? '*' : '' }}</span
              >
              <span v-else class="faint">—</span>
            </template>
          </el-table-column>
          <el-table-column min-width="90" align="center">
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
              <span v-if="row.ok" style="color: var(--green)">{{ formatTps(row.decTps) }}</span>
              <span v-else class="faint">—</span>
            </template>
          </el-table-column>
          <el-table-column min-width="80" align="center">
            <template #header>
              <el-tooltip
                placement="top"
                content="Decode 净耗时 = 输出 tokens ÷ Decode 净速（校正窗口）"
              >
                净耗时(s)
              </el-tooltip>
            </template>
            <template #default="{ row }">
              <span v-if="row.ok && row.netTime">
                {{ formatDuration(row.netTime) }}{{ row.gapCorrected ? '*' : '' }}
              </span>
              <span v-else class="faint">—</span>
            </template>
          </el-table-column>
          <el-table-column min-width="80" align="center">
            <template #header>
              <el-tooltip
                placement="top"
                content="Decode 总耗时 = Σ各请求 decode 窗口（原始口径，含停滞）；conc=1 时 = 输出 tokens ÷ 均速"
              >
                总耗时(s)
              </el-tooltip>
            </template>
            <template #default="{ row }">
              <span v-if="row.ok && row.decTime">{{ formatDuration(row.decTime) }}</span>
              <span v-else class="faint">—</span>
            </template>
          </el-table-column>
        </el-table-column>
        <el-table-column label="输出tok" min-width="80" align="center">
          <template #header>
            <span class="th-dot" style="background: var(--cyan)"></span>输出tok
          </template>
          <template #default="{ row }">
            <span v-if="row.ok" style="color: var(--cyan)">{{ formatInt(row.out) }}</span>
            <span v-else class="faint">—</span>
          </template>
        </el-table-column>
        <el-table-column label="状态" min-width="70" align="center">
          <template #default="{ row }">
            <div class="st-cell">
              <span class="st-dot" :class="row.ok ? 'st-ok' : 'st-err'"></span>
              <AnomalyTags :anomalies="row.anomalies" />
              <!-- 停滞留痕（两档门限，LLM-SPEED 同款）：≥0.5s 的块间空窗只标注
                   不改读数；>1s 的部分才在净口径中封顶扣除 -->
              <el-tooltip
                v-if="row.ok && row.stallMs > 0"
                placement="top"
                :content="stallTip(row)"
              >
                <span class="stall-badge">⚠停滞 {{ formatDuration(row.stallMs) }}</span>
              </el-tooltip>
            </div>
          </template>
        </el-table-column>
      </el-table>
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
import { formatDuration, formatInt, formatLength, formatTps, scenarioShort } from '../format'
import { decNetTip, preCaliberTip, stallTip } from '../caliberTips'
import AnomalyTags from '../common/AnomalyTags.vue'
import type { Run } from '../store'
import type { BenchRow as Row } from '../api'
import type { LiveState } from '../composables/useLiveRun'

const props = defineProps<{
  live: LiveState
  runs: Run[]
}>()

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
const recordsRun = computed<any>(
  () => props.live.run || (props.live.active ? null : props.runs[0]) || null,
)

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
  const scens = ((props.live.run as any)?.config?.scenarios || []) as string[]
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

// Summary footer row (平均值): per-column averages over successful rows.
// Column order must mirror the leaf columns: 上下文 / 轮次 / TTFT /
// Prefill 速度 / Decode 净速 / 均速 / 净耗时 / 总耗时 / 输出tok / 状态.
function summarizeRows(rows: Row[]): string[] {
  const okRows = rows.filter((r) => r.ok)
  const n = okRows.length
  const avg = (pick: (r: Row) => number) => (n ? okRows.reduce((s, r) => s + pick(r), 0) / n : 0)
  const dash = '—'
  return [
    '平均值',
    '',
    n ? formatDuration(avg((r) => r.ttft)) : dash,
    n ? formatTps(avg((r) => r.pfillNetTps || r.pfillTps)) : dash,
    n ? formatTps(avg((r) => r.decTpsAdj || r.decTps)) : dash,
    n ? formatTps(avg((r) => r.decTps)) : dash,
    n ? formatDuration(avg((r) => r.netTime)) : dash,
    n ? formatDuration(avg((r) => r.decTime || r.dec)) : dash,
    n ? formatInt(avg((r) => r.out)) : dash,
    `${n}/${rows.length}`,
  ]
}

function handleRowClick(row: Row) {
  // Emit event to show drawer with request details
  console.log('Row clicked:', row)
}
</script>

<style scoped>
/* Status cell: dot plus any anomaly tags. The column is narrow, so the tags
   wrap under the dot instead of forcing the column wide. */
.st-cell {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 3px;
}

/* Stall trace badge (LLM-SPEED's ⚠停滞): amber, small, cursor-help carries
   the two-gate explanation via el-tooltip. */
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
</style>
