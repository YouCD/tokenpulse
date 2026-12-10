<template>
  <div class="bench-view">
    <div class="view-head">
      <div>
        <div class="view-title">推理<em>测速台</em></div>
        <div class="view-sub">发送不同上下文长度 · 记录 Prefill / TTFT / Decode 全链路时序</div>
      </div>
    </div>

    <div class="bench-grid">
      <!-- Left Column: Providers + Config -->
      <aside class="side-col">
        <ProvidersPanel
          :providers="props.providers"
          :selection="props.selection"
          @add-provider="$emit('add-provider')"
          @edit-provider="$emit('edit-provider', $event)"
          @del-provider="$emit('del-provider', $event)"
          @load-models="$emit('load-models', $event)"
          @pick-model="$emit('pick-model', $event[0], $event[1])"
        />
        <ConfigPanel
          :providers="props.providers"
          :selection="props.selection"
          :live="props.live"
          @start-test="$emit('start-test')"
          @stop-test="$emit('stop-test')"
          @update-sel="$emit('update-sel', $event)"
          @load-models="$emit('load-models', $event)"
        />
      </aside>

      <!-- Right Column: Monitor + Live Panel -->
      <div class="main-col">
        <MonitorPanel
          :live="props.live"
          :model-id="props.selection.modelId"
          :current-provider="currentProvider"
        />
        <RecordsPanel :live="props.live" :runs="props.runs" />
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
// 测速台 view: thin orchestrator that composes the four bench panels. All
// state lives in the Pinia store (via App.vue); this component only relays
// props down and emits up.
import { computed } from 'vue'
import ProvidersPanel from './ProvidersPanel.vue'
import ConfigPanel from './ConfigPanel.vue'
import MonitorPanel from './MonitorPanel.vue'
import RecordsPanel from './RecordsPanel.vue'
import type { Provider, Selection, Run } from '../store'
import type { LiveState } from '../composables/useLiveRun'

const props = defineProps<{
  providers: Provider[]
  selection: Selection
  live: LiveState
  runs: Run[]
  ui: any
}>()

defineEmits<{
  'start-test': []
  'stop-test': []
  'update-sel': [Partial<Selection>]
  'add-provider': []
  'edit-provider': [string]
  'del-provider': [string]
  'load-models': [string]
  'pick-model': [string, string]
}>()

const currentProvider = computed(() =>
  props.providers.find((p) => p.id === props.selection.providerId),
)
</script>
