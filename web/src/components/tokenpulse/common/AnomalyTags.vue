<template>
  <span v-if="anomalies.length" class="anomaly-tags">
    <el-tooltip
      v-for="(a, i) in anomalies"
      :key="i"
      placement="top"
      :show-after="120"
    >
      <template #content>
        <div class="anomaly-tip">
          <b>{{ a.label }}</b>
          <div>{{ a.message }}</div>
          <div v-if="a.details && reqOf(a) != null" class="faint">请求 #{{ reqOf(a) }}</div>
        </div>
      </template>
      <el-tag
        size="small"
        :type="a.severity === 'error' ? 'danger' : 'warning'"
        effect="dark"
        class="anomaly-tag"
      >
        {{ a.label }}
      </el-tag>
    </el-tooltip>
  </span>
</template>

<script setup lang="ts">
// Anomaly tags: renders a point's detector findings (anomaly.go on the
// backend) as small colored tags with a tooltip carrying the full message.
// Shared by the bench 测试记录 table, the results 上下文浏览器 table and the
// request-detail drawer so one anomaly always looks the same everywhere.
//
// Findings are advisory: they render beside the ok/fail dot, never replace
// it — a low decode speed or early stop is still a completed measurement.
import type { ApiAnomaly } from '../api'

defineProps<{
  anomalies: ApiAnomaly[]
}>()

// The detector's Details map may carry the originating request index (point.go
// stamps `req` on every anomaly it collects); show it when present.
function reqOf(a: ApiAnomaly): number | null {
  const v = a.details?.req
  return typeof v === 'number' ? v : null
}
</script>

<style scoped>
.anomaly-tags {
  display: inline-flex;
  flex-wrap: wrap;
  gap: 3px;
  justify-content: center;
}

.anomaly-tag {
  height: 18px;
  padding: 0 6px;
  font-size: 10.5px;
  line-height: 16px;
  cursor: default;
}

.anomaly-tip {
  max-width: 260px;
  line-height: 1.5;
}

.anomaly-tip .faint {
  opacity: 0.7;
  margin-top: 2px;
}
</style>