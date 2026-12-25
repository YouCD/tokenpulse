<template>
  <el-card class="panel runs-panel" :class="{ collapsed: props.collapsed }" shadow="never">
    <template #header>
      <div class="p-head">
        <el-icon><List /></el-icon>
        <div>
          <div class="p-kicker">Data Groups</div>
          <div class="p-title">数据组</div>
        </div>
        <span class="spacer"></span>
        <!-- Fold/expand toggle, same treatment as the bench config rail (see
             .results-grid.side-collapsed): folded, the column becomes a 46px
             strip so the detail panels get the full width. -->
        <el-tooltip :content="props.collapsed ? '展开数据组' : '折叠数据组'" placement="top">
          <el-button class="cfg-collapse-btn" size="small" @click="emit('toggle-collapse')">
            <el-icon><component :is="props.collapsed ? ArrowRight : ArrowLeft" /></el-icon>
          </el-button>
        </el-tooltip>
        <span v-if="props.collapsed" class="rail-label">数据组</span>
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
        <el-select v-model="props.ui.sort" size="small" class="tb-sort" placeholder="排序方式">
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
      <!-- 属性筛选（服务端）：共享级联组件，绑定全局 ui.metaFilters，
           与对比页入口同一状态。没有属性时组件自隐藏，整行不留空壳。 -->
      <div v-if="store.metaFacets.keys.length" class="tb-row">
        <MetaFilterCascader />
      </div>
    </div>

    <!-- Bulk Action Bar: one compact row. The sidebar column is ~350px wide,
         so text buttons (加入对比/加入分组/删除/取消) can never sit beside the
         count on a single line — actions become icon buttons whose tooltips
         name them. Count leads left, the action cluster sits right. -->
    <div v-if="props.ui.bulk.length > 0" class="bulkbar">
      <!-- nowrap span: as bare flex items the <b> and the text node could each
           shrink to a vertical column of characters on narrow panels -->
      <span class="bulk-count">
        <b class="mono" style="color: var(--cyan)">{{ props.ui.bulk.length }}</b> 组已选
      </span>
      <span class="spacer"></span>
      <el-tooltip content="加入对比" placement="top">
        <el-button size="small" @click="bulkCompare">
          <el-icon><Switch /></el-icon>
        </el-button>
      </el-tooltip>
      <el-tooltip content="加入分组" placement="top">
        <el-dropdown trigger="click" @command="assignToGroup">
          <el-button size="small">
            <el-icon><FolderAdd /></el-icon>
          </el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item v-for="g in store.groups" :key="g.id" :command="g.id">
                {{ g.name }}
              </el-dropdown-item>
              <el-dropdown-item v-if="!store.groups.length" disabled> 暂无分组 </el-dropdown-item>
              <el-dropdown-item command="__new" divided> 新建分组… </el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </el-tooltip>
      <el-tooltip content="删除所选组" placement="top">
        <el-button size="small" type="danger" @click="bulkDelete">
          <el-icon><Delete /></el-icon>
        </el-button>
      </el-tooltip>
      <el-tooltip content="取消选择" placement="top">
        <el-button size="small" text @click="clearBulk">
          <el-icon><Close /></el-icon>
        </el-button>
      </el-tooltip>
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

      <!-- 卡片滚动视口：头部 / 工具栏 / 批量栏 / 全选保持固定，
           只有这一层内部滚动（见 tokenpulse.css .runs-scroll）。 -->
      <div class="runs-scroll">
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
              <!-- Row 1: the model id owns the whole line. Time, badge and the
                 action rows sit below so none of them competes with the id
                 for width (the id is what users scan the list by). -->
              <el-row class="rc2-top" justify="space-between" align="middle">
                <el-col :span="24" class="rc-name-col">
                  <!-- No hover bubble on the name: the id is already fully
                     visible on the card, the tooltip only added noise. -->
                  <span class="rc2-name"><span class="rc2-mid">{{ run.modelId }}</span></span>
                </el-col>
              </el-row>
              <!-- Row 2: timestamp left; status badge then scenario chips on the
                 right (badge ahead of the chips, same 18px chip rhythm). run
                 级重测入口已移除：重测一律从表内行级 ↻ / 重测失败档按钮发起。
                 属性 chips 不挤这一行，见下面的独立 .rc2-metas 行。
                 The stamp keeps the full date+time face for every status: the
                 badge lives in this row now, so it no longer squeezes the
                 stamp out of the title row. -->
              <el-row class="rc2-meta" justify="space-between" align="middle">
                <span class="rc-meta-ts">{{ formatStampShort(run.createdAt) }}</span>
                <span class="rc2-meta-right">
                  <el-tag
                    v-if="run.status !== 'done'"
                    class="rc2-status"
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
                  <!-- Scenario tags: the run's measured scenarios as compact
                     写作/开发 chips, straight from config.scenarios (seeded
                     from the list endpoint's scenario string, so they render
                     before the detail rows are hydrated). -->
                  <span v-if="runScenariosOf(run).length" class="rc2-scens">
                    <el-tag v-for="sc in runScenariosOf(run)" :key="sc" size="small" type="primary">
                      {{ scenarioShort(sc) }}
                    </el-tag>
                  </span>
                </span>
              </el-row>
              <!-- Row 3: metrics on the left, export/delete cluster pinned to
                 the right edge. The status badge lives in the title row, so
                 this row never splits. -->
              <el-row class="rc2-stats" justify="space-between" align="middle">
                <el-col :span="16" class="rc-metrics-col">
                  <el-tooltip
                    content="Decode 平均速度：该组所有成功测点 decode 阶段平均吞吐（tokens/s）"
                    placement="top"
                  >
                    <span class="rc2-stat">
                      <span style="color: var(--green)">
                        <b>{{
                          getRunAvg(run)?.decTps ? formatTps(getRunAvg(run)!.decTps) : '—'
                        }}</b>
                        t/s
                      </span>
                    </span>
                  </el-tooltip>
                  <el-tooltip
                    content="PREFILL 平均速度：该组所有成功测点 prefill 阶段平均吞吐（tokens/s）"
                    placement="top"
                  >
                    <span class="rc2-stat">
                      <span style="color: var(--magenta)">
                        <b>{{
                          getRunAvg(run)?.pfillTps ? formatTps(getRunAvg(run)!.pfillTps) : '—'
                        }}</b>
                        t/s
                      </span>
                    </span>
                  </el-tooltip>
                </el-col>
                <el-col :span="8" class="rc-del-col">
                  <!-- Export keeps its hint (the CSV action is less obvious
                     than the trash icon); delete stays bare. -->
                  <el-tooltip content="导出这组数据为 CSV" placement="top">
                    <el-button
                      class="rc-exp"
                      size="small"
                      text
                      @click.stop="$emit('export-run', run.id)"
                    >
                      <el-icon><Download /></el-icon>
                    </el-button>
                  </el-tooltip>
                  <el-button
                    class="rc-del"
                    size="small"
                    text
                    @click.stop="$emit('delete-run', run.id)"
                  >
                    <el-icon><Delete /></el-icon>
                  </el-button>
                </el-col>
              </el-row>
              <!-- 属性 chips 放卡片最后一行：第二行已经和戳记/状态徽/场景 chips
                 抢宽度，挤进去只会把 engine/gpu 截成 "eigine:shal"——恰好藏掉
                 chips 存在的全部理由；而环境属性是注记不是主指标，压在数字行
                 下面当脚注最不打架。直出 2 个 + 其余折叠进 +N。 -->
              <div v-if="metaChipsOf(run).shown.length" class="rc2-metas">
                <!-- 值再长 chip 也不超过行宽：省略号截断，完整键值进悬停
                   tooltip——无 tooltip 的截断是旧病，带 tooltip 的截断是妥协。 -->
                <el-tooltip
                  v-for="m in metaChipsOf(run).shown"
                  :key="m.key"
                  :content="`${m.key}: ${m.value}`"
                  placement="top"
                >
                  <el-tag size="small" type="success"> {{ m.key }}:{{ m.value }} </el-tag>
                </el-tooltip>
                <el-tooltip
                  v-if="metaChipsOf(run).rest"
                  :content="metaChipsOf(run).restText"
                  placement="top"
                >
                  <el-tag size="small" type="success">+{{ metaChipsOf(run).rest }}</el-tag>
                </el-tooltip>
              </div>
            </el-col>
          </el-row>
        </div>

        <div v-if="!visibleRuns.length" class="empty">
          <el-icon size="24"><Search /></el-icon>
          {{ props.runs.length ? '没有匹配的数据组' : '暂无数据 — 去测速台运行第一组测试' }}
        </div>
      </div>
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
          <el-button size="small" type="primary" text @click="saveRename(g.id)"> 保存 </el-button>
          <el-button size="small" text @click="editingGroupId = null"> 取消 </el-button>
        </template>
        <template v-else>
          <b class="gm-name">{{ g.name }}</b>
          <span class="dim mono">{{ g.runIds.length }} 组</span>
          <el-tooltip content="重命名" placement="top">
            <el-button size="small" text @click="startRename(g.id, g.name)">
              <el-icon><Edit /></el-icon>
            </el-button>
          </el-tooltip>
        </template>
        <el-tooltip content="删除分组" placement="top">
          <el-button size="small" type="danger" text @click="store.deleteGroup(g.id)">
            <el-icon><Delete /></el-icon>
          </el-button>
        </el-tooltip>
      </div>
      <template #footer>
        <span class="dim" style="font-size: 11px">
          分组只归类数据组引用，删除分组不会删除数据
        </span>
      </template>
    </el-dialog>
  </el-card>
</template>

<script setup lang="ts">
// 数据组 sidebar: search / sort / group filter, bulk-action bar, run cards,
// and the group-manager dialog. Mutations that touch the DB (export / delete)
// are emitted; grouping stays local to the store.
import { ref, computed, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  List,
  ArrowLeft,
  ArrowRight,
  Search,
  Switch,
  Delete,
  Download,
  Folder,
  FolderAdd,
  Close,
  Edit,
} from '@element-plus/icons-vue'
import { formatStampShort, formatTps, scenarioShort } from '../format'
import { runAvg, type RunAvg } from '../avg'
import { useTokenPulseStore, type Run } from '../store'
import MetaFilterCascader from '../common/MetaFilterCascader.vue'

const store = useTokenPulseStore()

const props = defineProps<{
  runs: Run[]
  ui: any
  /** Folded to the narrow rail (owned by ui.runsCollapsed in the store). */
  collapsed?: boolean
}>()

const emit = defineEmits<{
  'select-run': [string]
  'toggle-collapse': []
  'toggle-compare': [string]
  'export-run': [string]
  'delete-run': [string]
  'bulk-delete': [string[]]
  'update-ui': [{ bulk: string[] }]
}>()

// ===== Group manager =====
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

// ===== Filtering / sorting =====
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
      [r.name, r.modelId, r.note, r.providerName, ...Object.values(r.meta || {})]
        .join(' ')
        .toLowerCase()
        .includes(q),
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

// Thin adapter over the shared runAvg(): the run cards always describe the
// whole run, so no scenario filtering applies here.
function getRunAvg(run: Run): RunAvg | null {
  return runAvg(run.rows)
}

/** A run's scenarios for the row-2 tags: the configured list wins (it is
 *  seeded at load time and complete from the start); rows are the fallback
 *  for runs persisted before scenarios were recorded. */
function runScenariosOf(run: Run): string[] {
  const configured = run.config?.scenarios || []
  if (configured.length) return configured
  return [...new Set((run.rows || []).map((r: any) => r.scenario).filter(Boolean))].sort()
}

// ===== Attribute (meta) filter & chips =====

/** 卡片上的属性 chips：最多直出 2 个，其余折叠进 +N。 */
function metaChipsOf(run: Run) {
  const entries = Object.entries(run.meta || {})
  const shown = entries.slice(0, 2).map(([key, value]) => ({ key, value }))
  const rest = entries.slice(2)
  return {
    shown,
    rest: rest.length,
    restText: rest.map(([k, v]) => `${k}:${v}`).join('、'),
  }
}

// ===== Bulk selection =====
const runBulkSelection = ref<Record<string, boolean>>({})

const selectAll = computed({
  get: () =>
    visibleRuns.value.length > 0 && visibleRuns.value.every((r) => runBulkSelection.value[r.id]),
  set: () => {},
})

const isIndeterminate = computed(
  () => visibleRuns.value.some((r) => runBulkSelection.value[r.id]) && !selectAll.value,
)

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
</script>
