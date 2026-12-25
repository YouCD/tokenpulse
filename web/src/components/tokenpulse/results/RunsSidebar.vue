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

    <!-- Selection bar (merged): the 全选 checkbox always leads; once any
         card is checked, the count and action buttons appear to its right
         and the bar lights up. The sidebar column is ~350px wide, so the
         actions stay icon buttons with tooltips (text buttons could never
         fit beside the count on one line). -->
    <div class="bulkbar select-all-row" :class="{ 'is-active': props.ui.bulk.length > 0 }">
      <el-checkbox v-model="selectAll" :indeterminate="isIndeterminate" @change="handleSelectAll">
        全选
      </el-checkbox>
      <template v-if="props.ui.bulk.length > 0">
        <!-- nowrap span: as bare flex items the <b> and the text node could
             each shrink to a vertical column of characters on narrow panels -->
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
      </template>
    </div>

    <!-- Runs List: inline sections — 未分组 first, then each group as a
         collapsible section (name + count + caret). Cards carry a drag handle:
         drag onto a section head to move the run into that group; onto 未分组
         to remove it from every group. The 分组筛选 dropdown is gone — the
         sections replace it (search + sort still apply inside each section). -->
    <div class="runs-list">
      <!-- 卡片滚动视口：头部 / 工具栏 / 选择栏保持固定，只有这一层内部滚动
           （见 tokenpulse.css .runs-scroll）。 -->
      <div class="runs-scroll">
        <div v-for="sec in sections" :key="sec.key" class="runs-section">
          <div
            class="cmp-group-head rs-head"
            :class="{ 'drag-over': dragOverKey === sec.key }"
            @click="toggleSection(sec.key)"
          >
            <!-- Per-section select-all: checks/unchecks every visible run of
                 this section only (click.stop keeps the head's collapse
                 toggle away from the checkbox; disabled when the section is
                 empty). The top 全选 checkbox still spans all sections. -->
            <el-checkbox
              class="rs-check"
              :model-value="sectionAllSelected(sec)"
              :indeterminate="!sectionAllSelected(sec) && sectionSomeSelected(sec)"
              :disabled="!sec.runs.length"
              @click.stop
              @change="onSectionCheck(sec, !!$event)"
            />
            <el-icon class="cmp-caret" :class="{ 'is-open': !collapsedSections[sec.key] }">
              <ArrowRight />
            </el-icon>
            <span class="cmp-group-name">{{ sec.name }}</span>
            <span class="cmp-group-count">{{ sec.runs.length }}</span>
          </div>
          <div v-show="!collapsedSections[sec.key]" class="rs-body">
            <RunCard
              v-for="run in sec.runs"
              :key="run.id"
              :run="run"
              :checked="!!runBulkSelection[run.id]"
              :dragging="draggingId === run.id"
              :selected="props.ui.resultRunId === run.id"
              @update:checked="runBulkSelection[run.id] = $event"
              @select="selectRun"
              @drag-start="onHandlePointerDown"
              @export-run="$emit('export-run', $event)"
              @delete-run="$emit('delete-run', $event)"
            />
          </div>
        </div>

        <div v-if="!props.runs.length" class="empty">
          <el-icon size="24"><Search /></el-icon>
          暂无数据 — 去测速台运行第一组测试
        </div>
        <div v-else-if="!visibleRuns.length" class="empty">
          <el-icon size="24"><Search /></el-icon>
          没有匹配的数据组
        </div>
      </div>
    </div>

    <GroupManagerDialog v-model="showGroupMgr" />
  </el-card>

  <!-- Card shadow: a translucent clone of the dragged card following the
       pointer (pointer-events:none so elementFromPoint sees the head
       under it). Cloned at drag activation, before the sections fold.
       It lives OUTSIDE the el-card on purpose: the card carries a residual
       identity transform (entrance animation fill) which makes fixed
       descendants relative to the card and clips them via overflow:hidden.
       As a sibling here, fixed positioning is viewport-relative. -->
  <div
    v-if="ghostHtml"
    class="drag-card-ghost"
    :style="{ left: ghostPos.x + 'px', top: ghostPos.y + 'px', width: ghostWidth + 'px' }"
    v-html="ghostHtml"
  />
</template>

<script setup lang="ts">
// 数据组 sidebar: search / sort, inline group sections (未分组 + collapsible
// groups), drag-to-move between groups, bulk-action bar, run cards, and the
// group-manager dialog. Mutations that touch the DB (export / delete) are
// emitted; grouping stays local to the store.
// Split out: RunCard.vue (one run card), GroupManagerDialog.vue (group
// management), useRunDrag.ts (pointer drag-to-move state machine).
import { ref, reactive, computed, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  List,
  ArrowLeft,
  ArrowRight,
  Search,
  Switch,
  Delete,
  Folder,
  FolderAdd,
  Close,
} from '@element-plus/icons-vue'
import { useTokenPulseStore, type Run } from '../store'
import { runAvg } from '../avg'
import MetaFilterCascader from '../common/MetaFilterCascader.vue'
import RunCard from './RunCard.vue'
import GroupManagerDialog from './GroupManagerDialog.vue'
import { useRunDrag } from './useRunDrag'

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

// ===== Group manager (dialog state lives in GroupManagerDialog) =====
const showGroupMgr = ref(false)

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
const searchActive = computed(() => !!(props.ui.search || '').trim())

/** Flat filtered+sorted list — bulk ops and 全选 act on this, sections are
 *  just a grouped view of the same list. */
const visibleRuns = computed(() => {
  let list = [...props.runs]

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
    list.sort((a, b) => runAvgDec(b) - runAvgDec(a))
  } else if (s === 'ttft') {
    list.sort((a, b) => runAvgTtft(a) - runAvgTtft(b))
  }

  return list
})

function runAvgDec(r: Run): number {
  return runAvg(r.rows)?.decTps || 0
}
function runAvgTtft(r: Run): number {
  return runAvg(r.rows)?.ttft || 1e12
}

// ===== Inline sections (未分组 + groups) =====
interface RunSection {
  key: string
  name: string
  runs: Run[]
}

const sections = computed<RunSection[]>(() => {
  const grouped = new Set(store.groups.flatMap((g) => g.runIds))
  const out: RunSection[] = []

  const ungrouped = visibleRuns.value.filter((r) => !grouped.has(r.id))
  // 未分组 is always a drop target (dragging onto its head removes the run
  // from every group), so it stays rendered even when empty — same rule as
  // empty groups. NB: this computed must never depend on drag state
  // (draggingId/dragOverKey): a structural change while a drag is in flight
  // moves the source card's DOM node and the browser cancels the drag (drop
  // never fires). The dragstart collapse only toggles v-show (no node
  // moves), so it is safe mid-drag.
  if (ungrouped.length || !searchActive.value) {
    out.push({ key: '__none__', name: '未分组', runs: ungrouped })
  }

  for (const g of [...store.groups].sort((a, b) => a.name.localeCompare(b.name, 'zh'))) {
    const runs = visibleRuns.value.filter((r) => g.runIds.includes(r.id))
    // Empty groups stay visible when not searching (they are drag targets);
    // during a search only groups with matches show.
    if (runs.length || !searchActive.value) {
      out.push({ key: g.id, name: g.name, runs })
    }
  }
  return out
})

// ===== Section collapse (persisted) =====
const RUNS_COLLAPSE_KEY = 'tokenpulse-runs-collapsed'
function loadCollapsed(): Record<string, boolean> {
  try {
    const raw = JSON.parse(localStorage.getItem(RUNS_COLLAPSE_KEY) || 'null')
    return raw && typeof raw === 'object' ? raw : {}
  } catch {
    return {}
  }
}
const collapsedSections = reactive<Record<string, boolean>>(loadCollapsed())
watch(
  collapsedSections,
  (v) => {
    try {
      localStorage.setItem(RUNS_COLLAPSE_KEY, JSON.stringify(v))
    } catch {
      /* ignore */
    }
  },
  { deep: true },
)
function toggleSection(key: string) {
  collapsedSections[key] = !collapsedSections[key]
}

// ===== Drag-to-move (state machine in useRunDrag.ts) =====
const { draggingId, dragOverKey, ghostHtml, ghostPos, ghostWidth, onHandlePointerDown } =
  useRunDrag(store, sections, collapsedSections)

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

// ===== Per-section select-all =====
// A section's checkbox mirrors the bulk state of its visible runs: checked
// when all are selected, indeterminate when some are. Toggling it only ever
// touches that section's runs — the top 全选 remains the all-sections one.
function sectionAllSelected(sec: RunSection): boolean {
  return sec.runs.length > 0 && sec.runs.every((r) => runBulkSelection.value[r.id])
}
function sectionSomeSelected(sec: RunSection): boolean {
  return sec.runs.some((r) => runBulkSelection.value[r.id])
}
function onSectionCheck(sec: RunSection, checked: boolean) {
  sec.runs.forEach((r) => {
    runBulkSelection.value[r.id] = checked
  })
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
