<template>
  <div class="bench-view">
    <div class="view-head">
      <div>
        <div class="view-title">推理<em>测速台</em></div>
        <div class="view-sub">发送不同上下文长度 · 记录 Prefill / TTFT / Decode 全链路时序</div>
      </div>
    </div>

    <div class="bench-grid" :class="{ 'side-collapsed': !!props.ui.configCollapsed }">
      <!-- Left Column: Config only. Provider selection lives in the config
           panel's provider/model selects; provider CRUD moved into
           ProvidersManageDialog (opened by the 管理 button next to the
           provider select) so the sidebar carries one card instead of two. -->
      <aside class="side-col">
        <ConfigPanel
          :providers="props.providers"
          :selection="props.selection"
          :live="props.live"
          :collapsed="!!props.ui.configCollapsed"
          @start-test="$emit('start-test')"
          @stop-test="$emit('stop-test')"
          @update-sel="$emit('update-sel', $event)"
          @load-models="$emit('load-models', $event)"
          @manage-providers="showProviders = true"
          @toggle-collapse="props.ui.configCollapsed = !props.ui.configCollapsed"
        />
      </aside>

      <!-- Right Column: Monitor + Live Panel -->
      <div class="main-col">
        <MonitorPanel
          :live="props.live"
          :model-id="props.selection.modelId"
          :current-provider="currentProvider"
        />
        <RecordsPanel
          :live="props.live"
          :runs="props.runs"
          @recheck-tier="$emit('recheck-tier', $event)"
          @recheck-failed="$emit('recheck-failed', $event)"
        />
      </div>
    </div>

    <!-- Provider management dialog: CRUD only (add/edit/delete, load models,
         read-only model list). Mutations relay straight up to App.vue, which
         owns the store. -->
    <ProvidersManageDialog
      v-model="showProviders"
      :providers="props.providers"
      @add-provider="$emit('add-provider')"
      @edit-provider="$emit('edit-provider', $event)"
      @del-provider="$emit('del-provider', $event)"
      @load-models="$emit('load-models', $event)"
    />
  </div>
</template>

<script setup lang="ts">
// 测速台 view: thin orchestrator that composes the bench panels. All
// state lives in the Pinia store (via App.vue); this component only relays
// props down and emits up. The only local state is the provider-management
// dialog's visibility.
import { ref, computed, watch } from 'vue'
import ProvidersManageDialog from './ProvidersManageDialog.vue'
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
  'recheck-tier': [payload: { run_id: string; scenario: string; ctx: number }]
  'recheck-failed': [string]
  'start-test': []
  'stop-test': []
  'update-sel': [Partial<Selection>]
  'add-provider': []
  'edit-provider': [string]
  'del-provider': [string]
  'load-models': [string]
}>()

const showProviders = ref(false)

// Fold the config sidebar the moment a run starts: during a run the attention
// is on monitor + records, and the rail keeps the stop button one click away.
// Unfolding is always a manual choice afterwards (persisted in ui state).
watch(
  () => props.live.active,
  (active, was) => {
    if (active && !was) props.ui.configCollapsed = true
  },
)

const currentProvider = computed(() =>
  props.providers.find((p) => p.id === props.selection.providerId),
)
</script>
