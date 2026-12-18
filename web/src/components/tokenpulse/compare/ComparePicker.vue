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
        <span class="dim" style="font-size: 11px">最多 8 组</span>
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

    <!-- Run Chips -->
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
              <el-tooltip
                :content="noteOf(run)"
                :disabled="!noteOf(run)"
                placement="top"
                popper-class="cmp-chip-pop"
              >
                <el-button
                  size="small"
                  class="cmp-chip"
                  :class="{ 'is-active': props.ui.compareIds.includes(run.id) }"
                  :style="{ '--c': run.color }"
                  @click="toggleCompare(run.id)"
                >
                  <span class="cc-dot" :style="{ background: run.color }"></span>
                  <!-- Model truncates, timestamp never does: the chip used to
                       ellipsize the combined "model · stamp" string, which cut
                       the stamp mid-digits ("00:0…") — the one part of the
                       label that identifies the run. The tag pills (标签 info,
                       kv attributes) stack in the middle slot between them in
                       the exact same shape the results sidebar uses (.rc2-metas
                       + el-tag success, 2 shown + rest collapsed); the note
                       (备注) lives in the hover tooltip. -->
                  <span class="cc-body">
                    <span class="cc-model">{{ run.modelId }}</span>
                    <div v-if="metaChipsOf(run).shown.length" class="rc2-metas">
                      <!-- popper-class carries pointer-events:none (see
                           .cmp-chip-pop): an open tag tooltip would otherwise
                           sit under the cursor and eat wheel gestures, freezing
                           the panel's scroll. -->
                      <el-tooltip
                        v-for="m in metaChipsOf(run).shown"
                        :key="m.key"
                        :content="`${m.key}: ${m.value}`"
                        placement="top"
                        popper-class="cmp-chip-pop"
                      >
                        <el-tag size="small" type="success"> {{ m.key }}:{{ m.value }} </el-tag>
                      </el-tooltip>
                      <el-tooltip
                        v-if="metaChipsOf(run).rest"
                        :content="metaChipsOf(run).restText"
                        placement="top"
                        popper-class="cmp-chip-pop"
                      >
                        <el-tag size="small" type="success">+{{ metaChipsOf(run).rest }}</el-tag>
                      </el-tooltip>
                    </div>
                    <span class="cc-ts">{{ formatStamp(run.createdAt) }}</span>
                  </span>
                  <el-icon v-if="props.ui.compareIds.includes(run.id)"><CircleClose /></el-icon>
                </el-button>
              </el-tooltip>
          </el-col>
        </el-row>
      </div>
    </div>
    <div v-if="!props.runs.length" class="empty">
      <el-icon size="24"><Switch /></el-icon>
      暂无数据组 — 请先在测速台运行测试
    </div>
  </el-card>
</template>

<script setup lang="ts">
// 选择对比组 panel: saved presets + grouped, collapsible run chips. All
// mutations write straight into the shared UI state (props.ui), matching the
// previous CompareView behaviour.
import { reactive, computed } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Switch, Plus, CircleClose, ArrowRight } from '@element-plus/icons-vue'
import { formatStamp } from '../format'
import { useTokenPulseStore, type Run } from '../store'
import MetaFilterCascader from '../common/MetaFilterCascader.vue'

const store = useTokenPulseStore()

/** The run's note (备注), trimmed. Rendered in the hover tooltip only — no
 *  time/date line, no tags — so a long note can be read without crowding the
 *  chip face. */
function noteOf(run: Run): string {
  return (run.note || '').trim()
}

/** Tag pills on the chip's middle slot: at most 2 rendered directly, the
 *  rest collapsed into a +N chip — same recipe as the results sidebar's
 *  .rc2-metas row, so attributes read identically in both views. */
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

const props = defineProps<{
  runs: Run[]
  ui: any
  // Active scenario of the compare view's switch ('' = no filter). Chips are
  // filtered to runs that actually have measured rows for this scenario: a
  // 开发-only chip set next to 写作 columns would be an empty column.
  scenario?: string
}>()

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
  // Selected (compared) runs float to the front of each section (user's
  // pick): the active comparison set stays visible without scrolling, while
  // the rest keeps its natural newest-first order (sort is stable).
  const sel = new Set<string>(props.ui.compareIds)
  const selectedFirst = (runs: Run[]) =>
    runs.slice().sort((a, b) => (sel.has(b.id) ? 1 : 0) - (sel.has(a.id) ? 1 : 0))
  const out: ChipGroup[] = []
  for (const g of gs) {
    const runs = selectedFirst(props.runs.filter((r) => g.runIds.includes(r.id) && runHasScenario(r)))
    if (runs.length) out.push({ key: g.id, name: g.name, runs })
  }
  const grouped = new Set<string>(gs.flatMap((g) => g.runIds))
  const rest = selectedFirst(props.runs.filter((r) => !grouped.has(r.id) && runHasScenario(r)))
  if (rest.length) out.push({ key: '__none__', name: '未分组', runs: rest })
  return out
})

function toggleCompare(runId: string) {
  const ids = props.ui.compareIds
  const index = ids.indexOf(runId)

  if (index > -1) {
    ids.splice(index, 1)
  } else {
    if (ids.length >= 8) {
      ids.shift()
      ElMessage.info('对比最多 8 组，已替换最早一组')
    }
    ids.push(runId)
  }
}

function applyPreset(preset: any) {
  props.ui.compareIds = [...preset.ids]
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
