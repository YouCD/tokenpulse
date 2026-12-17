<template>
  <el-card class="panel config-panel" :class="{ collapsed: props.collapsed }" shadow="never">
    <template #header>
      <div class="p-head">
        <el-icon><Operation /></el-icon>
        <div>
          <div class="p-kicker">Test Config</div>
          <div class="p-title">测试配置</div>
        </div>
        <span class="spacer"></span>
        <!-- Fold/expand toggle: folded, the sidebar becomes a 46px rail (see
             .bench-grid.side-collapsed) so a long run gets the full width for
             monitor + records; the stop button stays reachable as an icon. -->
        <el-tooltip :content="props.collapsed ? '展开测试配置' : '折叠测试配置'" placement="top">
          <el-button class="cfg-collapse-btn" size="small" @click="emit('toggle-collapse')">
            <el-icon><component :is="props.collapsed ? ArrowRight : ArrowLeft" /></el-icon>
          </el-button>
        </el-tooltip>
      </div>
    </template>

    <el-form v-if="!props.collapsed" :model="props.selection" label-position="top" size="small">
      <el-form-item label="服务商 Provider" class="inline-item">
        <el-select
          v-model="props.selection.providerId"
          placeholder="请选择服务商"
          @change="handleProviderChange"
          style="flex: 1"
        >
          <el-option
            v-for="provider in props.providers"
            :key="provider.id"
            :label="provider.name + (provider.kind === 'sim' ? '（模拟）' : '')"
            :value="provider.id"
          />
        </el-select>
        <!-- Entry point to provider CRUD: selection happens here, management
             (add/edit/delete/load models) lives in the dialog. -->
        <el-tooltip content="管理服务商" placement="top">
          <el-button class="prov-mgr-btn" @click="$emit('manage-providers')">
            <el-icon><Setting /></el-icon>
          </el-button>
        </el-tooltip>
      </el-form-item>

      <el-form-item class="inline-item">
        <template #label>
          <label class="lbl" style="margin: 0">模型 Model</label>
        </template>

        <div class="flexrow" style="flex: 1; gap: 8px">
          <!-- One control for both flows: filterable narrows the loaded
               model list while typing; allow-create accepts an arbitrary
               model id that is not in the list (the old manual-input
               toggle button + second el-input). default-first-option
               lets Enter pick the typed id directly. -->
          <el-select
            v-model="props.selection.modelId"
            placeholder="选择或输入模型 ID"
            filterable
            allow-create
            default-first-option
            style="flex: 1"
          >
            <el-option
              v-for="model in currentProviderModels"
              :key="model"
              :label="model"
              :value="model"
            />
          </el-select>
        </div>

        <!-- Only once a provider has RESOLVED with an empty model list: while
             the provider fetch is in flight (first open) currentProvider is
             undefined and this row would inflate the card past the rail's
             max-height, flashing a scrollbar for the first paint. -->
        <div v-if="currentProvider && !currentProviderModels.length" class="hint">
          <el-icon><InfoFilled /></el-icon>
          尚未加载模型列表，可直接输入模型 ID
          <el-button
            v-if="currentProvider"
            size="small"
            @click="$emit('load-models', currentProvider.id)"
          >
            立即加载
          </el-button>
        </div>
      </el-form-item>

      <el-form-item class="ctx-item scen-item">
        <template #label>
          <span>测试场景</span>
        </template>
        <el-checkbox
          class="select-all"
          size="small"
          :model-value="allScenariosSelected"
          :indeterminate="someScenariosSelected"
          @change="toggleAllScenarios"
        >
          全选
        </el-checkbox>
        <el-checkbox-group v-model="props.selection.scenarios" class="length-checkboxes">
          <el-checkbox v-for="sc in scenarios" :key="sc.id" :value="sc.id" size="small">
            {{ sc.label }}
          </el-checkbox>
        </el-checkbox-group>
      </el-form-item>

      <el-form-item class="ctx-item">
        <template #label>
          <div class="flexrow">
            <span>上下文长度</span>
            <el-checkbox
              class="select-all"
              size="small"
              :model-value="allSelected"
              :indeterminate="someSelected"
              @change="toggleAll"
            >
              全选
            </el-checkbox>
          </div>
        </template>
        <!-- Single group laid out as a 5-column grid so the wrapped second
             row lines up column-for-column with the first. -->
        <el-checkbox-group v-model="props.selection.lengths" class="length-checkboxes">
          <el-checkbox v-for="len in lengths" :key="len" :value="len" size="small">
            {{ formatLength(len) }}
          </el-checkbox>
        </el-checkbox-group>
        <div v-if="props.selection.lengths.some((l) => l >= 65536)" class="len-warn">
          <el-icon><Warning /></el-icon>
          已选超长上下文，测试时间将显著增加
        </div>
      </el-form-item>

      <div class="cfg-row">
        <el-form-item label="重复" class="tight-item">
          <el-input-number
            v-model="props.selection.repeats"
            :min="1"
            :max="5"
            size="small"
            style="width: 72px"
          />
        </el-form-item>
      </div>
      <div class="cfg-row">
        <el-form-item label="输出上限" class="tight-item">
          <el-radio-group v-model="props.selection.maxTokens" class="max-tokens-radio" size="small">
            <el-radio-button :value="256">256</el-radio-button>
            <el-radio-button :value="512">512</el-radio-button>
            <el-radio-button :value="1024">1024</el-radio-button>
          </el-radio-group>
        </el-form-item>
      </div>

      <div class="cfg-row">
        <el-form-item label="思考" class="tight-item">
          <el-radio-group v-model="props.selection.thinking" size="small">
            <el-radio value="auto">自动</el-radio>
            <el-radio value="enabled">开启</el-radio>
            <el-radio value="disabled">关闭</el-radio>
          </el-radio-group>
        </el-form-item>
      </div>
      <div class="cfg-row">
        <el-form-item label="回复模式" class="tight-item">
          <el-radio-group v-model="props.selection.replyMode" size="small">
            <el-tooltip content="测下限" placement="top">
              <el-radio value="free">自由生成</el-radio>
            </el-tooltip>
            <el-tooltip content="测上限" placement="top">
              <el-radio value="echo">模版续写</el-radio>
            </el-tooltip>
          </el-radio-group>
        </el-form-item>
      </div>
      <div class="cfg-row">
        <el-form-item label="自动重测" class="tight-item">
          <el-switch
            :model-value="props.selection.autoRecheck"
            @update:model-value="(v: any) => emit('update-sel', { autoRecheck: !!v })"
          />
          <el-tooltip
            content="测速结束后若仍有问题档位（失败 / 上下文偏差 / 异常），自动反复重测，直到全部干净或无法改善为止；结果就地并入原 run。关闭则全部手动。"
            placement="top"
          >
            <span class="hint">结束后自动重测直到收敛</span>
          </el-tooltip>
        </el-form-item>
      </div>
    </el-form>

    <!-- Vertical label for the folded rail: without it the 46px strip is two
         anonymous buttons and no longer says what it folds away. -->
    <div v-if="props.collapsed" class="rail-label">测试配置</div>

    <div v-if="!props.collapsed" class="cfg-est">
      {{ props.selection.scenarios.length }} 个场景 × {{ props.selection.lengths.length }} 个长度 ×
      {{ props.selection.repeats }} 轮 = {{ totalRequests }} 次请求 · 流式 SSE
    </div>

    <el-button
      v-if="props.live.active"
      class="btn-stop btn-big"
      type="danger"
      :title="props.collapsed ? '停止测速' : ''"
      @click="$emit('stop-test')"
    >
      <el-icon><CircleClose /></el-icon>
      <span class="btn-label">停止测速</span>
    </el-button>
    <el-button
      v-else
      class="btn-pri btn-big"
      type="primary"
      :title="props.collapsed ? '开始测速' : ''"
      @click="$emit('start-test')"
    >
      <el-icon><Lightning /></el-icon>
      <span class="btn-label">开始测速</span>
    </el-button>
  </el-card>
</template>

<script setup lang="ts">
// 测试配置 panel: provider / model selection, scenario & context-length
// checkboxes, repeats, max_tokens, and the start/stop button. Pure view —
// all mutations are emitted as `update-sel` patches.
import { computed } from 'vue'
import {
  Operation,
  Lightning,
  InfoFilled,
  Warning,
  CircleClose,
  Setting,
  ArrowLeft,
  ArrowRight,
} from '@element-plus/icons-vue'
import { formatLength, CONTEXT_LENGTHS, SCENARIOS } from '../format'
import type { Provider, Selection } from '../store'
import type { LiveState } from '../composables/useLiveRun'

const props = defineProps<{
  providers: Provider[]
  selection: Selection
  live: LiveState
  /** Folded to the narrow rail (owned by ui.configCollapsed in the store). */
  collapsed?: boolean
}>()

const emit = defineEmits<{
  'start-test': []
  'stop-test': []
  'update-sel': [Partial<Selection>]
  'load-models': [string]
  'manage-providers': []
  'toggle-collapse': []
}>()

const lengths = CONTEXT_LENGTHS
const scenarios = SCENARIOS

// "Select all" toggle state for the context-length checkbox group
const allSelected = computed(
  () => lengths.length > 0 && props.selection.lengths.length === lengths.length,
)
const someSelected = computed(() => props.selection.lengths.length > 0 && !allSelected.value)

function toggleAll(checked: boolean | string | number) {
  emit('update-sel', { lengths: checked ? [...lengths] : [] })
}

// Same "select all" semantics as the context-length group: the matrix runner
// iterates scenarios x contexts x concurrencies, so every extra scenario
// multiplies the request count.
const allScenariosSelected = computed(
  () => scenarios.length > 0 && props.selection.scenarios.length === scenarios.length,
)
const someScenariosSelected = computed(
  () => props.selection.scenarios.length > 0 && !allScenariosSelected.value,
)

function toggleAllScenarios(checked: boolean | string | number) {
  emit('update-sel', { scenarios: checked ? scenarios.map((s) => s.id) : [] })
}

const totalRequests = computed(
  () => props.selection.scenarios.length * props.selection.lengths.length * props.selection.repeats,
)

const currentProvider = computed(() =>
  props.providers.find((p) => p.id === props.selection.providerId),
)
const currentProviderModels = computed(() => currentProvider.value?.models || [])

function handleProviderChange(providerId: string) {
  const provider = props.providers.find((p) => p.id === providerId)
  if (provider && provider.models.length) {
    emit('update-sel', { modelId: provider.models[0] })
  } else {
    emit('update-sel', { modelId: '' })
  }
}
</script>

<style scoped>
/* ===== 上下文长度 label row ("全选" inside the label) =====
   :deep() is required because Element Plus internals live outside this
   component's scope (same pattern as App.vue). */

/* Config card: uniform 12px rhythm between all form rows */
.config-panel .el-form-item {
  margin-bottom: 12px;
}

/* 服务商 Provider: label and control on a single line.
   EP forces .el-form-item{display:block} under label-position="top",
   so restore the row layout for this item. */
.inline-item.el-form-item {
  display: flex;
  align-items: center;
  gap: 10px;
}

.inline-item :deep(.el-form-item__label) {
  margin-bottom: 0;
  flex: none;
  line-height: 1;
  white-space: nowrap;
  /* fixed label column so every control in the panel starts at the same x */
  width: 108px;
}

.inline-item :deep(.el-form-item__content) {
  flex: 1;
  margin-left: 0;
}

/* conditional hint (e.g. 尚未加载模型列表) wraps to its own line */
.inline-item .hint {
  flex-basis: 100%;
}

/* Compact single-line control rows: labels pinned to their text width so
   two short controls fit the 362px sidebar column on one line. */
.cfg-row {
  display: flex;
  gap: 10px;
  align-items: flex-start;
}
.cfg-row :deep(.el-form-item) {
  margin-bottom: 12px;
}
/* Keep the max_tokens radio trio on a single line instead of wrapping. */
.cfg-row :deep(.el-radio-group) {
  flex-wrap: nowrap;
}
/* Round-dot radios: EP's default 30px gap would overflow the 330px column. */
.cfg-row :deep(.el-radio) {
  margin-right: 14px;
}
/* label-position="top" forces display:block on form items; restore the
   single-line label+control layout for the compact rows. */
.tight-item.el-form-item {
  display: flex;
  align-items: center;
  gap: 10px;
}

.tight-item :deep(.el-form-item__label) {
  width: 108px;
  flex: none;
  padding-right: 6px;
  line-height: 24px;
  white-space: nowrap;
}
.tight-item :deep(.el-form-item__content) {
  margin-left: 0;
}
.tight-item.grow {
  flex: 1;
  min-width: 0;
}

/* Provider management button: compact icon next to the select. flex:none so
   the select keeps the remaining width instead of sharing it evenly.
   margin-left instead of a content-row gap: the select is flex:1 and EP's
   content row has no gap of its own, so without this the two sit flush. */
.prov-mgr-btn {
  flex: none;
  margin-left: 8px;
}

/* label→checkbox gap matches the 12px gap between checkbox rows */
.ctx-item :deep(.el-form-item__label) {
  margin-bottom: 12px;
}

/* label row: single line, tight line boxes */
.ctx-item .flexrow {
  display: flex;
  align-items: center;
  gap: 10px;
  line-height: 1;
}

/* "全选" toggle: compact, vertically centered with the 11px label text */
.ctx-item :deep(.el-checkbox.select-all) {
  margin: 0 0 0 2px;
  height: auto;
  line-height: 1;
  display: inline-flex;
  align-items: center;
}

.ctx-item :deep(.el-checkbox.select-all .el-checkbox__input) {
  display: inline-flex;
  align-items: center;
  line-height: 1;
}

.ctx-item :deep(.el-checkbox.select-all .el-checkbox__label) {
  font-size: 11px;
  font-weight: 400;
  line-height: 1;
  color: var(--dim);
  padding-left: 6px;
}

.ctx-item :deep(.el-checkbox.select-all.is-checked .el-checkbox__label) {
  color: var(--cyan);
}

/* 测试场景 keeps its label on the same row as the options: two short labels do
   not need the stacked layout the nine context tiers require. These rules sit
   after the .ctx-item ones on purpose — both compile to the same specificity,
   so source order is what lets margin-bottom:0 win over 12px. */
/* Scenario row: label + 全选 and the checkbox group on a single line,
   label pinned to the panel's fixed column. */
.scen-item.el-form-item {
  display: flex;
  align-items: center;
  gap: 10px;
}

.scen-item :deep(.el-form-item__label) {
  margin-bottom: 0;
  flex: none;
  width: 108px;
  white-space: nowrap;
  line-height: 1;
}

.scen-item :deep(.el-form-item__content) {
  flex: 1;
  margin-left: 0;
  /* gap between the 全选 chip and the checkbox group */
  gap: 10px;
}
</style>
