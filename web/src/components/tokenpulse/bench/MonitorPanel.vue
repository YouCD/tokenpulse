<template>
  <el-card class="panel monitor-panel" shadow="never">
    <template #header>
      <div class="p-head">
        <el-icon><TrendCharts /></el-icon>
        <div>
          <div class="p-kicker">Live Telemetry</div>
          <div class="p-title">实时遥测</div>
        </div>
        <el-tag
          v-if="live.active"
          :type="live.run?.providerKind === 'sim' ? 'info' : 'success'"
          size="small"
        >
          {{
            live.run?.providerKind === 'sim' ? '模拟引擎 · 3× 加速回放' : '实测 · OpenAI 兼容流式'
          }}
        </el-tag>
        <el-tag
          v-else-if="currentProvider"
          :type="currentProvider.kind === 'sim' ? 'info' : 'success'"
          size="small"
        >
          {{ currentProvider.kind === 'sim' ? '模拟引擎就绪' : currentProvider.name }}
        </el-tag>
        <span class="spacer"></span>
        <el-tooltip
          v-if="live.recheckSrc"
          :content="`源 run ${live.recheckSrc} · 结果就地并回`"
          placement="top"
        >
          <el-tag type="warning" size="small">重测中</el-tag>
        </el-tooltip>
        <el-tag :type="phaseType" size="small">{{ phaseText }}</el-tag>
      </div>
    </template>

    <!-- Telemetry Tiles -->
    <div class="tiles">
      <div class="tile" style="--c: var(--amber)">
        <div class="tile-l">
          <span class="dot" style="background: var(--amber); color: var(--amber)"></span>
          TTFT
        </div>
        <div class="tile-v">
          <TileNumber
            :value="ttftMs ? ttftDisplay : null"
            :decimals="ttftDecimals"
            separator=""
            :reset-key="ttftUnit"
          />
          <span class="unit">{{ ttftUnit }}</span>
        </div>
        <div class="tile-s">首 token 延迟</div>
      </div>

      <div class="tile" style="--c: var(--magenta)">
        <div class="tile-l">
          <span class="dot" style="background: var(--magenta); color: var(--magenta)"></span>
          Prefill 速度
        </div>
        <div class="tile-v">
          <TileNumber
            :value="lastRow?.pfillTps || null"
            :decimals="(lastRow?.pfillTps || 0) >= 1000 ? 0 : 1"
            separator=","
          />
          <span class="unit">tok/s</span>
        </div>
        <div class="tile-s">输入吞吐</div>
      </div>

      <div class="tile" style="--c: var(--green)">
        <div class="tile-l">
          <span class="dot" style="background: var(--green); color: var(--green)"></span>
          Decode 速度
        </div>
        <div class="tile-v">
          <TileNumber
            :value="live.speed || null"
            :decimals="live.speed >= 1000 ? 0 : 1"
            separator=","
          />
          <span class="unit">tok/s</span>
        </div>
        <div class="tile-s">生成吞吐</div>
      </div>

      <div class="tile" style="--c: var(--cyan)">
        <div class="tile-l">
          <span class="dot" style="background: var(--cyan); color: var(--cyan)"></span>
          输出 Tokens
        </div>
        <div class="tile-v">
          <TileNumber :value="live.tokens ?? 0" :decimals="0" separator="," />
          <span class="unit">tok</span>
        </div>
        <div class="tile-s">累计生成</div>
      </div>
    </div>

    <!-- Live Canvas -->
    <div class="canvas-wrap">
      <canvas ref="liveCanvas" style="display: block; width: 100%; height: 190px"></canvas>
    </div>

    <!-- Stream Panel -->
    <div class="stream" :class="{ live: live.active }">
      <div class="stream-head">
        <span class="stream-led"></span>
        OUTPUT STREAM · 生成预览
        <span class="spacer"></span>
        <span>{{ props.modelId }}</span>
      </div>
      <div class="stream-body" ref="streamBody">
        <template v-if="previewText">{{ previewText }}</template>
        <div v-else-if="!live.active" class="stream-idle">
          等待任务 — 配置左侧参数后点击「开始测速」。<br />
          内置模拟引擎可离线体验完整流程；接入真实 OpenAI 兼容接口即可获得实测数据。
        </div>
      </div>
      <div v-if="live.active && !live.ttft && live.cur" style="padding: 0 13px 8px">
        <span class="stream-status">
          ▍ PREFILL · 正在处理 {{ formatInt(live.cur.len) }} 输入 tokens…
        </span>
      </div>
      <div v-if="live.statusMsgs.length" class="stream-statuses">
        <div v-for="(s, i) in live.statusMsgs" :key="i">▍ {{ s }}</div>
      </div>
    </div>

    <!-- Progress Bar -->
    <div class="prog-row">
      <el-progress :percentage="progressPct" :show-text="false" class="prog-track" />
      <span class="prog-text">
        请求 {{ live.run?.rows.length || 0 }} / {{ totalExpected }} · 第 {{ curRound }}/{{
          live.run?.config.repeats || 1
        }}
        轮
      </span>
    </div>

    <!-- Progress Chips: one row per scenario — the label leads
         (写作：4k 8k …), the chips carry only the tier + speed. -->
    <div class="prog-chips">
      <div v-for="group in chipGroups" :key="group.key" class="chip-group">
        <span v-if="group.label" class="chip-group-label mono">{{ group.label }}：</span>
        <el-tag
          v-for="cell in group.cells"
          :key="cell.scenario + ':' + cell.len"
          size="small"
          :type="getChipType(cell.scenario, cell.len)"
        >
          {{ cell.label
          }}{{
            getChipAvg(cell.scenario, cell.len)
              ? ` · ${formatTps(getChipAvg(cell.scenario, cell.len)!.decTps)}t/s`
              : ''
          }}
        </el-tag>
      </div>
    </div>
  </el-card>
</template>

<script setup lang="ts">
// 实时遥测 panel: metric tiles, the live canvas chart, streaming preview,
// progress bar and per-scenario progress chips. Pure view — reads `live`
// telemetry, emits nothing.
import { ref, computed, onMounted, onUnmounted, nextTick, watch } from 'vue'
import { TrendCharts } from '@element-plus/icons-vue'
import TileNumber from '../common/TileNumber.vue'
import { formatInt, formatLength, formatTps, scenarioShort } from '../format'
import type { Provider } from '../store'
import type { BenchRow as Row } from '../api'
import type { LiveState } from '../composables/useLiveRun'
import { drawLiveCanvas } from './liveChart'

const props = defineProps<{
  live: LiveState
  modelId: string
  currentProvider: Provider | undefined
}>()

const liveCanvas = ref<HTMLCanvasElement>()
const streamBody = ref<HTMLElement>()

// The stream panel is a tail: keep it pinned to the bottom as tokens arrive,
// otherwise new output lands below the fold and nothing appears to move.
const previewText = computed<string>(() => {
  const rows = props.live.run?.rows || []
  return props.live.preview || (rows.length ? rows[rows.length - 1].preview : '') || ''
})

watch(previewText, () => {
  nextTick(() => {
    const el = streamBody.value
    if (el) el.scrollTop = el.scrollHeight
  })
})

const lastRow = computed(() => {
  const rows = props.live.run?.rows || []
  return rows.length ? rows[rows.length - 1] : null
})

// Current repetition round for the progress text (matrix order is
// ctx-outer / rep-inner, so round = floor(done / lengths) + 1, capped).
const curRound = computed(() => {
  const repeats = props.live.run?.config.repeats || 1
  const perRound = props.live.run?.config.lengths?.length || 1
  const done = props.live.run?.rows.length || 0
  return Math.min(repeats, Math.floor(done / perRound) + 1)
})

// TTFT tile: show ms below 1s, s above. Crossing the unit boundary snaps
// (resetKey) instead of animating across incompatible scales.
const ttftMs = computed(() => props.live.ttft || 0)
const ttftUnit = computed(() => (ttftMs.value >= 1000 ? 's' : 'ms'))
const ttftDisplay = computed(() => (ttftUnit.value === 's' ? ttftMs.value / 1000 : ttftMs.value))
const ttftDecimals = computed(() => {
  if (ttftMs.value >= 1000) return 2
  return ttftMs.value >= 100 ? 0 : 1
})

const phaseText = computed(() => {
  if (!props.live.active) return 'IDLE'
  if (props.live.ttft) return 'DECODE'
  if (props.live.cur) return 'PREFILL'
  return '准备'
})

const phaseType = computed(() => {
  if (!props.live.active) return 'info'
  if (props.live.ttft) return 'success'
  if (props.live.cur) return 'warning'
  return 'info'
})

// Progress chips are grouped per scenario: the label (写作：/ 开发：) leads a
// row of that scenario's tier chips (4k · 173.7t/s …). Single-scenario runs
// get one unlabelled row — except when the view is following an auto-recheck
// (live.recheckSrc), where the single deviated scenario is labelled so the
// recheck view is self-explanatory. Grouping per scenario keeps a run's tiers
// readable instead of the old interleaved "写作 · 4k"/"开发 · 4k" pairs.
interface ChipCell {
  scenario: string
  len: number
  label: string
}
interface ChipGroup {
  key: string
  label: string
  cells: ChipCell[]
}
const liveRunConfig = computed(() => (props.live.run as any)?.config)
const chipGroups = computed<ChipGroup[]>(() => {
  const lengths = (liveRunConfig.value?.lengths || []) as number[]
  const scens = (liveRunConfig.value?.scenarios || []) as string[]
  // Label the row when there are multiple scenarios, or when this view is an
  // auto-recheck (single deviated scenario) so its tier chip carries the name.
  // Guard scens.length>0 so an (impossible-but-defensive) empty scenario list
  // still falls back to the single unlabelled branch instead of rendering nothing.
  const multi = scens.length > 1 || (Boolean(props.live.recheckSrc) && scens.length > 0)
  if (!multi) {
    return [
      {
        key: 'single',
        label: '',
        cells: lengths.map((len) => ({ scenario: '', len, label: formatLength(len) })),
      },
    ]
  }
  return scens.map((sc) => ({
    key: sc,
    label: scenarioShort(sc),
    cells: lengths.map((len) => ({ scenario: sc, len, label: formatLength(len) })),
  }))
})

// The run's expected request count and completion percentage, both scaled by
// the scenario count: the matrix runner emits one point per
// (scenario, context, repeat), so counting only lengths understates the total.
const totalExpected = computed(() => {
  const cfg = liveRunConfig.value
  if (!cfg?.lengths) return 0
  return cfg.lengths.length * (cfg.scenarios?.length || 1) * (cfg.repeats || 1)
})
const progressPct = computed(() =>
  totalExpected.value && props.live.run?.rows?.length
    ? Math.min(100, (props.live.run.rows.length / totalExpected.value) * 100)
    : 0,
)

function getChipType(scenario: string, len: number): 'primary' | 'success' | 'danger' | 'info' {
  const rows =
    props.live.run?.rows.filter(
      (r: Row) => r.len === len && (!scenario || r.scenario === scenario),
    ) || []
  if (!rows.length) return 'info'

  const expected = props.live.run?.config.repeats || 1
  // Only treat the current context as in-flight while the run is active;
  // live.cur stays set after completion and would otherwise keep the last
  // chip cyan forever. The scenario must match too: a multi-scenario run
  // emits one tier per scenario, so len alone would also light up the same
  // tier of an already-finished scenario while another one is in flight.
  if (
    props.live.active &&
    props.live.cur?.len === len &&
    (!scenario || props.live.cur.scenario === scenario)
  )
    return 'primary'
  if (rows.length >= expected) {
    return rows.some((r: Row) => !r.ok) ? 'danger' : 'success'
  }
  return 'primary'
}

function getChipAvg(scenario: string, len: number): Row | null {
  const rows = ((props.live.run?.rows || []) as Row[]).filter(
    (r) => r.len === len && r.ok && (!scenario || r.scenario === scenario),
  )
  if (!rows.length) return null

  const avg = rows.reduce(
    (acc, r) => ({
      decTps: acc.decTps + r.decTps / rows.length,
      ttft: acc.ttft + r.ttft / rows.length,
      pfillTps: acc.pfillTps + r.pfillTps / rows.length,
    }),
    { decTps: 0, ttft: 0, pfillTps: 0 },
  )

  return avg as any
}

// Continuous render loop: the chart carries time-based animations (pulsing
// head dot, prefill pulse, idle water waves), so redraw every frame.
// Frames are skipped while the bench view is hidden (v-show) so we don't
// burn CPU in the background.
let rafId = 0
function renderLoop() {
  const cv = liveCanvas.value
  if (cv && cv.offsetParent !== null) drawLiveCanvas(cv, props.live)
  rafId = requestAnimationFrame(renderLoop)
}
onMounted(() => {
  nextTick(() => {
    if (liveCanvas.value) drawLiveCanvas(liveCanvas.value, props.live)
    rafId = requestAnimationFrame(renderLoop)
  })
})
onUnmounted(() => cancelAnimationFrame(rafId))
</script>
