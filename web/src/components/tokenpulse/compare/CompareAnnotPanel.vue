<template>
  <el-card class="panel annot-panel" shadow="never">
    <template #header>
      <div class="p-head">
        <el-icon><Notebook /></el-icon>
        <div>
          <div class="p-kicker">Annotations</div>
          <div class="p-title">数据组标注 — 备注</div>
        </div>
        <span class="spacer"></span>
        <span class="dim" style="font-size: 11px">修改即时生效 · 本地标注</span>
      </div>
    </template>
    <div class="annot-grid">
      <div
        v-for="run in props.compareRuns"
        :key="run.id"
        class="annot-card"
        :style="{ '--c': run.color }"
      >
        <div class="annot-head">
          <span class="pv-dot" :style="{ background: run.color }"></span>
          <b>{{ run.name }}</b>
        </div>
        <div class="meta-l">模型 ID</div>
        <el-input v-model="run.modelId" size="small" />
        <div class="meta-l">备注</div>
        <el-input
          v-model="run.note"
          type="textarea"
          :rows="3"
          placeholder="硬件 / 量化 / 结论…"
        />
      </div>
    </div>
  </el-card>
</template>

<script setup lang="ts">
// Annotations panel: one editable card per compared run. v-model writes go
// straight onto the run objects; the store's runs watcher persists them.
import { Notebook } from '@element-plus/icons-vue'
import type { Run } from '../store'

const props = defineProps<{
  compareRuns: Run[]
}>()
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