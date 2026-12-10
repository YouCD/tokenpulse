<template>
  <div class="bench-view">
    <div class="view-head">
      <div>
        <div class="view-title">推理<em>测速台</em></div>
        <div class="view-sub">发送不同上下文长度 · 记录 Prefill / TTFT / Decode 全链路时序</div>
      </div>
    </div>

    <div class="bench-grid">
      <!-- Left Column: Providers + Config -->
      <aside class="side-col">
        <!-- Providers Panel -->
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

        <!-- Config Panel -->
        <el-card class="panel config-panel" shadow="never">
          <template #header>
            <div class="p-head">
              <el-icon><Operation /></el-icon>
              <div>
                <div class="p-kicker">Test Config</div>
                <div class="p-title">测试配置</div>
              </div>
            </div>
          </template>

          <el-form :model="props.selection" label-position="top" size="small">
            <el-form-item label="服务商 Provider" class="inline-item">
              <el-select
                v-model="props.selection.providerId"
                placeholder="请选择服务商"
                @change="handleProviderChange"
                style="width: 100%"
              >
                <el-option
                  v-for="provider in props.providers"
                  :key="provider.id"
                  :label="provider.name + (provider.kind === 'sim' ? '（模拟）' : '')"
                  :value="provider.id"
                />
              </el-select>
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

              <div v-if="!currentProviderModels.length" class="hint">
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
                <div class="flexrow">
                  <span>测试场景</span>
                  <el-checkbox
                    class="select-all"
                    size="small"
                    :model-value="allScenariosSelected"
                    :indeterminate="someScenariosSelected"
                    @change="toggleAllScenarios"
                  >
                    全选
                  </el-checkbox>
                </div>
              </template>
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

            <div class="row2">
              <el-form-item label="重复次数 / 长度" class="inline-item">
                <el-input-number v-model="props.selection.repeats" :min="1" :max="5" size="small" />
              </el-form-item>
            </div>

            <el-form-item>
              <template #label>
                <div class="flexrow" style="margin-bottom: 8px">
                  <label class="lbl" style="margin: 0">输出上限 max_tokens</label>
                  <span class="spacer"></span>
                  <span class="rangeval">{{ formatInt(props.selection.maxTokens) }} tok</span>
                </div>
              </template>
              <el-radio-group v-model="props.selection.maxTokens" class="max-tokens-radio">
                <el-radio-button :value="256">256</el-radio-button>
                <el-radio-button :value="512">512</el-radio-button>
                <el-radio-button :value="1024">1024</el-radio-button>
              </el-radio-group>
            </el-form-item>
          </el-form>

          <div class="cfg-est">
            {{ props.selection.scenarios.length }} 个场景 ×
            {{ props.selection.lengths.length }} 个长度 × {{ props.selection.repeats }} 轮 =
            {{ totalRequests }} 次请求 · 流式 SSE
          </div>

          <el-button
            v-if="live.active"
            class="btn-stop btn-big"
            type="danger"
            @click="$emit('stop-test')"
          >
            <el-icon><CircleClose /></el-icon>
            停止测速
          </el-button>
          <el-button v-else class="btn-pri btn-big" type="primary" @click="$emit('start-test')">
            <el-icon><Lightning /></el-icon>
            开始测速
          </el-button>
        </el-card>
      </aside>

      <!-- Right Column: Monitor + Live Panel -->
      <div class="main-col">
        <!-- Monitor Panel -->
        <el-card class="panel monitor-panel" shadow="never">
          <template #header>
            <div class="p-head">
              <el-icon><TrendCharts /></el-icon>
              <div>
                <div class="p-kicker">Live Telemetry</div>
                <div class="p-title">实时遥测</div>
              </div>
              <el-tag
                v-if="live.active"
                :type="live.run?.providerKind === 'sim' ? 'info' : 'success'"
                size="small"
              >
                {{
                  live.run?.providerKind === 'sim'
                    ? '模拟引擎 · 3× 加速回放'
                    : '实测 · OpenAI 兼容流式'
                }}
              </el-tag>
              <el-tag
                v-else-if="currentProvider"
                :type="currentProvider.kind === 'sim' ? 'info' : 'success'"
                size="small"
              >
                {{ currentProvider.kind === 'sim' ? '模拟引擎就绪' : currentProvider.name }}
              </el-tag>
              <span class="spacer"></span>
              <el-tag :type="phaseType" size="small">{{ phaseText }}</el-tag>
            </div>
          </template>

          <!-- Telemetry Tiles -->
          <div class="tiles">
            <div class="tile" style="--c: var(--amber)">
              <div class="tile-l">
                <span class="dot" style="background: var(--amber); color: var(--amber)"></span>
                TTFT
              </div>
              <div class="tile-v">
                <TileNumber
                  :value="ttftMs ? ttftDisplay : null"
                  :decimals="ttftDecimals"
                  separator=""
                  :reset-key="ttftUnit"
                />
                <span class="unit">{{ ttftUnit }}</span>
              </div>
              <div class="tile-s">首 token 延迟</div>
            </div>

            <div class="tile" style="--c: var(--magenta)">
              <div class="tile-l">
                <span class="dot" style="background: var(--magenta); color: var(--magenta)"></span>
                Prefill 速度
              </div>
              <div class="tile-v">
                <TileNumber
                  :value="lastRow?.pfillTps || null"
                  :decimals="(lastRow?.pfillTps || 0) >= 1000 ? 0 : 1"
                  separator=","
                />
                <span class="unit">tok/s</span>
              </div>
              <div class="tile-s">输入吞吐</div>
            </div>

            <div class="tile" style="--c: var(--green)">
              <div class="tile-l">
                <span class="dot" style="background: var(--green); color: var(--green)"></span>
                Decode 速度
              </div>
              <div class="tile-v">
                <TileNumber
                  :value="live.speed || null"
                  :decimals="live.speed >= 1000 ? 0 : 1"
                  separator=","
                />
                <span class="unit">tok/s</span>
              </div>
              <div class="tile-s">生成吞吐</div>
            </div>

            <div class="tile" style="--c: var(--cyan)">
              <div class="tile-l">
                <span class="dot" style="background: var(--cyan); color: var(--cyan)"></span>
                输出 Tokens
              </div>
              <div class="tile-v">
                <TileNumber :value="live.tokens ?? 0" :decimals="0" separator="," />
                <span class="unit">tok</span>
              </div>
              <div class="tile-s">累计生成</div>
            </div>
          </div>

          <!-- Live Canvas -->
          <div class="canvas-wrap">
            <canvas ref="liveCanvas" style="display: block; width: 100%; height: 190px"></canvas>
          </div>

          <!-- Stream Panel -->
          <div class="stream" :class="{ live: live.active }">
            <div class="stream-head">
              <span class="stream-led"></span>
              OUTPUT STREAM · 生成预览
              <span class="spacer"></span>
              <span>{{ props.selection.modelId }}</span>
            </div>
            <div class="stream-body" ref="streamBody">
              <template v-if="previewText">{{ previewText }}</template>
              <div v-else-if="!live.active" class="stream-idle">
                等待任务 — 配置左侧参数后点击「开始测速」。<br />
                内置模拟引擎可离线体验完整流程；接入真实 OpenAI 兼容接口即可获得实测数据。
              </div>
            </div>
            <div v-if="live.active && !live.ttft && live.cur" style="padding: 0 13px 8px">
              <span class="stream-status">
                ▍ PREFILL · 正在处理 {{ formatInt(live.cur.len) }} 输入 tokens…
              </span>
            </div>
          </div>

          <!-- Progress Bar -->
          <div class="prog-row">
            <el-progress
              :percentage="progressPct"
              :show-text="false"
              class="prog-track"
            />
            <span class="prog-text">
              请求 {{ live.run?.rows.length || 0 }} / {{ totalExpected }}
              · 第 {{ curRound }}/{{ live.run?.config.repeats || 1 }} 轮
            </span>
          </div>

          <!-- Progress Chips: one row per scenario — the label leads
               (写作：4k 8k …), the chips carry only the tier + speed. -->
          <div class="prog-chips">
            <div v-for="group in chipGroups" :key="group.key" class="chip-group">
              <span v-if="group.label" class="chip-group-label mono">{{ group.label }}：</span>
              <el-tag
                v-for="cell in group.cells"
                :key="cell.scenario + ':' + cell.len"
                size="small"
                :type="getChipType(cell.scenario, cell.len)"
              >
                {{ cell.label
                }}{{ getChipAvg(cell.scenario, cell.len) ? ` · ${formatTps(getChipAvg(cell.scenario, cell.len)!.decTps)}t/s` : '' }}
              </el-tag>
            </div>
          </div>
        </el-card>

        <!-- Live Panel -->
        <el-card class="panel live-panel" shadow="never">
          <template #header>
            <div class="p-head">
              <el-icon><List /></el-icon>
              <div>
                <div class="p-kicker">Records</div>
                <div class="p-title">测试记录</div>
              </div>
              <el-tag :type="live.active ? 'success' : 'info'" size="small">
                {{ live.active ? '进行中' : '上次结果' }}
              </el-tag>
              <span
                class="dim"
                style="
                  font-size: 11.5px;
                  overflow: hidden;
                  text-overflow: ellipsis;
                  white-space: nowrap;
                  max-width: 280px;
                "
                :title="recordsRun?.name"
              >
                {{ recordsRun?.name || '测试运行' }}
              </span>
              <span class="spacer"></span>
              <!-- Same branch as the live badge above: the label used to be a
                   hardcoded 实测, so a sim-engine run was tagged as measured.
                   Also drops the `:type="'success'"` literal binding. -->
              <el-tag :type="recordsRun?.providerKind === 'sim' ? 'info' : 'success'" size="small">
                {{ recordsRun?.providerKind === 'sim' ? '模拟引擎' : '实测' }}
              </el-tag>
            </div>
          </template>

          <!-- One table per scenario: a multi-scenario run used to merge both
               scenarios into one table with a 场景 column, which interleaved
               写作/开发 rows and mixed their averages in the footer. Each
               scenario now gets its own titled table. -->
          <div
            v-for="table in recordTables"
            :key="table.scenario || 'single'"
            class="record-table-group"
          >
            <div
              v-if="table.label"
              class="record-table-label mono"
            >
              {{ table.label }}
            </div>
            <el-table
              :data="table.rows"
              stripe
              size="small"
              show-summary
              :summary-method="() => summarizeRows(table.rows)"
              class="live-table"
              @row-click="handleRowClick"
            >
              <el-table-column prop="len" label="上下文" min-width="50" align="center">
                <template #default="{ row }">
                  <span class="mono">{{ formatLength(row.len) }}</span>
                </template>
              </el-table-column>
              <el-table-column prop="rep" label="轮次" min-width="40" align="center" />
              <el-table-column label="TTFT" min-width="70" align="center">
                <template #header>
                  <span class="th-dot" style="background: var(--amber)"></span>TTFT
                </template>
                <template #default="{ row }">
                  <span v-if="row.ok" style="color: var(--amber)">{{
                    formatDuration(row.ttft)
                  }}</span>
                  <span v-else class="faint">—</span>
                </template>
              </el-table-column>
              <el-table-column label="Prefill(tok/s)" min-width="140" align="center">
                <template #header>
                  <span class="th-dot" style="background: var(--magenta)"></span>Prefill(tok/s)
                </template>
                <template #default="{ row }">
                  <span v-if="row.ok" style="color: var(--magenta)">{{
                    formatTps(row.pfillTps)
                  }}</span>
                  <span v-else class="faint">—</span>
                </template>
              </el-table-column>
              <el-table-column label="Decode" min-width="60" align="center">
                <template #default="{ row }">
                  <span v-if="row.ok">{{ formatDuration(row.dec) }}</span>
                  <span v-else class="faint">—</span>
                </template>
              </el-table-column>
              <el-table-column label="Decode(tok/s)" min-width="140" align="center">
                <template #header>
                  <span class="th-dot" style="background: var(--green)"></span>Decode(tok/s)
                </template>
                <template #default="{ row }">
                  <span v-if="row.ok" style="color: var(--green)">{{ formatTps(row.decTps) }}</span>
                  <span v-else class="faint">—</span>
                </template>
              </el-table-column>
              <el-table-column label="输出tok" min-width="80" align="center">
                <template #header>
                  <span class="th-dot" style="background: var(--cyan)"></span>输出tok
                </template>
                <template #default="{ row }">
                  <span v-if="row.ok" style="color: var(--cyan)">{{ formatInt(row.out) }}</span>
                  <span v-else class="faint">—</span>
                </template>
              </el-table-column>
              <el-table-column label="总耗时" min-width="100" align="center">
                <template #default="{ row }">
                  <span v-if="row.ok">{{ formatDuration(row.total) }}</span>
                  <span v-else class="faint">—</span>
                </template>
              </el-table-column>
              <el-table-column label="状态" min-width="60" align="center">
                <template #default="{ row }">
                  <span class="st-dot" :class="row.ok ? 'st-ok' : 'st-err'"></span>
                </template>
              </el-table-column>
            </el-table>
          </div>

          <div v-if="!recordsRun" class="empty">
            <el-icon size="24"><List /></el-icon>
            暂无测试记录 — 点击「开始测速」生成第一组数据
          </div>
        </el-card>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, computed, onMounted, onUnmounted, nextTick, watch } from 'vue'
import { cssVar } from '../../theme'
import {
  Setting,
  Plus,
  Edit,
  Delete,
  Refresh,
  Lightning,
  InfoFilled,
  Warning,
  CircleClose,
  Operation,
  TrendCharts,
  List,
  Check,
  Search,
} from '@element-plus/icons-vue'
import TileNumber from './TileNumber.vue'
import { formatDuration, CONTEXT_LENGTHS, SCENARIOS, scenarioShort } from './format'
import type { Run, Selection } from './store'
import type { BenchRow as Row } from './api'

const modelQuery = reactive<Record<string, string>>({})
function filteredModels(provider: { id: string; models: string[] }): string[] {
  const q = (modelQuery[provider.id] || '').trim().toLowerCase()
  if (!q) return provider.models
  return provider.models.filter((m) => m.toLowerCase().includes(q))
}

interface Provider {
  id: string
  name: string
  kind: 'sim' | 'openai'
  baseUrl: string
  apiKey: string
  models: string[]
  status: 'ready' | 'loading' | 'error' | 'idle'
  err: string
  loadedAt: number
}

interface UIState {
  view: string
  resultRunId: string | null
  compareIds: string[]
  metric: string
  lengthTab: string
  search: string
  sort: string
  bulk: string[]
  presets: Array<{ id: string; name: string; ids: string[]; metric: string }>
}

const props = defineProps<{
  providers: Provider[]
  selection: Selection
  live: any
  runs: Run[]
  ui: any
}>()

const emit = defineEmits<{
  'start-test': []
  'stop-test': []
  'update-sel': [Partial<Selection>]
  'add-provider': []
  'edit-provider': [string]
  'del-provider': [string]
  'load-models': [string]
  'pick-model': [string, string]
  'update-ui': [Partial<UIState>]
  'toggle-compare': [string]
  'export-run': [string]
}>()

const liveCanvas = ref<HTMLCanvasElement>()
const streamBody = ref<HTMLElement>()

// The stream panel is a tail: keep it pinned to the bottom as tokens arrive,
// otherwise new output lands below the fold and nothing appears to move.
const previewText = computed<string>(
  () => props.live.preview || props.live.run?.rows.at(-1)?.preview || '',
)

watch(previewText, () => {
  nextTick(() => {
    const el = streamBody.value
    if (el) el.scrollTop = el.scrollHeight
  })
})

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

const lastRow = computed(() => props.live.run?.rows.at(-1) ?? null)

// The 测试记录 panel is labelled 上次结果, so it must show the most recent
// persisted run — but it used to read only `live.run`, which is the in-browser
// SSE object and is null after a reload. Result: a finished run with points in
// the database still rendered "暂无测试记录" while the header (which reads
// runs[0]) showed its name. Fall back to runs[0]; it arrives newest-first.
//
// … once a run is active (or has just started), the live run owns the panel:
// falling back to props.runs[0] would keep showing the previous run's rows
// while the new one spins up, and after startTest clears live.run they would
// resurface it entirely. Only idle pages fall back to history.
const recordsRun = computed<any>(() =>
  props.live.run || (props.live.active ? null : props.runs[0]) || null,
)

// Current repetition round for the progress text (matrix order is
// ctx-outer / rep-inner, so round = floor(done / lengths) + 1, capped).
const curRound = computed(() => {
  const repeats = props.live.run?.config.repeats || 1
  const perRound = props.live.run?.config.lengths?.length || 1
  const done = props.live.run?.rows.length || 0
  return Math.min(repeats, Math.floor(done / perRound) + 1)
})

// TTFT tile: show ms below 1s, s above. Crossing the unit boundary snaps
// (resetKey) instead of animating across incompatible scales.
const ttftMs = computed(() => props.live.ttft || 0)
const ttftUnit = computed(() => (ttftMs.value >= 1000 ? 's' : 'ms'))
const ttftDisplay = computed(() => (ttftUnit.value === 's' ? ttftMs.value / 1000 : ttftMs.value))
const ttftDecimals = computed(() => {
  if (ttftMs.value >= 1000) return 2
  return ttftMs.value >= 100 ? 0 : 1
})

const currentProviderModels = computed(() => currentProvider.value?.models || [])

const phaseText = computed(() => {
  if (!props.live.active) return 'IDLE'
  if (props.live.ttft) return 'DECODE'
  if (props.live.cur) return 'PREFILL'
  return '准备'
})

const phaseType = computed(() => {
  if (!props.live.active) return 'info'
  if (props.live.ttft) return 'success'
  if (props.live.cur) return 'warning'
  return 'info'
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

function handleProviderChange(providerId: string) {
  const provider = props.providers.find((p) => p.id === providerId)
  if (provider && provider.models.length) {
    emit('update-sel', { modelId: provider.models[0] })
  } else {
    emit('update-sel', { modelId: '' })
  }
}

// Progress chips are grouped per scenario: the label (写作：/ 开发：) leads a
// row of that scenario's tier chips (4k · 173.7t/s …). Single-scenario runs
// get one unlabelled row. Grouping per scenario keeps a run's tiers readable
// instead of the old interleaved "写作 · 4k"/"开发 · 4k" pairs.
interface ChipCell {
  scenario: string
  len: number
  label: string
}
interface ChipGroup {
  key: string
  label: string
  cells: ChipCell[]
}
const chipGroups = computed<ChipGroup[]>(() => {
  const lengths = (liveRunConfig.value?.lengths || []) as number[]
  const scens = (liveRunConfig.value?.scenarios || []) as string[]
  const multi = scens.length > 1
  if (!multi) {
    return [
      {
        key: 'single',
        label: '',
        cells: lengths.map((len) => ({ scenario: '', len, label: formatLength(len) })),
      },
    ]
  }
  return scens.map((sc) => ({
    key: sc,
    label: scenarioShort(sc),
    cells: lengths.map((len) => ({ scenario: sc, len, label: formatLength(len) })),
  }))
})

// The run's expected request count and completion percentage, both scaled by
// the scenario count: the matrix runner emits one point per
// (scenario, context, repeat), so counting only lengths understates the total.
const liveRunConfig = computed(() => (props.live.run as any)?.config)
const totalExpected = computed(() => {
  const cfg = liveRunConfig.value
  if (!cfg?.lengths) return 0
  return cfg.lengths.length * (cfg.scenarios?.length || 1) * (cfg.repeats || 1)
})
const progressPct = computed(() =>
  totalExpected.value && props.live.run?.rows?.length
    ? Math.min(100, (props.live.run.rows.length / totalExpected.value) * 100)
    : 0,
)

function getChipType(scenario: string, len: number): 'primary' | 'success' | 'danger' | 'info' {
  const rows =
    props.live.run?.rows.filter(
      (r: Row) => r.len === len && (!scenario || r.scenario === scenario),
    ) || []
  if (!rows.length) return 'info'

  const expected = props.live.run?.config.repeats || 1
  // Only treat the current context as in-flight while the run is active;
  // live.cur stays set after completion and would otherwise keep the last
  // chip cyan forever.
  if (props.live.active && props.live.cur?.len === len) return 'primary'
  if (rows.length >= expected) {
    return rows.some((r: Row) => !r.ok) ? 'danger' : 'success'
  }
  return 'primary'
}

function getChipAvg(scenario: string, len: number): Row | null {
  const rows = ((props.live.run?.rows || []) as Row[]).filter(
    (r) => r.len === len && r.ok && (!scenario || r.scenario === scenario),
  )
  if (!rows.length) return null

  const avg = rows.reduce(
    (acc, r) => ({
      decTps: acc.decTps + r.decTps / rows.length,
      ttft: acc.ttft + r.ttft / rows.length,
      pfillTps: acc.pfillTps + r.pfillTps / rows.length,
    }),
    { decTps: 0, ttft: 0, pfillTps: 0 },
  )

  return avg as any
}

// Summary footer row (平均值): per-column averages over successful rows.
/** Distinct scenarios present in the current run. A run spans several when the
 *  user ticked more than one box; the backend emits one point per
 *  (model, scenario, ctx, conc, rep), so len+rep alone no longer identify a row. */
const recordsScenarios = computed(() => {
  const rows = (recordsRun.value?.rows || []) as Row[]
  return [...new Set(rows.map((r) => r.scenario))].filter(Boolean).sort()
})

// One table per scenario. A single-scenario run yields one entry with an empty
// scenario (no table label); a multi-scenario run splits its rows so each
// table — and its 平均值 footer — covers exactly one scenario.
const recordTables = computed(() => {
  if (!recordsRun.value) return []
  const rows = (recordsRun.value?.rows || []) as Row[]

  // Prefer the run's configured scenario list over the rows' observed ones:
  // mid-run the first point belongs to one scenario only, and deriving from
  // rows would render a single unlabelled table that flips shape as points
  // land. The config is complete from the start, so each scenario gets its
  // titled table (possibly empty until its points arrive).
  const scens = (liveRunConfig.value?.scenarios || []) as string[]
  const list = scens.length > 1 ? scens : recordsScenarios.value

  if (list.length <= 1) {
    // Single scenario: no label — the run already names it in the panel title.
    return [{ scenario: '', label: '', rows }]
  }
  // Only tables that actually hold rows render: mid-run the next scenario's
  // table would otherwise sit there as a bare 暂无数据 skeleton until its
  // first point arrives.
  return list
    .map((sc) => ({
      scenario: sc,
      label: scenarioShort(sc),
      rows: rows.filter((r) => r.scenario === sc),
    }))
    .filter((t) => t.rows.length)
})

function summarizeRows(rows: Row[]): string[] {
  const okRows = rows.filter((r) => r.ok)
  const n = okRows.length
  const avg = (pick: (r: Row) => number) => (n ? okRows.reduce((s, r) => s + pick(r), 0) / n : 0)
  const dash = '—'
  return [
    '平均值',
    '',
    n ? formatDuration(avg((r) => r.ttft)) : dash,
    n ? formatTps(avg((r) => r.pfillTps)) : dash,
    n ? formatDuration(avg((r) => r.dec)) : dash,
    n ? formatTps(avg((r) => r.decTps)) : dash,
    n ? formatInt(avg((r) => r.out)) : dash,
    n ? formatDuration(avg((r) => r.total)) : dash,
    `${n}/${rows.length}`,
  ]
}

function handleRowClick(row: Row) {
  // Emit event to show drawer with request details
  console.log('Row clicked:', row)
}

// Continuous render loop: the chart carries time-based animations (pulsing
// head dot, prefill pulse, idle water waves), so redraw every frame.
// Frames are skipped while the bench view is hidden (v-show) so we don't
// burn CPU in the background.
let rafId = 0
function renderLoop() {
  const cv = liveCanvas.value
  if (cv && cv.offsetParent !== null) drawLiveCanvas()
  rafId = requestAnimationFrame(renderLoop)
}
onMounted(() => {
  nextTick(() => {
    drawLiveCanvas()
    rafId = requestAnimationFrame(renderLoop)
  })
})
onUnmounted(() => cancelAnimationFrame(rafId))

function drawLiveCanvas() {
  if (!liveCanvas.value) return

  const canvas = liveCanvas.value
  const ctx = canvas.getContext('2d')
  if (!ctx) return

  const w = canvas.clientWidth
  const h = canvas.clientHeight

  canvas.width = w * 2
  canvas.height = h * 2
  ctx.scale(2, 2)

  ctx.font = '10px JetBrains Mono, monospace'
  ctx.fillStyle = cssVar('--faint', '#6b7fa3')

  if (!props.live.active || !props.live.cur) {
    const hasData = props.live.points.length > 0 || props.live.ttft > 0
    if (!hasData) {
      ctx.fillText('● STANDBY — 等待测速任务', 12, 18)
      ctx.textAlign = 'right'
      ctx.fillText('TOKEN STREAM MONITOR', w - 12, 18)
      ctx.textAlign = 'left'
      drawIdleWaves(ctx, w, h)
      return
    }
  }

  // Draw telemetry when active (or when finished data is still on screen)
  const cur = props.live.cur || { len: 0, rep: 0, estPf: 0, estTotal: 0, wallT0: props.live.wallT0 }
  const pts = props.live.points
  const maxTok = props.live.run?.config?.maxTokens || 1024

  const elapsed = Math.max(Date.now() - (cur.wallT0 || props.live.wallT0), 0)
  const tNow = pts.length ? pts[pts.length - 1].t : Math.max(elapsed, props.live.ttft)
  const xMax = Math.max(tNow * 1.12, cur.estTotal || 0, 1200)

  const M = { l: 44, r: 14, t: 26, b: 22 }
  const X = (t: number) => M.l + (t / xMax) * (w - M.l - M.r)
  const Y = (n: number) => h - M.b - (n / maxTok) * (h - M.t - M.b)

  ctx.fillStyle = cssVar('--faint', '#6b7fa3')
  for (let i = 0; i <= 3; i++) {
    const n = (maxTok * i) / 3
    const y = Y(n)
    ctx.strokeStyle = 'rgba(60,90,150,.22)'
    ctx.beginPath()
    ctx.moveTo(M.l, y)
    ctx.lineTo(w - M.r, y)
    ctx.stroke()
    ctx.textAlign = 'right'
    ctx.fillText(formatInt(n), M.l - 6, y + 3)
  }

  ctx.textAlign = 'center'
  for (let i = 0; i <= 4; i++) {
    const t = (xMax * i) / 4
    ctx.fillText((t / 1000).toFixed(1) + 's', X(t), h - 7)
  }

  ctx.textAlign = 'left'

  // Draw PREFILL region
  const pfEnd = props.live.ttft || tNow
  ctx.fillStyle = props.live.ttft
    ? 'rgba(232,121,249,.1)'
    : `rgba(232,121,249,${0.08 + 0.05 * Math.sin(performance.now() * 0.008)})`
  ctx.fillRect(M.l, M.t, Math.max(X(pfEnd) - M.l, 0), h - M.t - M.b)
  if (X(pfEnd) - M.l > 64) {
    ctx.fillStyle = 'rgba(232,121,249,.8)'
    ctx.fillText('PREFILL', M.l + 8, M.t + 13)
  }

  // Draw TTFT line
  if (props.live.ttft) {
    const x = X(props.live.ttft)
    ctx.setLineDash([4, 4])
    ctx.strokeStyle = 'rgba(251,191,36,.75)'
    ctx.beginPath()
    ctx.moveTo(x, M.t)
    ctx.lineTo(x, h - M.b)
    ctx.stroke()
    ctx.setLineDash([])
    ctx.fillStyle = '#fbbf24'
    ctx.fillText(`TTFT ${formatDuration(props.live.ttft)}`, Math.min(x + 6, w - 110), M.t + 13)
  }

  // Draw token stream
  if (pts.length) {
    ctx.beginPath()
    ctx.moveTo(X(0), Y(0))
    let pn = 0
    for (const p of pts) {
      const x = X(p.t)
      const y = Y(p.n)
      ctx.lineTo(x, Y(pn))
      ctx.lineTo(x, y)
      pn = p.n
    }
    ctx.shadowColor = 'rgba(34,211,238,.8)'
    ctx.shadowBlur = 9
    ctx.strokeStyle = '#22d3ee'
    ctx.lineWidth = 2
    ctx.stroke()
    ctx.shadowBlur = 0

    const lp = pts[pts.length - 1]
    const lx = X(lp.t)
    const ly = Y(lp.n)
    // Head-dot pulse only while the run is active; static dot once finished.
    const pulse = props.live.active ? Math.sin(performance.now() * 0.012) : 0
    ctx.fillStyle = '#fff'
    ctx.beginPath()
    ctx.arc(lx, ly, 2.6 + pulse * 1.1, 0, 7)
    ctx.fill()
    ctx.strokeStyle = '#22d3ee'
    ctx.lineWidth = 1.4
    ctx.beginPath()
    ctx.arc(lx, ly, 5.5 + pulse * 1.6, 0, 7)
    ctx.stroke()
  }

  ctx.fillStyle = '#22d3ee'
  ctx.fillText(
    `● 累计输出 ${formatInt(props.live.tokens || (pts.length ? pts[pts.length - 1].n : 0))} tok`,
    M.l + 8,
    h - 7,
  )
  ctx.textAlign = 'right'
  ctx.fillStyle = cssVar('--faint', '#6b7fa3')
  ctx.fillText(
    `${formatLength(cur.len)} ctx · 第${cur.rep}轮 · ${props.live.run?.providerKind === 'sim' ? 'SIM ×3' : 'LIVE'}`,
    w - M.r,
    18,
  )
  ctx.textAlign = 'left'
}

// Idle placeholder: two drifting sine "water waves" (cyan→magenta gradient)
// with a glowing marker dot riding the front wave — the TOKEN STREAM MONITOR
// standby look.
function drawIdleWaves(ctx: CanvasRenderingContext2D, w: number, h: number) {
  const t = performance.now() * 0.001
  const mid = h * 0.62

  const gradFront = ctx.createLinearGradient(0, 0, w, 0)
  gradFront.addColorStop(0, 'rgba(34,211,238,.9)')
  gradFront.addColorStop(0.55, 'rgba(59,130,246,.45)')
  gradFront.addColorStop(1, 'rgba(59,130,246,.12)')
  const gradBack = ctx.createLinearGradient(0, 0, w, 0)
  gradBack.addColorStop(0, 'rgba(59,130,246,.12)')
  gradBack.addColorStop(0.6, 'rgba(99,102,241,.4)')
  gradBack.addColorStop(1, 'rgba(217,70,239,.85)')

  const waveY = (
    x: number,
    amp: number,
    k1: number,
    k2: number,
    s1: number,
    s2: number,
    off: number,
  ) => mid + off + Math.sin(x * k1 + t * s1) * amp * Math.sin(x * k2 + t * s2)

  // back wave (magenta on the right)
  ctx.beginPath()
  for (let x = 0; x <= w; x += 4) {
    const y = waveY(x, 14, 0.011, 0.002, -0.9, 0.35, 4)
    x === 0 ? ctx.moveTo(x, y) : ctx.lineTo(x, y)
  }
  ctx.strokeStyle = gradBack
  ctx.lineWidth = 1.2
  ctx.stroke()

  // front wave (cyan, with glow)
  ctx.beginPath()
  for (let x = 0; x <= w; x += 4) {
    const y = waveY(x, 20, 0.009, 0.0016, 1.1, 0.5, -6)
    x === 0 ? ctx.moveTo(x, y) : ctx.lineTo(x, y)
  }
  ctx.strokeStyle = gradFront
  ctx.lineWidth = 1.6
  ctx.shadowColor = 'rgba(34,211,238,.5)'
  ctx.shadowBlur = 6
  ctx.stroke()
  ctx.shadowBlur = 0

  // glowing marker dot sweeping left→right, wrapping around every ~7s
  const dx = ((t / 7) % 1) * w
  const dy = waveY(dx, 20, 0.009, 0.0016, 1.1, 0.5, -6)
  ctx.fillStyle = '#22d3ee'
  ctx.shadowColor = 'rgba(34,211,238,.9)'
  ctx.shadowBlur = 8
  ctx.beginPath()
  ctx.arc(dx, dy, 2.6, 0, 7)
  ctx.fill()
  ctx.shadowBlur = 0
}
</script>

<style scoped>

/* ===== 上下文长度 label row ("全选" inside the label) =====
   :deep() is required because Element Plus internals live outside this
   component's scope (same pattern as App.vue). */

/* 服务商 Provider / 模型 Model / 上下文长度 rows: wider vertical
   rhythm between form items (EP default is 18px) */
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
  /* fixed label column so the Provider / Model controls start at the
     same x position */
  width: 100px;
}

.inline-item :deep(.el-form-item__content) {
  flex: 1;
  margin-left: 0;
}

/* conditional hint (e.g. 尚未加载模型列表) wraps to its own line */
.inline-item .hint {
  flex-basis: 100%;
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
.scen-item.el-form-item {
  display: flex;
  align-items: center;
  gap: 10px;
}

.scen-item :deep(.el-form-item__label) {
  margin-bottom: 0;
  flex: none;
  /* .inline-item pins the label to a 100px column so the Provider / Model
     controls align; here the label is the only thing on its row. */
  width: auto;
  white-space: nowrap;
  line-height: 1;
}

.scen-item :deep(.el-form-item__content) {
  flex: 1;
  margin-left: 0;
}
</style>
