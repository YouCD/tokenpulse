<template>
  <el-card class="panel picker-panel" shadow="never">
    <template #header>
      <div class="p-head">
        <el-icon><Switch /></el-icon>
        <div>
          <div class="p-kicker">Compare Runs</div>
          <div class="p-title">选择对比组</div>
        </div>
        <span class="spacer"></span>
        <span class="dim" style="font-size: 11px">最多 {{ MAX_COMPARE }} 组</span>
      </div>
      <!-- Presets live in the card header, pinned above the scrollable chip
           grid: the header never moves while the body scrolls, so there is no
           sticky seam between the two. -->
      <div class="preset-row">
        <span class="dim" style="font-size: 11px">预设组合:</span>
        <el-button
          v-for="preset in props.ui.presets"
          :key="preset.id"
          size="small"
          class="preset"
          @click="applyPreset(preset)"
        >
          {{ preset.name }}
          <el-icon class="px" @click.stop="removePreset(preset.id)"><CircleClose /></el-icon>
        </el-button>
        <el-button size="small" @click="savePreset">
          <el-icon><Plus /></el-icon>
          保存当前组合
        </el-button>
        <!-- 属性筛选入口：与结果侧栏共享全局 ui.metaFilters，
             没有属性时组件自隐藏，预设行不留空位。 -->
        <span class="spacer"></span>
        <div class="cmp-metafilter">
          <MetaFilterCascader />
        </div>
      </div>
    </template>

    <!-- 已选择 strip: pinned above the scrolling groups (user's pick) — the
         selection never moves while the groups scroll beneath it. Selection
         order is kept as-is (no re-sorting): a click adds/removes the chip
         here instead of shuffling the group lists. -->
    <div class="cmp-selected">
      <div class="cmp-selected-head">
        <el-icon><CircleCheck /></el-icon>
        <span class="cmp-group-name">已选择</span>
        <span class="cmp-group-count">{{ props.ui.compareIds.length }}/{{ MAX_COMPARE }}</span>
        <span class="spacer"></span>
        <el-button
          v-if="props.ui.compareIds.length"
          size="small"
          text
          class="cmp-sel-clear"
          @click="clearSelected"
        >
          清空
        </el-button>
      </div>
      <div v-if="selectedRuns.length" class="cmp-selected-chips">
        <RunChip
          v-for="run in selectedRuns"
          :key="run.id"
          :run="run"
          active
          @toggle="toggleCompare(run.id)"
        />
      </div>
      <div v-else class="cmp-selected-empty">还未选择数据 — 点击下方分组中的数据加入对比</div>
    </div>

    <!-- Run Chips: scrollable group sections (selected runs live in the
         strip above, so they are not repeated here). -->
    <div class="cmp-groups-scroll">
      <div v-if="props.runs.length" class="cmp-groups">
        <div v-for="g in orderedGroups" :key="g.key" class="cmp-group">
          <div class="cmp-group-head" @click="toggleGroup(g.key)">
            <el-icon class="cmp-caret" :class="{ 'is-open': !collapsedGroups[g.key] }">
              <ArrowRight />
            </el-icon>
            <span class="cmp-group-name">{{ g.name }}</span>
            <span class="cmp-group-count">{{ g.runs.length }}</span>
          </div>
          <el-row v-show="!collapsedGroups[g.key]" class="cmp-picker" :gutter="14">
            <el-col v-for="run in g.runs" :key="run.id" :xs="24" :sm="8" :md="8" :lg="8">
              <RunChip
                :run="run"
                :active="props.ui.compareIds.includes(run.id)"
                @toggle="toggleCompare(run.id)"
              />
            </el-col>
          </el-row>
        </div>
      </div>
      <div v-if="!props.runs.length" class="empty">
        <el-icon size="24"><Switch /></el-icon>
        暂无数据组 — 请先在测速台运行测试
      </div>
    </div>
  </el-card>
</template>

<script setup lang="ts">
// 选择对比组 panel: saved presets + a pinned 已选择 strip + grouped,
// collapsible run chips below. All mutations write straight into the shared
// UI state (props.ui), matching the previous CompareView behaviour.
import { reactive, computed } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Switch, Plus, CircleClose, CircleCheck, ArrowRight } from '@element-plus/icons-vue'
import { useTokenPulseStore, MAX_COMPARE, type Run } from '../store'
import MetaFilterCascader from '../common/MetaFilterCascader.vue'
import RunChip from './RunChip.vue'

const store = useTokenPulseStore()

const props = defineProps<{
  runs: Run[]
  ui: any
  // Active scenario of the compare view's switch ('' = no filter). Chips are
  // filtered to runs that actually have measured rows for this scenario: a
  // 开发-only chip set next to 写作 columns would be an empty column.
  scenario?: string
}>()

/** The selected runs, in selection order (compareIds order — the same order
 *  the cap eviction follows). Runs deleted elsewhere drop out here; App.vue
 *  prunes stale ids from compareIds, this is just the render-side guard. */
const selectedRuns = computed<Run[]>(() => {
  const byId = new Map(props.runs.map((r) => [r.id, r]))
  return props.ui.compareIds
    .map((id: string) => byId.get(id))
    .filter((r: Run | undefined): r is Run => !!r)
})

// ===== Grouped & collapsible chip sections =====
const collapsedGroups = reactive<Record<string, boolean>>({})
function toggleGroup(key: string) {
  collapsedGroups[key] = !collapsedGroups[key]
}
interface ChipGroup {
  key: string
  name: string
  runs: Run[]
}

/** Whether a run has measured data for the active scenario. '' shows all.
 *  Uses observed rows (not config.scenarios) — the chip means "there is data
 *  here to compare", so a declared-but-never-measured scenario doesn't count. */
function runHasScenario(run: Run): boolean {
  if (!props.scenario) return true
  return ((run.rows || []) as any[]).some((r) => r.scenario === props.scenario)
}

const orderedGroups = computed<ChipGroup[]>(() => {
  const gs = [...store.groups].sort((a, b) => a.name.localeCompare(b.name, 'zh'))
  // Selected runs live in the pinned 已选择 strip, so the group sections show
  // only the rest — no duplication, and no jump on selection. Natural
  // (newest-first) order is kept as-is.
  const sel = new Set<string>(props.ui.compareIds)
  const unselected = (runs: Run[]) => runs.filter((r) => !sel.has(r.id) && runHasScenario(r))
  const out: ChipGroup[] = []
  for (const g of gs) {
    const runs = unselected(props.runs.filter((r) => g.runIds.includes(r.id)))
    if (runs.length) out.push({ key: g.id, name: g.name, runs })
  }
  const grouped = new Set<string>(gs.flatMap((g) => g.runIds))
  const rest = unselected(props.runs.filter((r) => !grouped.has(r.id)))
  if (rest.length) out.push({ key: '__none__', name: '未分组', runs: rest })
  return out
})

function toggleCompare(runId: string) {
  const ids = props.ui.compareIds
  const index = ids.indexOf(runId)

  if (index > -1) {
    ids.splice(index, 1)
  } else {
    if (ids.length >= MAX_COMPARE) {
      ids.shift()
      ElMessage.info(`对比最多 ${MAX_COMPARE} 组，已替换最早一组`)
    }
    ids.push(runId)
  }
}

function clearSelected() {
  if (!props.ui.compareIds.length) return
  props.ui.compareIds.splice(0, props.ui.compareIds.length)
  ElMessage.info('已清空对比选择')
}

function applyPreset(preset: any) {
  // Legacy presets saved under the old cap may hold more ids than allowed;
  // keep the most recent ones, matching the eviction semantics.
  props.ui.compareIds = [...preset.ids].slice(-MAX_COMPARE)
  props.ui.metric = preset.metric
  ElMessage.success(`已应用预设: ${preset.name}`)
}

function removePreset(presetId: string) {
  const index = props.ui.presets.findIndex((p: any) => p.id === presetId)
  if (index > -1) {
    props.ui.presets.splice(index, 1)
    ElMessage.success('预设已删除')
  }
}

function savePreset() {
  if (!props.ui.compareIds.length) {
    ElMessage.warning('请先选择至少一组数据进行对比')
    return
  }

  ElMessageBox.prompt('请输入预设名称', '保存预设', {
    confirmButtonText: '确定',
    cancelButtonText: '取消',
    inputPattern: /.+/,
    inputErrorMessage: '名称不能为空',
  }).then(({ value }) => {
    const preset = {
      id: `pre-${Date.now()}`,
      name: value,
      ids: [...props.ui.compareIds],
      metric: props.ui.metric,
    }
    props.ui.presets.push(preset)
    ElMessage.success('预设已保存')
  })
}
</script>
