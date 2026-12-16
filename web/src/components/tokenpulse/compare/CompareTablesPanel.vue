<template>
  <el-card class="panel tables-panel" shadow="never">
    <template #header>
      <div class="p-head">
        <el-icon><List /></el-icon>
        <div>
          <div class="p-kicker">Comparison Tables</div>
          <div class="p-title">对比表格</div>
        </div>
        <span class="spacer"></span>
        <el-button size="small" @click="$emit('export')">
          <el-icon><Download /></el-icon>
          导出对比报告
        </el-button>
      </div>
    </template>

    <div class="pivot-wrap">
      <!-- Overall averages -->
      <section class="pivot-sec">
        <div class="pivot-head">
          <span class="ph-t">综合平均对比 <span class="dim">· {{ scenarioLabel }}</span></span>
          <span class="spacer"></span>
          <span class="dim ph-h">绿色高亮 = 该行最优</span>
        </div>
        <div class="pivot-scroll">
          <table class="pivot">
            <thead>
              <tr>
                <th class="pv-metric">指标</th>
                <th v-for="e in props.entries" :key="e.key" :style="{ color: e.color }">
                  <el-tooltip
                    placement="bottom"
                    popper-class="cmp-chip-pop"
                    :content="tooltipOf(e)"
                  >
                    <span class="pv-h">
                      <span class="pv-dot" :style="{ background: e.color }"></span>{{ e.name }}
                    </span>
                  </el-tooltip>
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
            <el-radio-button value="decTps">Decode 速度</el-radio-button>
            <el-radio-button value="ttft">TTFT</el-radio-button>
            <el-radio-button value="pfillTps">Prefill 速度</el-radio-button>
            <el-radio-button value="total">总耗时</el-radio-button>
          </el-radio-group>
        </div>
        <div class="pivot-scroll">
          <table class="pivot">
            <thead>
              <tr>
                <th class="pv-metric">上下文</th>
                <th v-for="e in props.entries" :key="e.key" :style="{ color: e.color }">
                  <el-tooltip
                    placement="bottom"
                    popper-class="cmp-chip-pop"
                    :content="tooltipOf(e)"
                  >
                    <span class="pv-h">
                      <span class="pv-dot" :style="{ background: e.color }"></span>{{ e.name }}
                    </span>
                  </el-tooltip>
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
        </div>
      </section>
    </div>
  </el-card>
</template>

<script setup lang="ts">
// 对比表格 panel: the overall-metrics pivot and the per-context-length pivot,
// both derived from the shared compareData model. Export is emitted upward
// because the CSV builder needs the run list, which lives in the view.
import { computed } from 'vue'
import { List, Download } from '@element-plus/icons-vue'
import { formatLength, formatStamp, metaLine, scenarioShort } from '../format'
import { buildOverallTable, buildLengthTable, type CmpEntry } from './compareData'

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

const metricMeta = computed(() => {
  const map: Record<string, { label: string; unit: string; unitLabel: string }> = {
    decTps: { label: 'Decode 速度', unit: 'tok/s', unitLabel: 'TOK/S' },
    ttft: { label: 'TTFT', unit: 's', unitLabel: 'S' },
    pfillTps: { label: 'Prefill 速度', unit: 'tok/s', unitLabel: 'TOK/S' },
    total: { label: '总耗时', unit: 's', unitLabel: 'S' },
  }
  return map[props.metric] || map.decTps
})

const overallTable = computed(() => buildOverallTable(props.entries))
const lengthTable = computed(() => buildLengthTable(props.entries, props.metric))

/** Column-header tooltip: the run's own note, same contract as the compare
 *  chips (note first, timestamp only as fallback so it is never empty).
 *  The shared popper class keeps the user's line breaks. */
function tooltipOf(e: CmpEntry): string {
  // 与 ComparePicker 的 chip tooltip 同一配方：note（或戳记兑底）+ 属性行。
  const lines = [(e.run.note || '').trim() || formatStamp(e.run.createdAt)]
  const m = metaLine(e.run.meta)
  if (m) lines.push(m)
  return lines.join('\n')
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
