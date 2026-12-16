<template>
  <div class="points-tables" @wheel="onWheel">
    <el-table
      :data="rows"
      stripe
      size="small"
      show-summary
      :summary-method="summary"
      :class="tableClass"
      @row-click="(r: Row) => emit('row-click', r)"
    >
      <el-table-column v-if="showScenarioColumn" label="场景" min-width="64" align="center" fixed>
        <template #default="{ row }">
          <span class="mono">{{ scenarioShort(row.scenario) }}</span>
        </template>
      </el-table-column>
      <el-table-column prop="len" label="上下文" min-width="65" align="center" fixed>
        <template #default="{ row }">
          <span class="ctx-cell">
            <span class="mono" :title="calibTip(row)" :style="row.calibCpt ? 'cursor: help' : ''">
              {{ formatLength(row.len) }}
            </span>
            <!-- 档位标签挂在上下文列：偏档/偏短描述的是本行的档位标签，与长度
                 同列才读得通；状态列只留解码/输出类守卫。 -->
            <el-tooltip v-if="ctxDevAnomaly(row)" placement="top" :show-after="120">
              <template #content>
                <div style="max-width: 260px; line-height: 1.5">
                  <b>{{ ctxDevAnomaly(row)?.label }}</b>
                  <div>{{ ctxDevAnomaly(row)?.message }}</div>
                </div>
              </template>
              <el-tag size="small" type="warning" effect="dark" class="ctx-dev-tag">偏档</el-tag>
            </el-tooltip>
            <el-tooltip v-if="ctxShortAnomaly(row)" placement="top" :show-after="120">
              <template #content>
                <div style="max-width: 260px; line-height: 1.5">
                  <b>{{ ctxShortAnomaly(row)?.label }}</b>
                  <div>{{ ctxShortAnomaly(row)?.message }}</div>
                </div>
              </template>
              <el-tag size="small" type="info" effect="dark" class="ctx-dev-tag">偏短</el-tag>
            </el-tooltip>
          </span>
        </template>
      </el-table-column>
      <el-table-column prop="rep" label="轮次" min-width="40" align="center">
        <template #header>
          <el-tooltip placement="top" :show-after="120">
            <template #content>
              <div style="max-width: 280px; line-height: 1.5">
                该档位的测试次数：配置要求测 N 次即第 0…N-1 轮；用户发起的重测
                就地并入一次，轮次 +1（原读数在后端 point_revisions 存档）
              </div>
            </template>
            <span style="cursor: help; border-bottom: 1px dashed var(--line2)">轮次</span>
          </el-tooltip>
        </template>
        <template #default="{ row }">
          <span class="mono">{{ roundCount(row) }}</span>
        </template>
      </el-table-column>
      <el-table-column label="Prompt tok" min-width="80" align="center">
        <template #default="{ row }">
          <span class="mono">{{ formatInt(row.promptTokens) }}</span>
        </template>
      </el-table-column>
      <!-- Prefill/Decode 分组沿用 LLM-SPEED 明细表的列结构：Prefill 组 =
           TTFT + 速度（净口径主值，扣 RTT，毛值收悬浮）；Decode 组 =
           净速（空窗校正，带 * 标）/ 均速（原始窗口）/ 净耗时 / 总耗时。 -->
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
            <span v-if="row.ok" style="color: var(--green); cursor: help" :title="decNetTip(row)"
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
            <AnomalyTags :anomalies="statusAnomalies(row)" />
            <!-- 截断可见化：服务端在 max_tokens 处停止（finish_reason=length）。
                 它不是测量错误——不进异常管线、不作为重测目标（重测同样会被截
                 断），但这一档的读数撞到了预算上限，必须让用户看见。 -->
            <el-tooltip v-if="row.finish_reason === 'length'" placement="top" :show-after="120">
              <template #content>
                <div style="max-width: 280px; line-height: 1.5">
                  <b>输出被截断</b>
                  <div>
                    服务端在 max_tokens 处停止（finish_reason=length）：本档输出已跑满预算，
                    指标按实际输出计算；想测完整输出需调大 max_tokens。
                  </div>
                </div>
              </template>
              <el-tag size="small" type="info" effect="dark" class="trunc-tag">截断</el-tag>
            </el-tooltip>
            <!-- 重测入口并入状态列：失败行与带上下文标记的行都给 ↻；
                 run 内只标记不自动重测，run 结束后才开放。 -->
            <el-tooltip
              v-if="recheckingTiers && recheckingTiers.has(tierKey(row))"
              placement="top"
              content="此档重测进行中，新读数回填后自动更新"
            >
              <span class="recheck-spin">
                <el-icon><RefreshRight /></el-icon>
              </span>
            </el-tooltip>
            <el-tooltip
              v-else-if="recheckEnabled && (!row.ok || ctxMarked(row))"
              placement="top"
              content="重测此档（新建单档 run；run 结束后台账已含本轮观测，重测即按完整上下文收敛）"
            >
              <el-button
                size="small"
                class="recheck-btn"
                @click.stop="
                  emit('recheck-tier', { run_id: runId, scenario: row.scenario, ctx: row.len })
                "
              >
                <el-icon><RefreshRight /></el-icon>
              </el-button>
            </el-tooltip>
            <!-- 停滞留痕（两档门限，LLM-SPEED 同款）：≥0.5s 的块间空窗只标注
                 不改读数；>1s 的部分才在净口径中封顶扣除 -->
            <el-tooltip v-if="row.ok && row.stallMs > 0" placement="top" :content="stallTip(row)">
              <span class="stall-badge">⚠停滞 {{ formatDuration(row.stallMs) }}</span>
            </el-tooltip>
          </div>
        </template>
      </el-table-column>
    </el-table>

    <!-- 失败记录：只由调用方传入 errorRows 时渲染（测试记录面板的主表已含
         失败行，不再重复一张表）。 -->
    <div v-if="errorRows && errorRows.length" class="err-rows">
      <div class="p-head" style="margin-top: 14px">
        <el-icon style="color: var(--err)"><Warning /></el-icon>
        <div class="p-title" style="font-size: 13px">失败记录</div>
        <span class="spacer"></span>
        <span class="dim" style="font-size: 10.5px">点击查看完整错误信息</span>
      </div>
      <el-table
        :data="errorRows"
        stripe
        size="small"
        class="err-table"
        @row-click="(r: Row) => emit('row-click', r)"
      >
        <el-table-column v-if="showScenarioColumn" label="场景" width="64" align="center">
          <template #default="{ row }">
            <span class="mono">{{ scenarioShort(row.scenario) }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="len" label="上下文" width="75" align="center">
          <template #default="{ row }">
            <span class="mono" :title="calibTip(row)" :style="row.calibCpt ? 'cursor: help' : ''">
              {{ formatLength(row.len) }}
            </span>
          </template>
        </el-table-column>
        <el-table-column prop="rep" label="轮次" width="80" align="center">
          <template #default="{ row }">
            <span class="mono">{{ roundCount(row) }}</span>
          </template>
        </el-table-column>
        <el-table-column prop="err" label="错误信息" align="center" />
        <el-table-column
          v-if="recheckEnabled || recheckingTiers"
          label=""
          width="52"
          align="center"
        >
          <template #default="{ row }">
            <el-tooltip
              v-if="recheckingTiers && recheckingTiers.has(tierKey(row))"
              placement="top"
              content="此档重测进行中，新读数回填后自动更新"
            >
              <span class="recheck-spin">
                <el-icon><RefreshRight /></el-icon>
              </span>
            </el-tooltip>
            <el-tooltip
              v-else
              content="重测此档（新建单档 run；run 结束后台账已含本轮观测，重测即按完整上下文收敛）"
              placement="top"
            >
              <el-button
                size="small"
                class="recheck-btn"
                @click.stop="
                  emit('recheck-tier', { run_id: runId, scenario: row.scenario, ctx: row.len })
                "
              >
                <el-icon><RefreshRight /></el-icon>
              </el-button>
            </el-tooltip>
          </template>
        </el-table-column>
      </el-table>
    </div>
  </div>
</template>

<script setup lang="ts">
// 档位明细表（主表 + 可选失败记录表）：bench 测试记录与 results 按上下文
// 长度浏览共用同一套列、标签、门禁与口径，避免两处模板手工同步漂移。
// 调用方只负责外围（卡片头、图表、场景切换、length tab）与数据来源。
import { RefreshRight, Warning } from '@element-plus/icons-vue'
import AnomalyTags from './AnomalyTags.vue'
import { formatDuration, formatInt, formatLength, formatTps, scenarioShort } from '../format'
import { calibTip, decNetTip, preCaliberTip, stallTip } from '../caliberTips'
import {
  ctxDevAnomaly,
  ctxMarked,
  ctxShortAnomaly,
  roundCount,
  statusAnomalies,
  type BenchRow as Row,
} from '../api'

const props = withDefaults(
  defineProps<{
    rows: Row[]
    runId: string
    recheckEnabled: boolean
    /** 多场景单表时才显示场景列（测试记录按场景分表，不需要）。 */
    showScenarioColumn?: boolean
    /** 传入非空数组时渲染失败记录表；null/空 = 不渲染。 */
    errorRows?: Row[] | null
    tableClass?: string
    /** 重测进行中的档位键（"scenario:ctx"）：命中的行把 ↻ 换成旋转图标，
     *  其余行按钮照常隐藏（重测期间不允许再开新的重测）。null = 无重测。 */
    recheckingTiers?: Set<string> | null
  }>(),
  { showScenarioColumn: false, errorRows: null, tableClass: 'live-table', recheckingTiers: null },
)

function tierKey(row: Row) {
  return `${row.scenario}:${row.len}`
}

const emit = defineEmits<{
  'row-click': [Row]
  'recheck-tier': [payload: { run_id: string; scenario: string; ctx: number }]
}>()

// 横向滚轮支持：浏览器滚轮只映射纵向，EP 的横向滚动条默认悬停才显示；
// 表格溢出时把 deltaY 并入 scrollLeft（到头后不拦截，让页面继续滚）。
const onWheel = (e: WheelEvent) => {
  const wrap = (e.currentTarget as HTMLElement).querySelector('.el-scrollbar__wrap')
  if (!wrap) return
  const max = wrap.scrollWidth - wrap.clientWidth
  if (max <= 0) return
  const next = Math.min(max, Math.max(0, wrap.scrollLeft + e.deltaY))
  if (next !== wrap.scrollLeft) {
    e.preventDefault()
    wrap.scrollLeft = next
  }
}

// 平均值脚注：只对成功行求均（失败行的 0 值不进分母），数组顺序逐格镜像
// 可见叶子列：[场景?] 上下文/轮次/Prompt tok/TTFT/速度/未缓存/净速/均速/
// 净耗时/总耗时/输出tok/状态（状态脚注留空：行内点已表达成败，
// 失败档计数在头部「重测失败档」按钮里，计数格属重复信息）。
const summary = (): string[] => {
  const okRows = props.rows.filter((r) => r.ok)
  const n = okRows.length
  const avg = (pick: (r: Row) => number) => (n ? okRows.reduce((s, r) => s + pick(r), 0) / n : 0)
  const uncRows = okRows.filter((r) => r.pfillUncachedTps)
  const dash = '—'
  return [
    ...(props.showScenarioColumn ? [''] : []),
    '平均值',
    '',
    n ? formatInt(avg((r) => r.promptTokens)) : dash,
    n ? formatDuration(avg((r) => r.ttft)) : dash,
    n ? formatTps(avg((r) => r.pfillNetTps || r.pfillTps)) : dash,
    uncRows.length
      ? formatTps(uncRows.reduce((s, r) => s + (r.pfillUncachedTps || 0), 0) / uncRows.length)
      : dash,
    n ? formatTps(avg((r) => r.decTpsAdj || r.decTps)) : dash,
    n ? formatTps(avg((r) => r.decTps)) : dash,
    n ? formatDuration(avg((r) => r.netTime)) : dash,
    n ? formatDuration(avg((r) => r.decTime || r.dec)) : dash,
    n ? formatInt(avg((r) => r.out)) : dash,
    '',
  ]
}
</script>

<style scoped>
/* Status cell: dot plus any anomaly tags, stacked — a point's anomalies read
   identically in every view that hosts this table. */
.st-cell {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 3px;
}

/* Truncation badge: info-tone, same footprint as the stall badge so the
   stacked status cell keeps its rhythm. */
.trunc-tag {
  font-size: 10.5px;
  cursor: help;
}

/* Stall trace badge (LLM-SPEED's ⚠停滞): amber, small, tooltip carries the
   two-gate explanation. */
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
