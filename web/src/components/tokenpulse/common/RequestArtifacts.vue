<template>
  <!-- Forensic artifacts (bench/payload_store.go): the exact wire body and
       the assembled response record of each request, downloadable when the
       run persisted them. Requests/runs without references (older runs,
       persistence disabled, or a failed blob write) simply don't appear;
       an all-empty section never renders. -->
  <div v-if="artifactReqs.length || !runId" class="drawer-section">
    <div class="drawer-title">
      <el-icon><Download /></el-icon>
      取证工件
    </div>

    <div v-if="!runId" class="ar-hint">当前视图未携带 run id，无法定位工件</div>
    <div v-else-if="!artifactReqs.length" class="ar-hint">
      本档位未持久化报文/响应工件（旧 run 或持久化未启用）
    </div>
    <div v-else class="artifact-list">
      <div v-for="r in artifactReqs" :key="r.req_i" class="artifact-row">
        <span class="ar-label mono">请求 #{{ r.req_i }}</span>
        <span class="ar-links">
          <a
            v-if="payloadUrl(r.req_i)"
            :href="payloadUrl(r.req_i)!"
            :download="payloadFileName(r.req_i)"
            class="ar-link"
            >请求报文 ↓</a
          >
          <a
            v-if="responseUrl(r.req_i)"
            :href="responseUrl(r.req_i)!"
            :download="responseFileName(r.req_i)"
            class="ar-link"
            >响应记录 ↓</a
          >
        </span>
      </div>
    </div>
  </div>

  <!-- 重测历史：被重测覆盖的旧版本测量及其工件（revision=N 取旧引用）。
       旧于工件存档机制的合并没有引用，只展示版本头与磁盘查找提示。 -->
  <div v-if="revisions.length" class="drawer-section">
    <div class="drawer-title">
      <el-icon><RefreshRight /></el-icon>
      重测历史
    </div>

    <div v-for="rev in revisions" :key="rev.revision" class="rev-block">
      <div class="rev-head mono">版本 {{ rev.revision }} · 被重测 {{ rev.note }} 覆盖</div>
      <div v-if="revPrevReqs(rev).length" class="artifact-list">
        <div v-for="pr in revPrevReqs(rev)" :key="pr.req_i" class="artifact-row">
          <span class="ar-label mono">请求 #{{ pr.req_i }}</span>
          <span class="ar-links">
            <a
              v-if="pr.payload_sha256"
              :href="artifactQuery(pr.req_i, 'payload', rev.revision)"
              :download="payloadFileName(pr.req_i, rev.revision)"
              class="ar-link"
              title="下载该版本的原始请求 wire JSON"
              >请求报文 ↓</a
            >
            <a
              v-if="pr.response_path"
              :href="artifactQuery(pr.req_i, 'response', rev.revision)"
              :download="responseFileName(pr.req_i, rev.revision)"
              class="ar-link"
              title="下载该版本的完整响应记录"
              >响应记录 ↓</a
            >
          </span>
        </div>
      </div>
      <div v-else class="ar-hint">
        （该版本早于工件存档，文件仍可按 responses/&lt;run_id&gt;/ 约定在磁盘查找）
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { Download, RefreshRight } from '@element-plus/icons-vue'
import type { BenchRow as Row } from '../api'
import { useRequestArtifacts } from './requestArtifacts'

const props = defineProps<{
  request: Row
  runId: string
}>()

const {
  artifactReqs,
  artifactQuery,
  payloadUrl,
  responseUrl,
  payloadFileName,
  responseFileName,
  revisions,
  revPrevReqs,
} = useRequestArtifacts(
  computed(() => props.request),
  computed(() => props.runId),
)
</script>

<style scoped>
.drawer-section {
  margin-bottom: 24px;
}

.drawer-title {
  display: flex;
  align-items: center;
  gap: 8px;
  font-family: 'Space Grotesk', 'Noto Sans SC', sans-serif;
  font-size: 14px;
  font-weight: 600;
  color: var(--cyan);
  margin-bottom: 12px;
  padding-bottom: 8px;
  border-bottom: 1px solid var(--line);
}

/* Forensic artifact rows: one line per request carrying its downloads. */
.artifact-list {
  display: flex;
  flex-direction: column;
  gap: 7px;
}

.artifact-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  border: 1px solid var(--line);
  border-radius: 9px;
  padding: 7px 11px;
  background: var(--inp-bg);
}

.ar-label {
  font-size: 10.5px;
  color: var(--faint);
}

.ar-links {
  display: inline-flex;
  gap: 12px;
}

.ar-link {
  font-size: 11.5px;
  color: var(--cyan);
  text-decoration: none;
  cursor: pointer;
}

.ar-link:hover {
  text-decoration: underline;
}

.ar-hint {
  font-size: 11.5px;
  color: var(--faint);
  line-height: 1.6;
}

.rev-block {
  margin-bottom: 12px;
}

.rev-block:last-child {
  margin-bottom: 0;
}

.rev-head {
  font-size: 11px;
  color: var(--faint);
  margin-bottom: 6px;
}
</style>
