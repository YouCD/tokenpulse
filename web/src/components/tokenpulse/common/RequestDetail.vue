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
            {{ formatTps(request.decTpsAdj || request.decTps) }} tok/s{{
              request.gapCorrected ? '*' : ''
            }}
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
         still a completed measurement. 请求 #N links to that request's wire
         body download when the run persisted forensic artifacts. -->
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
            <span class="ai-req" v-if="reqOf(a) != null">
              <a
                v-if="payloadUrl(reqOf(a)!)"
                :href="payloadUrl(reqOf(a)!)!"
                :download="payloadFileName(reqOf(a)!)"
                class="ar-link"
                >请求 #{{ reqOf(a) }}</a
              >
              <template v-else>请求 #{{ reqOf(a) }}</template>
            </span>
          </div>
          <div class="ai-msg">{{ a.message }}</div>
        </div>
      </div>
    </div>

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

    <div v-if="request.ok" class="drawer-section">
      <div class="drawer-title">
        <el-icon><Document /></el-icon>
        生成内容预览
      </div>

      <div class="preview-block">
        {{ previewText }}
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
            输入吞吐：处理输入 prompt 的速度（tokens/秒）；主值为净口径（扣网络 RTT 基线，扣减封顶
            TTFT 一半），RTT 基线未测得时回退毛口径
          </div>
        </div>
        <div class="metric-item">
          <div class="metric-label" style="color: var(--green)">Decode 速度</div>
          <div class="metric-desc">生成吞吐：生成输出 token 的速度（tokens/秒）</div>
        </div>
        <div class="metric-item">
          <div class="metric-label" style="color: var(--green)">Decode 净速</div>
          <div class="metric-desc">
            空窗校正口径：completion tokens ÷ 校正窗口（相邻内容块间隔 >1s
            的部分逐段封顶，剔除传输/调度停滞拖尾）；带 *
            表示已发生校正，与均速不同时两者并列展示以量化停滞影响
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
import { computed, ref, watch } from 'vue'
import {
  Clock,
  TrendCharts,
  Document,
  Warning,
  InfoFilled,
  Download,
  RefreshRight,
} from '@element-plus/icons-vue'
import { formatDuration } from '../format'
import type { BenchRow as Row, ApiRequestResult } from '../api'

const props = defineProps<{
  request: Row
  /** run_id owning the row: the artifact endpoints key on it. Empty when the
   *  opening view didn't carry one (then no links can be built). */
  runId: string
}>()

// The detector stamps the originating request index into Details.req
// (point.go); surface it so a multi-concurrency point's finding is traceable.
function reqOf(a: Row['anomalies'][number]): number | null {
  const v = a.details?.req
  return typeof v === 'number' ? v : null
}

// Requests whose forensic artifacts were persisted (payload and/or response).
const artifactReqs = computed<ApiRequestResult[]>(() =>
  (props.request.reqs || []).filter((r) => r.payload_sha256 || r.response_path),
)

function artifactQuery(reqI: number, kind: 'payload' | 'response', revision = 0): string {
  const q = new URLSearchParams({
    scenario: props.request.scenario,
    ctx: String(props.request.len),
    conc: String(props.request.conc),
    rep: String(props.request.rep),
    req_i: String(reqI),
  })
  if (revision > 0) q.set('revision', String(revision))
  return `/api/runs/${encodeURIComponent(props.runId)}/request-${kind}?${q.toString()}`
}

function reqById(reqI: number): ApiRequestResult | undefined {
  return (props.request.reqs || []).find((r) => r.req_i === reqI)
}

/** Download href for a request's wire body, or null when not persisted /
 *  no run id. Used by both the artifact section and the anomaly jump. */
function payloadUrl(reqI: number): string | null {
  if (!props.runId || !reqById(reqI)?.payload_sha256) return null
  return artifactQuery(reqI, 'payload')
}

function responseUrl(reqI: number): string | null {
  if (!props.runId || !reqById(reqI)?.response_path) return null
  return artifactQuery(reqI, 'response')
}

function payloadFileName(reqI: number, revision = 0): string {
  const r = props.request
  const rev = revision > 0 ? `_rev${revision}` : ''
  return `payload_${r.scenario}_${r.len}_c${r.conc}_rep${r.rep}_req${reqI}${rev}.json`
}

function responseFileName(reqI: number, revision = 0): string {
  const r = props.request
  const rev = revision > 0 ? `_rev${revision}` : ''
  return `response_${r.scenario}_${r.len}_c${r.conc}_rep${r.rep}_req${reqI}${rev}.json`
}

/** One archived reference of a superseded measurement (重测历史). */
interface RevisionPrevReq {
  req_i: number
  payload_sha256?: string
  response_path?: string
}

/** One point-revisions entry: values archived before re-measure N merged over. */
interface RevisionEntry {
  revision: number
  note: string
  at?: string
  prev?: { prev_reqs?: RevisionPrevReq[]; [key: string]: unknown }
}

const revisions = ref<RevisionEntry[]>([])

function revPrevReqs(rev: RevisionEntry): RevisionPrevReq[] {
  return rev.prev?.prev_reqs || []
}

// Re-measure history: a merged recheck replaces the point's request rows, so
// the live rows only reference the latest measurement; superseded
// measurements' artifact references are archived in point_revisions and
// served via revision=N. Fetch on open — points without revisions come back
// empty and the section stays hidden.
watch(
  () => [props.request, props.runId] as const,
  async ([req, runId]) => {
    revisions.value = []
    if (!req || !runId) return
    try {
      const q = new URLSearchParams({
        scenario: req.scenario,
        ctx: String(req.len),
        conc: String(req.conc),
        rep: String(req.rep),
      })
      const resp = await fetch(`/api/runs/${encodeURIComponent(runId)}/point-revisions?${q}`)
      if (!resp.ok) return
      const data = (await resp.json()) as { revisions?: RevisionEntry[] }
      if (props.request !== req || props.runId !== runId) return // stale fetch
      revisions.value = data.revisions || []
    } catch {
      /* best-effort: history is supplementary to the live measurement */
    }
  },
  { immediate: true },
)

// Preview fallback for runs measured before the preview column existed but
// whose response artifact is on disk: assemble the same quick-look text from
// the artifact's full content. Best-effort — a failed fetch or a missing
// artifact leaves the hint in place rather than erroring. Runs with the
// persisted preview (or the live SSE preview) never reach the fetch.
const artifactPreview = ref('')
watch(
  () => [props.request, props.runId] as const,
  async ([req, runId]) => {
    artifactPreview.value = ''
    if (!req || req.preview || !runId) return
    const r0 = (req.reqs || [])[0]
    if (!r0?.response_path) return
    try {
      const resp = await fetch(artifactQuery(r0.req_i, 'response'))
      if (!resp.ok) return
      const rec: { content?: string; reasoning_content?: string } = await resp.json()
      // The drawer may have moved to another row while fetching: drop stale
      // results instead of painting them over the new selection.
      if (props.request !== req || props.runId !== runId) return
      const text = rec.content || rec.reasoning_content || ''
      if (!text) return
      artifactPreview.value = text.length > 240 ? text.slice(0, 240) + '…' : text
    } catch {
      /* best-effort */
    }
  },
  { immediate: true },
)

const previewText = computed(() => {
  const p = props.request.preview || artifactPreview.value
  return p || '（无预览：该 run 未保存生成内容）'
})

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
  text-align: center;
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
