<template>
  <el-dialog
    :model-value="props.modelValue"
    title="服务商管理"
    width="560px"
    append-to-body
    @update:model-value="$emit('update:modelValue', $event)"
  >
    <div class="providers-list">
      <div
        v-for="provider in props.providers"
        :key="provider.id"
        class="provider-card"
        :class="{
          ready: provider.status === 'ready',
          loading: provider.status === 'loading',
          error: provider.status === 'error',
        }"
      >
        <div class="prov-top">
          <span class="led"></span>
          <el-tooltip :content="provider.name" placement="top">
            <b class="prov-name">{{ provider.name }}</b>
          </el-tooltip>
          <span class="spacer"></span>
          <el-tooltip content="编辑" placement="top">
            <el-button size="small" circle @click="$emit('edit-provider', provider.id)">
              <el-icon><Edit /></el-icon>
            </el-button>
          </el-tooltip>
          <el-tooltip content="删除" placement="top">
            <el-button
              size="small"
              circle
              type="danger"
              @click="$emit('del-provider', provider.id)"
            >
              <el-icon><Delete /></el-icon>
            </el-button>
          </el-tooltip>
        </div>

        <el-tooltip :content="provider.baseUrl" placement="top">
          <div class="prov-url mono">
            {{
              provider.kind === 'sim' ? '内置离线引擎 · 无需网络 · 虚拟时钟 ×3' : provider.baseUrl
            }}
          </div>
        </el-tooltip>

        <div class="prov-actions">
          <el-button
            size="small"
            class="load-models-btn"
            :loading="provider.status === 'loading'"
            @click="$emit('load-models', provider.id)"
          >
            <el-icon v-if="provider.status !== 'loading'"><Refresh /></el-icon>
            {{ provider.status === 'loading' ? '加载中…' : '加载模型' }}
          </el-button>
          <span class="mcount">
            {{
              provider.models.length
                ? `${provider.models.length} 个模型`
                : provider.status === 'error'
                  ? '加载失败'
                  : '未加载'
            }}
          </span>
        </div>

        <div v-if="provider.err" class="prov-err">
          {{ provider.err }}
        </div>

        <!-- Model list is informational and collapsed by default: the dialog's
             job is CRUD, and a gateway can return hundreds of ids that would
             stretch the card (and the dialog body) far past what managing
             providers needs. The mcount badge next 加载模型 already says how
             many loaded; expanding reveals the ids (search included) for a
             quick sanity check after loading. Picking a model happens in the
             config panel's model select, so entries stay non-clickable. -->
        <div v-if="provider.models.length" class="model-toggle-row">
          <el-button size="small" text @click="toggleModels(provider.id)">
            <el-icon class="mt-arrow" :class="{ 'is-open': !modelsCollapsed(provider.id) }">
              <ArrowRight />
            </el-icon>
            {{ modelsCollapsed(provider.id) ? '查看模型列表' : '收起模型列表' }}
          </el-button>
        </div>

        <template v-if="provider.models.length && !modelsCollapsed(provider.id)">
          <div class="model-search">
            <el-input
              v-model="modelQuery[provider.id]"
              size="small"
              placeholder="搜索模型…"
              clearable
              :prefix-icon="Search"
            />
          </div>

          <div class="model-list">
            <div v-for="model in filteredModels(provider)" :key="model" class="model-item">
              <span class="model-name">{{ model }}</span>
            </div>
          </div>
          <div v-if="!filteredModels(provider).length" class="hint">无匹配模型</div>
        </template>
      </div>

      <div v-if="!props.providers.length" class="empty">
        <el-icon size="24"><Setting /></el-icon>
        还没有服务商<br />
        点击下方「添加服务商」接入 OpenAI 兼容接口
      </div>
    </div>

    <template #footer>
      <el-button type="primary" @click="$emit('add-provider')">
        <el-icon><Plus /></el-icon>
        添加服务商
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
// 服务商管理弹窗: the CRUD half of the old ProvidersPanel card (status LEDs,
// edit/delete, model loading, read-only model list). The *selection* half
// moved into ConfigPanel — the provider select and the model select there are
// the only way to choose what to test, so this dialog no longer emits
// pick-model and model rows are plain text.
import { reactive } from 'vue'
import { Setting, Plus, Edit, Delete, Refresh, Search, ArrowRight } from '@element-plus/icons-vue'
import type { Provider } from '../store'

const props = defineProps<{
  modelValue: boolean
  providers: Provider[]
}>()

defineEmits<{
  'update:modelValue': [boolean]
  'add-provider': []
  'edit-provider': [string]
  'del-provider': [string]
  'load-models': [string]
}>()

// Per-provider model search boxes; keyed by provider id so several cards can
// be filtered independently.
const modelQuery = reactive<Record<string, string>>({})
function filteredModels(provider: { id: string; models: string[] }): string[] {
  const q = (modelQuery[provider.id] || '').trim().toLowerCase()
  if (!q) return provider.models
  return provider.models.filter((m) => m.toLowerCase().includes(q))
}

// Model lists start collapsed (the dialog is for CRUD; the ids are a quick
// look, not the main content). The map stores explicit user overrides only:
// a missing entry means the default (collapsed), so providers loaded after
// the dialog opened collapse too.
const collapsedModels = reactive<Record<string, boolean>>({})
function modelsCollapsed(id: string): boolean {
  return collapsedModels[id] !== false
}
function toggleModels(id: string) {
  collapsedModels[id] = !modelsCollapsed(id)
}
</script>

<style scoped>
/* The dialog body can grow tall with several providers; cap it and scroll
   instead of pushing the footer off screen. */
:deep(.el-dialog__body) {
  max-height: 60vh;
  overflow-y: auto;
}

/* Collapse toggle row: thin, sits between the load-models row and the list. */
.model-toggle-row {
  margin-top: 6px;
}

.model-toggle-row .el-button {
  height: auto;
  padding: 2px 4px;
  font-size: 11px;
  color: var(--dim);
}

.model-toggle-row .el-button:hover {
  color: var(--cyan);
}

/* Caret rotates open, same idiom as the results sidebar's group carets. */
.mt-arrow {
  transition: transform 0.15s;
  margin-right: 4px;
}

.mt-arrow.is-open {
  transform: rotate(90deg);
}
</style>
