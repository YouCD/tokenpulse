<template>
  <div class="request-detail">
    <div class="drawer-section">
      <div class="drawer-title">
        <el-icon><Clock /></el-icon>
        请求概览
      </div>

      <div class="dgrid">
        <div class="dcell">
          <div class="dl">上下文长度</div>
          <div class="dv">{{ formatLength(request.len) }}</div>
        </div>
        <div class="dcell">
          <div class="dl">重复轮次</div>
          <div class="dv">{{ request.rep }}</div>
        </div>
        <div class="dcell">
          <div class="dl">Prompt Tokens</div>
          <div class="dv">{{ formatInt(request.promptTokens) }}</div>
        </div>
        <div class="dcell">
          <div class="dl">输出 Tokens</div>
          <div class="dv">{{ formatInt(request.out) }}</div>
        </div>
      </div>
    </div>

    <div class="drawer-section">
      <div class="drawer-title">
        <el-icon><TrendCharts /></el-icon>
        性能指标
      </div>

      <div class="dgrid">
        <div class="dcell">
          <div class="dl">TTFT (首字延迟)</div>
          <div class="dv" style="color: var(--amber)">{{ formatDuration(request.ttft) }}</div>
        </div>
        <div class="dcell">
          <div class="dl">Prefill 耗时</div>
          <div class="dv">{{ formatDuration(request.prefill) }}</div>
        </div>
        <div class="dcell">
          <div class="dl">Prefill 速度</div>
          <div class="dv" style="color: var(--magenta)">
            {{ formatTps(request.pfillNetTps || request.pfillTps) }} tok/s
          </div>
        </div>
        <div class="dcell">
          <div class="dl">Decode 耗时</div>
          <div class="dv">{{ formatDuration(request.dec) }}</div>
        </div>
        <div class="dcell">
          <div class="dl">Decode 速度</div>
          <div class="dv" style="color: var(--green)">{{ formatTps(request.decTps) }} tok/s</div>
        </div>
        <div class="dcell">
          <div class="dl">Decode 净速</div>
          <div class="dv" style="color: var(--green)">
            {{ formatTps(request.decTpsAdj || request.decTps) }} tok/s{{ request.gapCorrected ? '*' : '' }}
          </div>
        </div>
        <div class="dcell">
          <div class="dl">总耗时</div>
          <div class="dv">{{ formatDuration(request.total) }}</div>
        </div>
      </div>
    </div>

    <!-- Anomaly findings: advisory warnings from the backend detector
         (anomaly.go). Shown even for ok rows — an early stop or a stall is
         still a completed measurement. -->
    <div v-if="request.anomalies?.length" class="drawer-section">
      <div class="drawer-title" style="color: var(--amber)">
        <el-icon><Warning /></el-icon>
        异常检测
      </div>

      <div class="anomaly-list">
        <div
          v-for="(a, i) in request.anomalies"
          :key="i"
          class="anomaly-item"
          :class="a.severity === 'error' ? 'is-error' : 'is-warning'"
        >
          <div class="ai-head">
            <b>{{ a.label }}</b>
            <span class="ai-req" v-if="reqOf(a) != null">请求 #{{ reqOf(a) }}</span>
          </div>
          <div class="ai-msg">{{ a.message }}</div>
        </div>
      </div>
    </div>

    <div v-if="request.ok" class="drawer-section">
      <div class="drawer-title">
        <el-icon><Document /></el-icon>
        生成内容预览
      </div>

      <div class="preview-block">
        {{ request.preview }}
      </div>
    </div>

    <div v-if="!request.ok" class="drawer-section">
      <div class="drawer-title" style="color: var(--err)">
        <el-icon><Warning /></el-icon>
        错误信息
      </div>

      <div class="err-block">
        {{ request.err || '未知错误' }}
      </div>
    </div>

    <div class="drawer-section">
      <div class="drawer-title">
        <el-icon><InfoFilled /></el-icon>
        指标说明
      </div>

      <div class="metric-explanation">
        <div class="metric-item">
          <div class="metric-label" style="color: var(--amber)">TTFT</div>
          <div class="metric-desc">首 token 延迟：从发送请求到收到第一个生成 token 的时间</div>
        </div>
        <div class="metric-item">
          <div class="metric-label" style="color: var(--magenta)">Prefill 速度</div>
          <div class="metric-desc">
            输入吞吐：处理输入 prompt 的速度（tokens/秒）；主值为净口径（扣网络 RTT 基线，扣减封顶 TTFT 一半），RTT 基线未测得时回退毛口径
          </div>
        </div>
        <div class="metric-item">
          <div class="metric-label" style="color: var(--green)">Decode 速度</div>
          <div class="metric-desc">生成吞吐：生成输出 token 的速度（tokens/秒）</div>
        </div>
        <div class="metric-item">
          <div class="metric-label" style="color: var(--green)">Decode 净速</div>
          <div class="metric-desc">
            空窗校正口径：completion tokens ÷ 校正窗口（相邻内容块间隔 >1s 的部分逐段封顶，剔除传输/调度停滞拖尾）；带 * 表示已发生校正，与均速不同时两者并列展示以量化停滞影响
          </div>
        </div>
        <div class="metric-item">
          <div class="metric-label" style="color: var(--cyan)">输出 Tokens</div>
          <div class="metric-desc">实际生成的 token 数量（可能受 max_tokens 限制）</div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { Clock, TrendCharts, Document, Warning, InfoFilled } from '@element-plus/icons-vue'
import { formatDuration } from '../format'
import type { BenchRow as Row } from '../api'

defineProps<{
  request: Row
}>()

// The detector stamps the originating request index into Details.req
// (point.go); surface it so a multi-concurrency point's finding is traceable.
function reqOf(a: Row['anomalies'][number]): number | null {
  const v = a.details?.req
  return typeof v === 'number' ? v : null
}

function formatLength(n: number): string {
  return n >= 1024 ? n / 1024 + 'k' : '' + n
}

function formatInt(n: number): string {
  return Math.round(n).toLocaleString('en-US')
}

function formatTps(v: number): string {
  if (v == null) return '—'
  return v >= 1000 ? formatInt(v) : v.toFixed(1)
}
</script>

<style scoped>
.request-detail {
  padding: 0;
}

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

.dgrid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 9px;
}

.dcell {
  border: 1px solid var(--line);
  border-radius: 9px;
  padding: 8px 11px;
  background: var(--inp-bg);
}

.dl {
  font-size: 9.5px;
  color: var(--faint);
  font-family: 'JetBrains Mono', monospace;
  letter-spacing: 0.08em;
  text-transform: uppercase;
  margin-bottom: 4px;
}

.dv {
  font-family: 'JetBrains Mono', monospace;
  font-size: 15px;
  font-weight: 700;
  color: var(--ink);
}

.preview-block {
  font-family: 'JetBrains Mono', monospace;
  font-size: 11px;
  line-height: 1.7;
  color: #9fb4d8;
  background: var(--stream-bg);
  border: 1px solid var(--line);
  border-radius: 9px;
  padding: 11px;
  max-height: 200px;
  overflow-y: auto;
  white-space: pre-wrap;
  word-break: break-all;
}

.err-block {
  font-size: 12px;
  color: var(--err);
  background: rgba(251, 113, 133, 0.08);
  border: 1px solid rgba(251, 113, 133, 0.3);
  border-radius: 9px;
  padding: 11px;
  line-height: 1.6;
  word-break: break-all;
}

/* Anomaly findings list: one bordered card per anomaly, severity-tinted
   (warning = amber, error = red) to match AnomalyTags' tag colors. */
.anomaly-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.anomaly-item {
  border-radius: 9px;
  padding: 9px 11px;
  line-height: 1.6;
}

.anomaly-item.is-warning {
  background: rgba(245, 158, 11, 0.08);
  border: 1px solid rgba(245, 158, 11, 0.3);
}

.anomaly-item.is-error {
  background: rgba(251, 113, 133, 0.08);
  border: 1px solid rgba(251, 113, 133, 0.3);
}

.ai-head {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 12px;
  margin-bottom: 3px;
}

.anomaly-item.is-warning .ai-head b {
  color: var(--amber);
}

.anomaly-item.is-error .ai-head b {
  color: var(--err);
}

.ai-req {
  font-family: 'JetBrains Mono', monospace;
  font-size: 10px;
  color: var(--faint);
}

.ai-msg {
  font-size: 11.5px;
  color: var(--dim);
}

.metric-explanation {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.metric-item {
  padding: 8px 0;
}

.metric-label {
  font-family: 'JetBrains Mono', monospace;
  font-size: 11px;
  font-weight: 700;
  margin-bottom: 4px;
}

.metric-desc {
  font-size: 11.5px;
  color: var(--dim);
  line-height: 1.5;
}
</style>
