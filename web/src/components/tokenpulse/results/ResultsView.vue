<template>
  <div class="results-view">
    <div class="view-head">
      <div>
        <div class="view-title">结果<em>分析</em></div>
        <div class="view-sub">多上下文长度 · 完整指标 · 可视化图表 · 导出报告</div>
      </div>
    </div>

    <div class="results-grid" :class="{ 'side-collapsed': !!props.ui.runsCollapsed }">
      <!-- Left Column: Runs List -->
      <aside class="side-col">
        <RunsSidebar
          :runs="props.runs"
          :ui="props.ui"
          :collapsed="!!props.ui.runsCollapsed"
          @toggle-collapse="props.ui.runsCollapsed = !props.ui.runsCollapsed"
          @select-run="$emit('select-run', $event)"
          @toggle-compare="$emit('toggle-compare', $event)"
          @export-run="$emit('export-run', $event)"
          @delete-run="$emit('delete-run', $event)"
          @bulk-delete="$emit('bulk-delete', $event)"
          @update-ui="$emit('update-ui', $event)"
        />
      </aside>

      <!-- Right Column: Run Details -->
      <div class="main-col">
        <template v-if="selectedRun">
          <RunDetailPanel
            :run="selectedRun"
            :in-compare="props.ui.compareIds.includes(selectedRun.id)"
            @toggle-compare="$emit('toggle-compare', $event)"
            @delete-run="$emit('delete-run', $event)"
            @recheck-run="$emit('recheck-run', $event)"
            @recheck-failed="$emit('recheck-failed', $event)"
          />
          <ContextBrowserPanel
            :run="selectedRun"
            :ui="props.ui"
            @recheck-tier="$emit('recheck-tier', $event)"
          />
        </template>
        <div v-else class="empty">
          <el-icon size="24"><TrendCharts /></el-icon>
          请从左侧选择一组测试数据进行详细分析
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
// 结果分析 view: thin orchestrator composing the runs sidebar with the detail
// panels for the selected run. All mutations are relayed to App.vue.
import { computed } from 'vue'
import { TrendCharts } from '@element-plus/icons-vue'
import RunsSidebar from './RunsSidebar.vue'
import RunDetailPanel from './RunDetailPanel.vue'
import ContextBrowserPanel from './ContextBrowserPanel.vue'
import type { Run } from '../store'

interface UIState {
  view: string
  resultRunId: string | null
  compareIds: string[]
  metric: string
  lengthTab: string
  search: string
  sort: string
  bulk: string[]
  presets: Array<{ id: string; name: string; ids: string[]; metric: string }>
}

const props = defineProps<{
  runs: Run[]
  ui: any
}>()

defineEmits<{
  'select-run': [string]
  'toggle-compare': [string]
  'export-run': [string]
  'delete-run': [string]
  'recheck-run': [string]
  'recheck-failed': [string]
  'recheck-tier': [payload: { run_id: string; scenario: string; ctx: number }]
  'bulk-delete': [string[]]
  'update-ui': [Partial<UIState>]
}>()

const selectedRun = computed(() => props.runs.find((r) => r.id === props.ui.resultRunId))
</script>
