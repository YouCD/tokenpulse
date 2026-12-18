<template>
  <el-card ref="tablesCardRef" class="panel tables-panel" shadow="never">
    <template #header>
      <div class="p-head">
        <el-icon><List /></el-icon>
        <div>
          <div class="p-kicker">Comparison Tables</div>
          <div class="p-title">对比表格</div>
        </div>
        <span class="spacer"></span>
        <!-- Per-card share: this card alone (both pivots), same contract as
             the results view's 分享 button. -->
        <el-button size="small" :loading="sharing" @click="shareCard">
          <el-icon><Share /></el-icon>
          分享
        </el-button>
      </div>
    </template>

    <div class="pivot-wrap">
      <!-- Overall averages -->
      <section class="pivot-sec">
        <div class="pivot-head">
          <span class="ph-t">综合平均对比 <span class="dim">· {{ scenarioLabel }}</span></span>
          <span class="spacer"></span>
          <span class="dim ph-h">绿色高亮 = 该列最优</span>
          <!-- Export lives with the tables it exports (user's pick): the
               card-header position floated far above both sections. -->
          <el-button size="small" class="ph-export" @click="$emit('export')">
            <el-icon><Download /></el-icon>
            导出对比报告
          </el-button>
        </div>
        <div class="pivot-scroll">
          <table class="pivot">
            <thead>
              <tr>
                <th class="pv-metric">数据组</th>
                <th
                  v-for="d in overallPivot.defs"
                  :key="d.key"
                  :style="{ color: d.color }"
                  :class="{ 'u-block': d.unit === 'tok/s' }"
                >
                  {{ d.label }} <span class="pv-unit">{{ d.unit }}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="row in overallPivot.rows" :key="row.entry.key">
                <td class="pv-label">
                  <el-tooltip
                    placement="top"
                    popper-class="cmp-chip-pop"
                    :content="tooltipOf(row.entry)"
                    :disabled="!tooltipOf(row.entry)"
                  >
                    <span class="pv-h">
                      <span class="pv-dot" :style="{ background: row.entry.color }"></span
                      >{{ row.entry.name }}
                    </span>
                  </el-tooltip>
                </td>
                <td v-for="c in row.cells" :key="c.key" :class="{ best: c.best }">
                  <span class="pv-v">{{ c.text }}</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>

      <!-- Per context length -->
      <section class="pivot-sec">
        <div class="pivot-head">
          <span class="ph-t"
            >按上下文长度对比 <span class="dim">·</span> <em class="ph-m"
              >{{ metricMeta.label }}（{{ metricMeta.unitLabel }}）</em
            ></span
          >
          <span class="spacer"></span>
          <span class="dim ph-h">绿色高亮 = 该列最优</span>
          <!-- Metric switch living with the table itself: the per-length
               pivot used to follow the chart panel's radio only, so from the
               table's side a prefill comparison looked absent until the user
               happened to notice the switcher far above. Same ui.metric as
               the chart (single source of truth), so the two never diverge. -->
          <el-radio-group
            :model-value="props.metric"
            size="small"
            @update:model-value="(v: any) => $emit('update-metric', v)"
          >
            <el-radio-button value="decTps">Decode</el-radio-button>
            <el-radio-button value="ttft">TTFT</el-radio-button>
            <el-radio-button value="pfillTps">Prefill</el-radio-button>
            <el-radio-button value="total">总耗时</el-radio-button>
          </el-radio-group>
          <!-- Same export entry point as the overall section (user's pick),
               pinned to the far right of the row. -->
          <el-button size="small" class="ph-export" @click="$emit('export')">
            <el-icon><Download /></el-icon>
            导出对比报告
          </el-button>
        </div>
        <div class="pivot-scroll">
          <table class="pivot">
            <thead>
              <tr>
                <th class="pv-metric">数据组</th>
                <th v-for="l in lengthPivot.lens" :key="l">{{ formatLength(l) }}</th>
                <th>平均</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="row in lengthPivot.rows" :key="row.entry.key">
                <td class="pv-label">
                  <el-tooltip
                    placement="top"
                    popper-class="cmp-chip-pop"
                    :content="tooltipOf(row.entry)"
                    :disabled="!tooltipOf(row.entry)"
                  >
                    <span class="pv-h">
                      <span class="pv-dot" :style="{ background: row.entry.color }"></span
                      >{{ row.entry.name }}
                    </span>
                  </el-tooltip>
                </td>
                <td v-for="c in row.cells" :key="c.len ?? 'avg'" :class="{ best: c.best }">
                  <span class="pv-v">{{ c.text }}</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>
    </div>
  </el-card>
</template>

<script setup lang="ts">
// 对比表格 panel: the overall-metrics pivot and the per-context-length pivot,
// both derived from the shared compareData model. Export is emitted upward
// because the CSV builder needs the run list, which lives in the view.
import { computed, ref } from 'vue'
import { List, Download, Share } from '@element-plus/icons-vue'
import { useShareShot } from '../composables/useShareShot'
import { formatLength, scenarioShort } from '../format'
import { buildOverallPivot, buildLengthPivot, type CmpEntry } from './compareData'

const props = defineProps<{
  entries: CmpEntry[]
  metric: string
  // Active scenario of the shared switch ('' = 全部). The overall table's
  // subtitle used to be a fixed "全指标", which kept reading as "all data"
  // even after the user picked 开发/写作 — now it names the actual scope.
  scenario?: string
}>()

const scenarioLabel = computed(() => (props.scenario ? scenarioShort(props.scenario) : '全指标'))

defineEmits<{
  export: []
  'update-metric': [string]
}>()

// Per-card share (user's pick): this card alone (both pivots), same contract
// as the results view's ContextBrowserPanel 分享 button.
const tablesCardRef = ref<any>()
const { sharing, shareShot } = useShareShot()
function shareCard() {
  shareShot(tablesCardRef.value?.$el, 'tokenpulse-对比表格.png', 'TokenPulse · 对比表格')
}

const metricMeta = computed(() => {
  const map: Record<string, { label: string; unit: string; unitLabel: string }> = {
    decTps: { label: 'Decode', unit: 'tok/s', unitLabel: 'TOK/S' },
    ttft: { label: 'TTFT', unit: 's', unitLabel: 'S' },
    pfillTps: { label: 'Prefill', unit: 'tok/s', unitLabel: 'TOK/S' },
    total: { label: '总耗时', unit: 's', unitLabel: 'S' },
  }
  return map[props.metric] || map.decTps
})

const overallPivot = computed(() => buildOverallPivot(props.entries))
const lengthPivot = computed(() => buildLengthPivot(props.entries, props.metric))

/** Column-header tooltip: the run's note (备注) only — same contract as the
 *  compare chips, whose faces already carry model + stamp. No time/date line,
 *  no kv tags. The shared popper class keeps the user's line breaks. */
function tooltipOf(e: CmpEntry): string {
  return (e.run.note || '').trim()
}
</script>

<style scoped>
:deep(.el-card__body) {
  padding: 12px 16px 16px;
}
:deep(.el-card__header) {
  padding-left: 16px;
  padding-right: 16px;
}
</style>
