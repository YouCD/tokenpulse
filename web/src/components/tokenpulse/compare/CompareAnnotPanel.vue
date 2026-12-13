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
        <span class="dim" style="font-size: 11px">只读展示 · 标注请在结果页详情修改</span>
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
        <div class="annot-row">
          <span class="meta-l">模型 ID</span>
          <span class="annot-val mono">{{ run.modelId || '—' }}</span>
        </div>
        <div class="annot-row annot-row-stack">
          <span class="meta-l">备注</span>
          <span class="annot-val annot-note">{{ run.note || '—' }}</span>
        </div>
      </div>
    </div>
  </el-card>
</template>

<script setup lang="ts">
// Annotations panel: read-only mirror per compared run. 模型 ID / 备注 的唯一
// 写入路径在结果页 RunDetailPanel（@change → PUT /api/runs/:id/annotate）；
// 对比实验室只展示，避免第二条写入路径把两处编辑语义搅在一起。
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

/* 字段行：标签左、值右，同一行；备注值保留换行。 */
.annot-row {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 10px;
}

/* 备注单独占上下两行：标签一行、内容一行全宽左对齐，
   长备注不再被挤在右侧窄列里换行。 */
.annot-row-stack {
  flex-direction: column;
  align-items: stretch;
  gap: 4px;
}

.annot-row-stack .annot-val {
  text-align: left;
}

.annot-row + .annot-row {
  margin-top: 10px;
}

.annot-row .meta-l {
  flex-shrink: 0;
}

.annot-val {
  font-size: 12.5px;
  line-height: 1.5;
  word-break: break-all;
  text-align: right;
  min-width: 0;
}

/* User-entered text: same ink colour as the editors it mirrors (see the
   .el-textarea__inner rule in main.css) — dimming it here made the note read
   as placeholder rather than content. */
.annot-note {
  white-space: pre-wrap;
  color: var(--ink);
}
</style>
