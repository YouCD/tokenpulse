<template>
  <el-card class="panel providers-panel" shadow="never">
    <template #header>
      <div class="p-head">
        <el-icon><Setting /></el-icon>
        <div>
          <div class="p-kicker">Providers</div>
          <div class="p-title">服务商</div>
        </div>
        <span class="spacer"></span>
        <el-button size="small" @click="$emit('add-provider')">
          <el-icon><Plus /></el-icon>
          添加
        </el-button>
      </div>
    </template>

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
          <b class="prov-name" :title="provider.name">{{ provider.name }}</b>
          <span class="spacer"></span>
          <el-button
            size="small"
            circle
            @click="$emit('edit-provider', provider.id)"
            title="编辑"
          >
            <el-icon><Edit /></el-icon>
          </el-button>
          <el-button
            size="small"
            circle
            type="danger"
            @click="$emit('del-provider', provider.id)"
            title="删除"
          >
            <el-icon><Delete /></el-icon>
          </el-button>
        </div>

        <div class="prov-url mono" :title="provider.baseUrl">
          {{
            provider.kind === 'sim'
              ? '内置离线引擎 · 无需网络 · 虚拟时钟 ×3'
              : provider.baseUrl
          }}
        </div>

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

        <div v-if="provider.models.length" class="model-search">
          <el-input
            v-model="modelQuery[provider.id]"
            size="small"
            placeholder="搜索模型…"
            clearable
            :prefix-icon="Search"
          />
        </div>

        <div v-if="provider.models.length" class="model-list">
          <div
            v-for="model in filteredModels(provider)"
            :key="model"
            class="model-item"
            :class="{
              active:
                props.selection.providerId === provider.id &&
                props.selection.modelId === model,
            }"
            @click="$emit('pick-model', provider.id, model)"
            :title="model"
          >
            <span class="model-name">{{ model }}</span>
            <el-icon
              v-if="
                props.selection.providerId === provider.id &&
                props.selection.modelId === model
              "
              class="check-icon"
            >
              <Check />
            </el-icon>
          </div>
        </div>
        <div v-if="provider.models.length && !filteredModels(provider).length" class="hint">
          无匹配模型
        </div>
      </div>

      <div v-if="!props.providers.length" class="empty">
        <el-icon size="24"><Setting /></el-icon>
        还没有服务商<br />
        点击「添加」接入 OpenAI 兼容接口
      </div>
    </div>
  </el-card>
</template>

<script setup lang="ts">
// 服务商 panel: provider cards with status LEDs, model-list loading, per-card
// model search, and click-to-pick. Pure view — all mutations are emitted.
import { reactive } from 'vue'
import { Setting, Plus, Edit, Delete, Refresh, Check, Search } from '@element-plus/icons-vue'
import type { Provider, Selection } from '../store'

const props = defineProps<{
  providers: Provider[]
  selection: Selection
}>()

defineEmits<{
  'add-provider': []
  'edit-provider': [string]
  'del-provider': [string]
  'load-models': [string]
  'pick-model': [string, string]
}>()

// Per-provider model search boxes; keyed by provider id so several cards can
// be filtered independently.
const modelQuery = reactive<Record<string, string>>({})
function filteredModels(provider: { id: string; models: string[] }): string[] {
  const q = (modelQuery[provider.id] || '').trim().toLowerCase()
  if (!q) return provider.models
  return provider.models.filter((m) => m.toLowerCase().includes(q))
}
</script>