<template>
  <div class="results-view">
    <div class="view-head">
      <div>
        <div class="view-title">结果<em>分析</em></div>
        <div class="view-sub">多上下文长度 · 完整指标 · 可视化图表 · 导出报告</div>
      </div>
    </div>

    <div class="results-grid">
      <!-- Left Column: Runs List -->
      <aside class="side-col">
        <el-card class="panel runs-panel" shadow="never">
          <template #header>
            <div class="p-head">
              <el-icon><List /></el-icon>
              <div>
                <div class="p-kicker">Data Groups</div>
                <div class="p-title">数据组</div>
              </div>
            </div>
          </template>

          <!-- Search and Filter -->
          <div class="runs-toolbar">
            <div class="tb-row">
              <el-input
                v-model="props.ui.search"
                placeholder="搜索数据组 / 模型 / 备注…"
                clearable
                size="small"
                class="search-input"
              >
                <template #prefix>
                  <el-icon><Search /></el-icon>
                </template>
              </el-input>
              <el-select
                v-model="props.ui.sort"
                size="small"
                class="tb-sort"
                placeholder="排序方式"
              >
                <el-option label="自定义排序" value="custom" />
                <el-option label="最新优先" value="newest" />
                <el-option label="Decode 最高" value="dec" />
                <el-option label="TTFT 最低" value="ttft" />
              </el-select>
            </div>
            <div class="tb-row">
              <el-select
                v-model="props.ui.groupBy"
                size="small"
                class="tb-group"
                placeholder="选择数据组"
              >
                <el-option label="未分组" value="none" />
                <el-option label="全部数据组" value="all" />
                <el-option v-for="g in store.groups" :key="g.id" :label="g.name" :value="g.id" />
              </el-select>
              <el-button size="small" class="group-mgr-btn" @click="showGroupMgr = true">
                <el-icon><Folder /></el-icon>
                管理分组
              </el-button>
            </div>
          </div>

          <!-- Bulk Action Bar -->
          <div v-if="props.ui.bulk.length > 0" class="bulkbar">
            <b class="mono" style="color: var(--cyan)">{{ props.ui.bulk.length }}</b> 组已选
            <el-button size="small" @click="bulkCompare">
              <el-icon><Switch /></el-icon>
              加入对比
            </el-button>
            <el-dropdown trigger="click" @command="assignToGroup">
              <el-button size="small">
                <el-icon><Plus /></el-icon>
                加入分组
              </el-button>
              <template #dropdown>
                <el-dropdown-menu>
                  <el-dropdown-item v-for="g in store.groups" :key="g.id" :command="g.id">
                    {{ g.name }}
                  </el-dropdown-item>
                  <el-dropdown-item v-if="!store.groups.length" disabled>
                    暂无分组
                  </el-dropdown-item>
                  <el-dropdown-item command="__new" divided> 新建分组… </el-dropdown-item>
                </el-dropdown-menu>
              </template>
            </el-dropdown>
            <el-button size="small" type="danger" @click="bulkDelete">
              <el-icon><Delete /></el-icon>
              删除
            </el-button>
            <span class="spacer"></span>
            <el-button size="small" @click="clearBulk">取消</el-button>
          </div>

          <!-- Runs List -->
          <div class="runs-list">
            <el-checkbox
              v-model="selectAll"
              :indeterminate="isIndeterminate"
              @change="handleSelectAll"
              class="select-all"
            >
              全选
            </el-checkbox>

            <div
              v-for="run in visibleRuns"
              :key="run.id"
              class="runcard"
              :class="{ on: props.ui.resultRunId === run.id }"
              :style="{ '--rc': run.color }"
              @click="selectRun(run.id)"
            >
              <el-row class="rc-row" align="middle" :gutter="8">
                <el-col :span="2" class="rc-left-col">
                  <el-checkbox v-model="runBulkSelection[run.id]" @click.stop class="cbx" />
                </el-col>
                <el-col :span="22" class="rc-right-col">
                  <!-- Row 1: name + delete -->
                  <el-row class="rc2-top" justify="space-between" align="middle">
                    <el-col :span="20" class="rc-name-col">
                      <span class="rc2-name" :title="run.name">{{ run.name }}</span>
                      <el-icon
                        v-if="run.note"
                        class="rc-noteic"
                        style="color: var(--amber)"
                        title="含备注"
                      >
                        <Notebook />
                      </el-icon>
                    </el-col>
                    <el-col :span="4" class="rc-del-col">
                      <el-button
                        class="rc-exp"
                        size="small"
                        text
                        title="导出这组数据为 CSV"
                        @click.stop="exportRun(run.id)"
                      >
                        <el-icon><Download /></el-icon>
                      </el-button>
                      <el-button
                        class="rc-del"
                        size="small"
                        text
                        title="删除这组数据"
                        @click.stop="deleteRun(run.id)"
                      >
                        <el-icon><Delete /></el-icon>
                      </el-button>
                    </el-col>
                  </el-row>
                  <!-- Row 2: metrics + tags -->
                  <el-row class="rc2-stats" justify="space-between" align="middle">
                    <el-col :span="16" class="rc-metrics-col">
                      <span class="rc2-stat" style="color: var(--green)">
                        <b>{{
                          getRunAvg(run)?.decTps ? formatTps(getRunAvg(run)!.decTps) : '—'
                        }}</b>
                        t/s
                      </span>
                      <span class="rc2-stat" style="color: var(--amber)">
                        TTFT
                        <b>{{
                          getRunAvg(run)?.ttft ? formatDuration(getRunAvg(run)!.ttft) : '—'
                        }}</b>
                      </span>
                    </el-col>
                    <el-col :span="8" class="rc-time-col">
                      <el-tag
                        v-if="run.status !== 'done'"
                        :type="
                          run.status === 'cancelled'
                            ? 'warning'
                            : run.status === 'running'
                              ? 'info'
                              : 'danger'
                        "
                        size="small"
                      >
                        {{
                          run.status === 'cancelled'
                            ? '已取消'
                            : run.status === 'running'
                              ? '运行中'
                              : '失败'
                        }}
                      </el-tag>
                      <span class="rc2-time" :title="formatStamp(run.createdAt)">
                        {{ formatStampShort(run.createdAt) }}
                      </span>
                    </el-col>
                  </el-row>
                </el-col>
              </el-row>
            </div>

            <div v-if="!visibleRuns.length" class="empty">
              <el-icon size="24"><Search /></el-icon>
              {{ props.runs.length ? '没有匹配的数据组' : '暂无数据 — 去测速台运行第一组测试' }}
            </div>

            <!-- Group manager dialog -->
            <el-dialog v-model="showGroupMgr" title="分组管理" width="440px" append-to-body>
              <div class="gm-new">
                <el-input
                  v-model="newGroupName"
                  size="small"
                  placeholder="新分组名称，如：量化对比 / vLLM 基线"
                  @keyup.enter="createGroup"
                />
                <el-button size="small" type="primary" @click="createGroup">创建</el-button>
              </div>
              <div v-if="!store.groups.length" class="dim gm-empty">暂无分组 — 先创建一个</div>
              <div v-for="g in store.groups" :key="g.id" class="gm-row">
                <template v-if="editingGroupId === g.id">
                  <el-input v-model="editingName" size="small" @keyup.enter="saveRename(g.id)" />
                  <el-button size="small" type="primary" text @click="saveRename(g.id)">
                    保存
                  </el-button>
                  <el-button size="small" text @click="editingGroupId = null"> 取消 </el-button>
                </template>
                <template v-else>
                  <b class="gm-name">{{ g.name }}</b>
                  <span class="dim mono">{{ g.runIds.length }} 组</span>
                  <el-button size="small" text title="重命名" @click="startRename(g.id, g.name)">
                    <el-icon><Edit /></el-icon>
                  </el-button>
                </template>
                <el-button
                  size="small"
                  type="danger"
                  text
                  title="删除分组"
                  @click="store.deleteGroup(g.id)"
                >
                  <el-icon><Delete /></el-icon>
                </el-button>
              </div>
              <template #footer>
                <span class="dim" style="font-size: 11px">
                  分组只归类数据组引用，删除分组不会删除数据
                </span>
              </template>
            </el-dialog>
          </div>
        </el-card>
      </aside>

      <!-- Right Column: Run Details -->
      <div class="main-col">
        <el-card v-if="selectedRun" class="panel detail-panel" shadow="never">
          <template #header>
            <div class="detail-head">
              <span class="hd-dot" :style="{ background: selectedRun.color }"></span>
              <div class="hd-titles">
                <div class="hd-title">{{ selectedRun.name }}</div>
                <div class="hd-sub">
                  <span class="dim">{{ formatStamp(selectedRun.createdAt) }}</span>
                </div>
              </div>
              <span class="save-flash" :class="{ show: showSaveFlash }">✓ 已保存</span>
              <span class="spacer"></span>
              <el-button
                size="small"
                :type="props.ui.compareIds.includes(selectedRun.id) ? 'success' : 'default'"
                @click="$emit('toggle-compare', selectedRun.id)"
              >
                <el-icon><Switch /></el-icon>
                {{ props.ui.compareIds.includes(selectedRun.id) ? '已在对比 ✓' : '加入对比' }}
              </el-button>
              <el-button
                size="small"
                class="del-btn"
                title="删除这组数据"
                @click="deleteRun(selectedRun.id)"
              >
                <el-icon><Delete /></el-icon>
              </el-button>
            </div>
          </template>

          <!-- Summary Tiles -->
          <RunAvgTiles :avg="selectedAvg" />

          <!-- Identity / Command / Notes -->
          <div class="meta-grid meta-pair">
            <!-- The two captions and the two fields are four siblings, not two
                 caption+field wrapper divs. .meta-grid is already a 1fr 1fr grid,
                 so this makes the captions grid row 1 and the fields grid row 2 —
                 and a grid row is exactly as tall as its tallest item, which is
                 what keeps the columns level. Wrapped in cells they could drift:
                 the scenario tags made this caption 18px against the provider
                 caption's 15px, and that 3px pushed the model id field below the
                 provider field. -->
            <div class="meta-l meta-l-row">
              <span>模型 ID（可修改，用于标注 / 对比）</span>
              <!-- Scenarios are a property of the run, not of the model, so they
                   sit beside the label as tags rather than inside the editable
                   model id. Jamming them into the input is what made this field
                   read "qwen4-35b-a3b · creative, code" while writing to a
                   different column than the label claimed. -->
              <span v-if="runScenarios.length" class="scen-tags">
                <el-tag
                  v-for="sc in runScenarios"
                  :key="sc"
                  size="small"
                  type="primary"
                  :title="sc"
                >
                  {{ scenarioShort(sc) }}
                </el-tag>
              </span>
            </div>
            <div class="meta-l">服务商 / 接口</div>

            <el-input
              v-model="runModelId"
              class="name-inp"
              placeholder="模型 ID…"
              @change="updateRunModelId"
            />
            <div class="ro-text">{{ providerLabel }}</div>

            <div class="meta-full">
              <div class="meta-l">备注 Notes</div>
              <el-input
                v-model="runNote"
                type="textarea"
                :rows="4"
                placeholder="硬件、量化方式、观察结论…"
                maxlength="300"
                show-word-limit
                @change="updateRunNote"
              />
            </div>
          </div>
        </el-card>

        <el-card v-if="selectedRun" class="panel context-panel" shadow="never">
          <template #header>
            <div class="p-head">
              <el-icon><TrendCharts /></el-icon>
              <div>
                <div class="p-kicker">Context Browser</div>
                <div class="p-title">按上下文长度浏览</div>
              </div>
              <span class="spacer"></span>
            </div>
          </template>

          <!-- Scenario Switch: only for runs that measured more than one
               scenario. Clicking 写作/开发 scopes the length tabs, charts and
               detail table to that scenario; 全部 clears the filter. -->
          <div v-if="multiScenarioSwitch" class="len-tabs scen-switch">
            <el-button size="small" @click="scenarioFilter = ''">
              <div class="len-tab" :class="{ on: scenarioFilter === '' }">
                <span class="lt-l">全部</span>
              </div>
            </el-button>
            <el-button
              v-for="sc in runScenarios"
              :key="sc"
              size="small"
              @click="scenarioFilter = sc"
            >
              <div class="len-tab" :class="{ on: scenarioFilter === sc }">
                <span class="lt-l">{{ scenarioShort(sc) }}</span>
              </div>
            </el-button>
          </div>

          <!-- Length Tabs -->
          <div class="len-tabs" style="margin-bottom: 13px">
            <el-button size="small" @click="props.ui.lengthTab = 'avg'">
              <div class="len-tab" :class="{ on: props.ui.lengthTab === 'avg' }">
                <span class="lt-l">综合平均</span>
                <span class="lt-v">{{
                  getRunAvgScoped(selectedRun)?.decTps
                    ? formatTps(getRunAvgScoped(selectedRun)!.decTps) + ' t/s'
                    : '—'
                }}</span>
              </div>
            </el-button>

            <el-button
              v-for="len in selectedRun.config.lengths"
              :key="len"
              size="small"
              @click="props.ui.lengthTab = len"
            >
              <div class="len-tab" :class="{ on: props.ui.lengthTab === len }">
                <span class="lt-l">{{ formatLength(len) }}</span>
                <span class="lt-v">{{
                  getLenAvgScoped(selectedRun, len)?.decTps
                    ? formatTps(getLenAvgScoped(selectedRun, len)!.decTps) + ' t/s'
                    : '—'
                }}</span>
              </div>
            </el-button>
          </div>

          <!-- Charts -->
          <div class="charts-row">
            <div class="chart-box">
              <div class="chart-scroll">
                <div ref="ttftChart" style="height: 260px"></div>
              </div>
            </div>

            <div class="chart-box">
              <div class="chart-scroll">
                <div ref="decodeChart" style="height: 260px"></div>
              </div>
            </div>
          </div>

          <!-- Detailed Table -->
          <div class="table-scroll">
            <el-table
              :data="selectedRows"
              stripe
              size="small"
              show-summary
              :summary-method="summarizeDetail"
              class="detail-table"
              @row-click="handleRowClick"
            >
              <el-table-column v-if="multiScenario && !scenarioFilter" label="场景" width="64" align="center">
                <template #default="{ row }">
                  <span class="mono">{{ scenarioShort(row.scenario) }}</span>
                </template>
              </el-table-column>
              <el-table-column prop="len" label="上下文" width="75">
                <template #default="{ row }">
                  <span class="mono">{{ formatLength(row.len) }}</span>
                </template>
              </el-table-column>
              <el-table-column prop="rep" label="轮次" width="80" />
              <el-table-column label="Prompt tok" width="110">
                <template #default="{ row }">
                  <span class="mono">{{ formatInt(row.promptTokens) }}</span>
                </template>
              </el-table-column>
              <el-table-column label="TTFT" width="80">
                <template #header>
                  <span class="th-dot" style="background: var(--amber)"></span>TTFT
                </template>
                <template #default="{ row }">
                  <span style="color: var(--amber)">{{ formatDuration(row.ttft) }}</span>
                </template>
              </el-table-column>
              <el-table-column label="Prefill" width="100">
                <template #default="{ row }">
                  {{ formatDuration(row.prefill) }}
                </template>
              </el-table-column>
              <el-table-column label="Prefill(tok/s)" width="110">
                <template #header>
                  <span class="th-dot" style="background: var(--magenta)"></span>Prefill(tok/s)
                </template>
                <template #default="{ row }">
                  <span style="color: var(--magenta)">{{ formatTps(row.pfillTps) }}</span>
                </template>
              </el-table-column>
              <el-table-column label="Decode" width="100">
                <template #default="{ row }">
                  {{ formatDuration(row.dec) }}
                </template>
              </el-table-column>
              <el-table-column label="Decode(tok/s)" width="110">
                <template #header>
                  <span class="th-dot" style="background: var(--green)"></span>Decode(tok/s)
                </template>
                <template #default="{ row }">
                  <span style="color: var(--green)">{{ formatTps(row.decTps) }}</span>
                </template>
              </el-table-column>
              <el-table-column label="输出tok" width="80">
                <template #header>
                  <span class="th-dot" style="background: var(--cyan)"></span>输出tok
                </template>
                <template #default="{ row }">
                  <span style="color: var(--cyan)">{{ formatInt(row.out) }}</span>
                </template>
              </el-table-column>
              <el-table-column label="总耗时" width="100">
                <template #default="{ row }">
                  {{ formatDuration(row.total) }}
                </template>
              </el-table-column>
              <el-table-column label="状态" width="60">
                <template #default="{ row }">
                  <span class="st-dot" :class="row.ok ? 'st-ok' : 'st-err'"></span>
                </template>
              </el-table-column>
            </el-table>
          </div>

          <!-- Error Rows -->
          <div v-if="selectedRun.rows.some((r) => !r.ok)" class="err-rows">
            <div class="p-head" style="margin-top: 14px">
              <el-icon style="color: var(--err)"><Warning /></el-icon>
              <div class="p-title" style="font-size: 13px">失败记录</div>
              <span class="spacer"></span>
              <span class="dim" style="font-size: 10.5px">点击查看完整错误信息</span>
            </div>
            <el-table
              :data="selectedRun.rows.filter((r) => !r.ok)"
              stripe
              size="small"
              class="err-table"
              @row-click="handleRowClick"
            >
              <el-table-column v-if="multiScenario && !scenarioFilter" label="场景" width="64" align="center">
                <template #default="{ row }">
                  <span class="mono">{{ scenarioShort(row.scenario) }}</span>
                </template>
              </el-table-column>
              <el-table-column prop="len" label="上下文" width="75">
                <template #default="{ row }">
                  <span class="mono">{{ formatLength(row.len) }}</span>
                </template>
              </el-table-column>
              <el-table-column prop="rep" label="轮次" width="80" />
              <el-table-column prop="err" label="错误信息" />
            </el-table>
          </div>
        </el-card>

        <div v-else class="empty">
          <el-icon size="24"><TrendCharts /></el-icon>
          请从左侧选择一组测试数据进行详细分析
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, watch, onMounted, onUnmounted, nextTick } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { formatDuration, formatInt, formatStampShort, formatTps, scenarioShort } from './format'
import { runAvg, type RunAvg } from './avg'
import RunAvgTiles from './RunAvgTiles.vue'
import { cssVar, chartTooltipStyle } from '../../theme'

/** Resolve a CSS color var into an "r,g,b" string for rgba() gradients. */
function cssVarRGB(name: string, fallback: string): string {
  const v = cssVar(name, fallback).trim()
  const m = v.match(/^#([0-9a-f]{6})$/i)
  if (!m) return fallback
  const h = m[1]
  return [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16)).join(',')
}
import { useTokenPulseStore, type Run } from './store'
import type { BenchRow as Row } from './api'
import {
  List,
  Search,
  Switch,
  Delete,
  Download,
  Notebook,
  Warning,
  TrendCharts,
  Folder,
  Plus,
  Edit,
} from '@element-plus/icons-vue'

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

const store = useTokenPulseStore()

const showGroupMgr = ref(false)
const newGroupName = ref('')

const editingGroupId = ref<string | null>(null)
const editingName = ref('')
function startRename(id: string, name: string) {
  editingGroupId.value = id
  editingName.value = name
}
async function saveRename(id: string) {
  const name = editingName.value.trim()
  if (name) await store.renameGroup(id, name)
  editingGroupId.value = null
}

async function createGroup() {
  const name = newGroupName.value.trim()
  if (!name) return
  await store.createGroup(name)
  newGroupName.value = ''
}

async function assignToGroup(cmd: string) {
  let groupId = cmd
  if (cmd === '__new') {
    try {
      const { value } = await ElMessageBox.prompt('分组名称', '新建分组', {
        inputPlaceholder: '如：量化对比 / vLLM 基线',
      })
      if (!value || !value.trim()) return
      groupId = (await store.createGroup(value.trim())).id
    } catch {
      return
    }
  }
  await store.addRunsToGroup(groupId, props.ui.bulk)
  ElMessage.success(`已加入 ${store.groups.find((g) => g.id === groupId)?.name || ''}`)
}

const props = defineProps<{
  runs: Run[]
  ui: any
}>()

const emit = defineEmits<{
  'select-run': [string]
  'toggle-compare': [string]
  'export-run': [string]
  'delete-run': [string]
  'bulk-delete': [string[]]
  'update-ui': [Partial<UIState>]
}>()

const runModelId = ref('')
const runNote = ref('')
const showSaveFlash = ref(false)
const decodeChart = ref<HTMLElement>()
const ttftChart = ref<HTMLElement>()
let decodeInst: any = null
let ttftInst: any = null

const runBulkSelection = ref<Record<string, boolean>>({})

const selectedRun = computed(() => props.runs.find((r) => r.id === props.ui.resultRunId))

// One derivation for the summary tiles, which used to call getRunAvg() twelve
// times between them — twice per tile, because each tile's own null check
// re-read it.
const selectedAvg = computed(() => (selectedRun.value ? runAvg(selectedRun.value.rows) : null))

// Built here rather than as a template literal in the markup: vue-tsc does not
// narrow selectedRun through a template literal in an attribute binding, so the
// inline form read selectedRun.providerName on a possibly-undefined value.
const providerLabel = computed(() => {
  const r = selectedRun.value
  return r ? `${r.providerName} · ${r.baseUrl}` : ''
})

/** True when the selected run covers more than one scenario, in which case the
 *  tables gain a 场景 column — len+rep no longer identify a row on their own. */
const multiScenario = computed(() => {
  const rows = (selectedRun.value?.rows || []) as Row[]
  return new Set(rows.map((r) => r.scenario).filter(Boolean)).size > 1
})

/** The distinct scenarios the selected run actually measured, derived from its
 *  rows rather than from run.name. The name is a display string that may be
 *  blank, overridden by the user, or (for a multi-scenario run) a comma-joined
 *  blob — none of which can be split back apart reliably. Rows carry one
 *  scenario each, so this is the only source that cannot drift. */
const runScenarios = computed(() => {
  const rows = (selectedRun.value?.rows || []) as Row[]
  return [...new Set(rows.map((r) => r.scenario).filter(Boolean))].sort()
})

// Scenario switch for multi-scenario runs: '' = all scenarios, otherwise one
// scenario id. The switch pills render only when there is more than one;
// charts and length-tab averages respect it so every figure on the panel
// describes the selected scenario.
const scenarioFilter = ref('')
const multiScenarioSwitch = computed(() => runScenarios.value.length > 1)
watch(
  selectedRun,
  () => {
    scenarioFilter.value = ''
  },
  // Reset on run change: a scenario id from the previous run may not exist in
  // the new one, and keeping it would silently empty the panel.
)

const selectedRows = computed(() => {
  if (!selectedRun.value) return []

  const tab = props.ui.lengthTab
  let rows = selectedRun.value.rows

  // Scenario switch: when the run covers several scenarios and the user picked
  // one (or the All pill is on — same thing), the detail table shows only that
  // scenario's rows. '' = all scenarios.
  if (scenarioFilter.value) {
    rows = rows.filter((r: Row) => r.scenario === scenarioFilter.value)
  }

  if (tab === 'avg') {
    return rows
  }

  const len = parseInt(tab)
  return rows.filter((r: Row) => r.len === len)
})

const visibleRuns = computed(() => {
  let list = [...props.runs]

  const gid = props.ui.groupBy || 'none'
  if (gid === 'none') {
    const grouped = new Set(store.groups.flatMap((g) => g.runIds))
    list = list.filter((r) => !grouped.has(r.id))
  } else if (gid !== 'all') {
    const g = store.groups.find((x) => x.id === gid)
    const ids = new Set(g ? g.runIds : [])
    list = list.filter((r) => ids.has(r.id))
  }

  const q = (props.ui.search || '').trim().toLowerCase()
  if (q) {
    list = list.filter((r) =>
      [r.name, r.modelId, r.note, r.providerName].join(' ').toLowerCase().includes(q),
    )
  }

  const s = props.ui.sort
  if (s === 'newest') {
    list.sort((a, b) => b.createdAt - a.createdAt)
  } else if (s === 'dec') {
    list.sort((a, b) => (getRunAvg(b)?.decTps || 0) - (getRunAvg(a)?.decTps || 0))
  } else if (s === 'ttft') {
    list.sort((a, b) => (getRunAvg(a)?.ttft || 1e12) - (getRunAvg(b)?.ttft || 1e12))
  }

  return list
})

const selectAll = computed({
  get: () =>
    visibleRuns.value.length > 0 && visibleRuns.value.every((r) => runBulkSelection.value[r.id]),
  set: () => {},
})

const isIndeterminate = computed(
  () => visibleRuns.value.some((r) => runBulkSelection.value[r.id]) && !selectAll.value,
)

watch(selectedRun, (run) => {
  if (run) {
    runModelId.value = run.modelId
    runNote.value = run.note
    nextTick(() => {
      renderCharts()
    })
  }
})

watch(
  () => props.ui.lengthTab,
  () => {
    nextTick(() => {
      renderCharts()
    })
  },
)

// The scenario switch changes every series on both charts; redraw on change.
watch(scenarioFilter, () => {
  nextTick(() => {
    renderCharts()
  })
})

function formatLength(n: number): string {
  return n >= 1024 ? n / 1024 + 'k' : '' + n
}

// Thin adapter over the shared runAvg(): the call sites here read naturally as
// getRunAvg(run), and getLenAvg below needs the same thing over a row subset.
// The Scoped variants apply the scenario switch; the unscoped ones are for
// contexts outside the panel (e.g. the run-list cards), which always describe
// the whole run.
function getRunAvg(run: Run): RunAvg | null {
  return runAvg(run.rows)
}

function scenarioRows(run: Run): Row[] {
  const rows = run.rows as Row[]
  return scenarioFilter.value ? rows.filter((r) => r.scenario === scenarioFilter.value) : rows
}

function getRunAvgScoped(run: Run): RunAvg | null {
  return runAvg(scenarioRows(run))
}

function getLenAvgScoped(run: Run, len: number): any {
  const rows = scenarioRows(run).filter((r) => r.len === len)
  if (!rows.length) return null

  return runAvg(rows)
}

function selectRun(runId: string) {
  emit('select-run', runId)
}

function handleSelectAll(checked: boolean) {
  visibleRuns.value.forEach((r) => {
    runBulkSelection.value[r.id] = checked
  })
  updateBulkSelection()
}

function updateBulkSelection() {
  const bulk = Object.keys(runBulkSelection.value).filter((id) => runBulkSelection.value[id])
  emit('update-ui', { bulk })
}

// Keep ui.bulk in sync no matter how the selection changed (single card
// checkboxes mutate runBulkSelection directly via v-model).
watch(runBulkSelection, updateBulkSelection, { deep: true })

function bulkCompare() {
  const bulk = Object.keys(runBulkSelection.value).filter((id) => runBulkSelection.value[id])
  bulk.forEach((id) => {
    emit('toggle-compare', id)
  })
  clearBulk()
  ElMessage.success(`已将 ${bulk.length} 组数据加入对比`)
}

function bulkDelete() {
  ElMessageBox.confirm('确定要删除选中的测试数据吗？', '确认删除', {
    confirmButtonText: '确定',
    cancelButtonText: '取消',
    type: 'warning',
  }).then(() => {
    const bulk = Object.keys(runBulkSelection.value).filter((id) => runBulkSelection.value[id])
    emit('bulk-delete', bulk)
    clearBulk()
  })
}

function clearBulk() {
  runBulkSelection.value = {}
  emit('update-ui', { bulk: [] })
}

/** Writes the model id to its own column (benchmark_runs.model_id).
 *
 *  This used to write the run's display name instead, so the field labelled
 *  "模型 ID" persisted to a different column than the one it named. The run
 *  title is derived (format.ts runTitle) and is not editable here. */
function updateRunModelId() {
  if (!selectedRun.value) return
  selectedRun.value.modelId = runModelId.value
  showSaveFlash.value = true
  setTimeout(() => {
    showSaveFlash.value = false
  }, 2000)
}

function updateRunNote() {
  if (!selectedRun.value) return
  selectedRun.value.note = runNote.value
  showSaveFlash.value = true
  setTimeout(() => {
    showSaveFlash.value = false
  }, 2000)
}

function exportRun(runId: string) {
  emit('export-run', runId)
}

function deleteRun(runId: string) {
  emit('delete-run', runId)
}

function handleRowClick(row: Row) {
  // Emit event to show drawer with request details
  console.log('Row clicked:', row)
}

function renderCharts() {
  if (!selectedRun.value || !decodeChart.value || !ttftChart.value) return

  const byLen = getLenAverages(selectedRun.value)
  const xs = byLen.map((a) => formatLength(a.len))
  const dim = cssVar('--dim', '#8fa3c8')
  const amberC = cssVar('--amber', '#fbbf24')
  const magentaC = cssVar('--magenta', '#e879f9')
  const greenC = cssVar('--green', '#a3e635')
  const blueC = cssVar('--blue', '#60a5fa')
  const axisLabel = { color: dim, fontFamily: 'JetBrains Mono, monospace', fontSize: 10 }
  const splitLine = { lineStyle: { color: cssVar('--soft-line', 'rgba(28,42,69,.55)') } }
  // ECharts built-in title: the chart name renders inside the canvas now
  // (title row on top, legend directly below it).
  const mkTitle = (text: string) => ({
    text,
    left: 0,
    top: 0,
    textStyle: {
      color: cssVar('--ink', '#e9f1ff'),
      fontFamily: 'Space Grotesk, Noto Sans SC, sans-serif',
      fontSize: 12.5,
      fontWeight: 700,
    },
  })
  // ECharts built-in legend: circle markers matching the series symbols,
  // mono 10px dim text — replaces the hand-rolled HTML legend row.
  const legend = {
    top: 24,
    left: 0,
    icon: 'circle',
    itemWidth: 8,
    itemHeight: 8,
    itemGap: 18,
    textStyle: { color: dim, fontFamily: 'JetBrains Mono, monospace', fontSize: 10 },
  }
  const xAxis = {
    type: 'category' as const,
    data: xs,
    name: '上下文长度（tokens）',
    // Centered under the axis: at nameLocation 'end' the name sat on the
    // tick-label row and collided with the last label (256k).
    nameLocation: 'middle' as const,
    nameGap: 30,
    nameTextStyle: { color: dim, fontSize: 10 },
    axisLine: { lineStyle: { color: cssVar('--line', '#1c2a45') } },
    axisLabel,
    splitLine: { show: false },
  }
  const mkY = (name: string) => ({
    type: 'value' as const,
    name,
    nameTextStyle: { color: dim, fontSize: 10 },
    axisLine: { lineStyle: { color: cssVar('--line', '#1c2a45') } },
    axisLabel,
    splitLine,
  })
  const mkArea = (rgb: string) => ({
    color: {
      type: 'linear',
      x: 0,
      y: 0,
      x2: 0,
      y2: 1,
      colorStops: [
        { offset: 0, color: `rgba(${rgb},.22)` },
        { offset: 1, color: `rgba(${rgb},0)` },
      ],
    },
  })

  // Left chart: TTFT (amber, left axis S) + PREFILL tok/s (magenta dashed, right axis)
  const ttftOption = {
    backgroundColor: 'transparent',
    grid: { left: 50, right: 74, top: 82, bottom: 52 },
    title: mkTitle('TTFT & PREFILL 吞吐'),
    tooltip: { trigger: 'axis', ...chartTooltipStyle() },
    legend,
    xAxis,
    yAxis: [mkY('S'), { ...mkY('TOK/S'), splitLine: { show: false } }],
    series: [
      {
        name: 'TTFT',
        type: 'line',
        yAxisIndex: 0,
        data: byLen.map((a) => +(a.ttft / 1000).toFixed(3)),
        symbol: 'circle',
        symbolSize: 7,
        itemStyle: { color: amberC },
        lineStyle: { color: amberC, width: 2 },
        areaStyle: mkArea(cssVarRGB('--amber', '251,191,36')),
      },
      {
        name: 'PREFILL',
        type: 'line',
        yAxisIndex: 1,
        data: byLen.map((a) => Math.round(a.pfillTps)),
        symbol: 'circle',
        symbolSize: 7,
        itemStyle: { color: magentaC },
        lineStyle: { color: magentaC, width: 2, type: 'dashed' },
        areaStyle: mkArea(cssVarRGB('--magenta', '232,121,249')),
      },
    ],
  }

  // Right chart: DECODE speed (green, left axis) + decode duration (blue dashed, right axis S)
  const decodeOption = {
    backgroundColor: 'transparent',
    grid: { left: 50, right: 74, top: 82, bottom: 52 },
    title: mkTitle('DECODE 吞吐 & 耗时'),
    tooltip: { trigger: 'axis', ...chartTooltipStyle() },
    legend,
    xAxis,
    yAxis: [mkY('TOK/S'), { ...mkY('S'), splitLine: { show: false } }],
    series: [
      {
        name: '速度',
        type: 'line',
        yAxisIndex: 0,
        data: byLen.map((a) => +a.decTps.toFixed(1)),
        symbol: 'circle',
        symbolSize: 7,
        itemStyle: { color: greenC },
        lineStyle: { color: greenC, width: 2 },
        areaStyle: mkArea(cssVarRGB('--green', '163,230,53')),
      },
      {
        name: '耗时',
        type: 'line',
        yAxisIndex: 1,
        data: byLen.map((a) => +(a.dec / 1000).toFixed(3)),
        symbol: 'circle',
        symbolSize: 7,
        itemStyle: { color: blueC },
        lineStyle: { color: blueC, width: 2, type: 'dashed' },
      },
    ],
  }

  // Initialize/reuse chart instances. Re-initializing an already-bound
  // dom produces a dead canvas, and initializing mid view-transition
  // bakes in a wrong size — reuse the instance and resize instead.
  import('echarts').then((echarts) => {
    if (!decodeChart.value || !ttftChart.value) return
    if (!decodeInst || decodeInst.isDisposed?.()) decodeInst = echarts.init(decodeChart.value)
    if (!ttftInst || ttftInst.isDisposed?.()) ttftInst = echarts.init(ttftChart.value)
    decodeInst.setOption(decodeOption, true)
    ttftInst.setOption(ttftOption, true)
    nextTick(() => {
      decodeInst?.resize()
      ttftInst?.resize()
    })
  })
}

function formatStamp(ts: number) {
  const d = new Date(ts)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}/${p(d.getMonth() + 1)}/${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}

// Summary footer for the detail table (平均值)
function summarizeDetail(): string[] {
  const rows = selectedRows.value
  const n = rows.length
  const avg = (pick: (r: Row) => number) => (n ? rows.reduce((s, r) => s + pick(r), 0) / n : 0)
  const dash = '—'
  return [
    // Mirrors the template's conditional 场景 column (hidden once a single
    // scenario is picked); el-table zips this onto the visible columns, so a
    // mismatch shifts every later cell left by one.
    ...(multiScenario.value && !scenarioFilter.value ? [''] : []),
    '平均值',
    '',
    '',
    n ? formatDuration(avg((r) => r.ttft)) : dash,
    n ? formatDuration(avg((r) => r.prefill)) : dash,
    n ? formatTps(avg((r) => r.pfillTps)) : dash,
    n ? formatDuration(avg((r) => r.dec)) : dash,
    n ? formatTps(avg((r) => r.decTps)) : dash,
    n ? formatInt(avg((r) => r.out)) : dash,
    n ? formatDuration(avg((r) => r.total)) : dash,
    '',
  ]
}

function getLenAverages(
  run: Run,
): Array<{ len: number; decTps: number; ttft: number; pfillTps: number; dec: number }> {
  const out: Array<{ len: number; decTps: number; ttft: number; pfillTps: number; dec: number }> =
    []

  for (const len of run.config.lengths) {
    const avg = getLenAvgScoped(run, len)
    if (avg) {
      out.push({ len, decTps: avg.decTps, ttft: avg.ttft, pfillTps: avg.pfillTps, dec: avg.dec })
    }
  }

  return out
}

onMounted(() => {
  nextTick(() => {
    renderCharts()
  })
  window.addEventListener('tp-theme-change', onThemeChange)
})

onUnmounted(() => {
  window.removeEventListener('tp-theme-change', onThemeChange)
  decodeInst?.dispose?.()
  ttftInst?.dispose?.()
  decodeInst = null
  ttftInst = null
})

function onThemeChange() {
  nextTick(() => renderCharts())
}
</script>

<style scoped>

/* All table columns (header + cells) centered */
:deep(.el-table th.el-table__cell .cell),
:deep(.el-table td.el-table__cell .cell) {
  text-align: center;
}

/* Header text stays on a single line (EP's .cell defaults to wrapping;
   .cell already has overflow:hidden + text-overflow:ellipsis, so a too-narrow
   column truncates with "…" instead of wrapping). */
:deep(.el-table th.el-table__cell .cell) {
  white-space: nowrap;
}

/* Tighter column gap: EP small tables pad .cell 0 8px per side (16px between
   columns); halve it to 0 4px (8px between columns). */
:deep(.el-table--small .cell) {
  padding: 0 4px;
}

/* The 模型 ID caption and its scenario tags share one row. The caption belongs
   to the field below it; the tags describe the run, so space-between pushes
   them to the far edge instead of letting them wrap under the caption — which
   would grow this cell's height and desynchronise the two columns of
   .meta-grid (it is a plain 1fr 1fr grid, so rows stretch to the tallest). */
.meta-l-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

/* flex: none because the caption is the long side: without it the tags would
   be the ones squeezed when the model id is wide. */
.scen-tags {
  display: flex;
  align-items: center;
  gap: 4px;
  flex: none;
}

/* .name-inp carries `padding: 5px 9px` and a 1px transparent border, both
   leftovers from when this field doubled as the run's title. Both are dead
   weight now, and between them they were the entire misalignment: 46px against
   the provider field's 34px, plus a 9px inset that left this box off the column
   edge the provider field hugs. Nothing recolours the border any more (its
   :hover/:focus rules are gone), and .meta-grid .el-input__inner pins the text
   to 12.5px mono, so the 18px display face never reached the glyphs either.
   Scoped here rather than fixed in tokenpulse.css because .name-inp is a
   general-purpose class. */
.meta-pair > .name-inp {
  padding: 0;
  border: none;
}

/* EP's small tag is 24px tall against an 11px caption line, which would make
   the caption row taller than the 服务商 label it must line up with. Trim to
   the caption's rhythm. Colour comes from main.css's .el-tag--primary via
   --tag-c, so retinting with the theme needs no rule here. */
.meta-l-row :deep(.el-tag) {
  height: 18px;
  padding: 0 6px;
  font-size: 11px;
  line-height: 16px;
}

/* The provider string is a fact about the run: it is bound one-way from the run
   record and no endpoint accepts it, so it is plain text, not an input. Drawing
   it in an el-input box — even readonly — implied an editable field and gave it
   the same chrome as the 模型 ID input beside it. This is the read-only
   counterpart: same vertical rhythm as the input above (34px box) so the
   caption rows stay level, but no border, no background, no caret — just the
   text. Text stays selectable so the gateway URL can still be copied. */
.meta-pair .ro-text {
  display: flex;
  align-items: center;
  min-height: 34px;
  font-family: var(--mono);
  font-size: 12.5px;
  color: var(--ink);
  user-select: text;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
