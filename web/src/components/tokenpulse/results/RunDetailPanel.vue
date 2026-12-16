<template>
  <el-card class="panel detail-panel" shadow="never">
    <template #header>
      <div class="detail-head">
        <span class="hd-dot" :style="{ background: props.run.color }"></span>
        <div class="hd-titles">
          <div class="hd-title">{{ props.run.name }}</div>
          <div class="hd-sub">
            <span class="dim">{{ formatStamp(props.run.createdAt) }}</span>
          </div>
        </div>
        <span class="save-flash" :class="{ show: showSaveFlash }">✓ 已保存</span>
        <span class="spacer"></span>
        <el-button
          size="small"
          :type="props.inCompare ? 'success' : 'default'"
          @click="$emit('toggle-compare', props.run.id)"
        >
          <el-icon><Switch /></el-icon>
          {{ props.inCompare ? '已在对比 ✓' : '加入对比' }}
        </el-button>
        <el-tooltip
          v-if="failedCount && recheckEnabled"
          content="括号 = 本 run 中 all_ok=0 的档位数（如 400 被拒）。偏档/偏短只是标记、档位本身成功，不计入此按钮；重测它们用行内 ↻。新建 run 只跑失败档；台账已含本轮观测，重测按完整上下文收敛"
          placement="top"
        >
          <el-button
            size="small"
            class="recheck-failed-btn"
            @click="$emit('recheck-failed', props.run.id)"
          >
            重测失败档（{{ failedCount }}）
          </el-button>
        </el-tooltip>
        <el-tooltip
          v-if="needsRecheck && recheckEnabled"
          content="按实测偏差校正重测（新建 run）"
          placement="top"
        >
          <el-button size="small" class="recheck-btn" @click="$emit('recheck-run', props.run.id)">
            <el-icon><RefreshRight /></el-icon>
          </el-button>
        </el-tooltip>
        <el-tooltip content="删除这组数据" placement="top">
          <el-button size="small" class="del-btn" @click="$emit('delete-run', props.run.id)">
            <el-icon><Delete /></el-icon>
          </el-button>
        </el-tooltip>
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
          <el-tag v-for="sc in runScenarios" :key="sc" size="small" type="primary">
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

      <!-- 场景时间线：读侧派生的场景级起止（该场景全部请求的 min(start)→max(last)）。
           不新增写入路径：请求级时间戳早已落库，这里只是聚合展示。 -->
      <div v-if="props.run.scenarioSpans?.length" class="meta-full">
        <div class="meta-l">场景时间线（各场景实测起止）</div>
        <div class="scen-spans">
          <span v-for="sp in props.run.scenarioSpans" :key="sp.scenario" class="scen-span mono">
            {{ scenarioShort(sp.scenario) }} {{ formatClock(sp.start_abs) }} →
            {{ formatClock(sp.end_abs) }}（{{ formatDuration(sp.span_s * 1000) }}）
          </span>
        </div>
      </div>
      <div class="meta-full">
        <div class="meta-l">备注 Notes</div>
        <el-input
          v-model="runNote"
          type="textarea"
          :rows="4"
          placeholder="硬件、量化方式、观察结论…"
          maxlength="1000"
          show-word-limit
          @change="updateRunNote"
        />
      </div>
      <!-- 属性编辑器：run 级自由键值属性（engine / gpu / 量化…）。键开放——
           加维度就是加键，不改 schema。候选键/值来自服务端分面（allow-create
           允许新键值）；写入经 store 的 runs watcher → PUT annotate（整体替换）。 -->
      <div class="meta-full">
        <div class="meta-l">属性 Attributes（筛选 / 对比维度）</div>
        <div class="attr-list">
          <span v-for="[k, v] in attrEntries" :key="k" class="attr-chip">
            <b>{{ k }}</b><span class="attr-sep">:</span>{{ v }}
            <el-icon class="attr-del" title="删除属性" @click="removeAttr(k)">
              <Close />
            </el-icon>
          </span>
          <span v-if="!attrEntries.length" class="attr-empty">暂无属性 — 在下方添加</span>
        </div>
        <div class="attr-add">
          <el-select
            v-model="newAttrKey"
            class="attr-key-inp"
            size="small"
            filterable
            allow-create
            default-first-option
            placeholder="键（如 engine）"
          >
            <el-option
              v-for="k in store.metaFacets.keys"
              :key="k.key"
              :label="k.key"
              :value="k.key"
            />
          </el-select>
          <el-select
            v-model="newAttrValue"
            class="attr-val-inp"
            size="small"
            filterable
            allow-create
            default-first-option
            placeholder="值（如 vLLM）"
          >
            <el-option v-for="v in valueOptionsFor(newAttrKey)" :key="v" :label="v" :value="v" />
          </el-select>
          <el-button
            size="small"
            :disabled="!newAttrKey.trim() || !newAttrValue.trim()"
            @click="addAttr"
          >
            添加
          </el-button>
        </div>
      </div>
    </div>
  </el-card>
</template>

<script setup lang="ts">
// Run detail header: summary tiles + editable model id / note. Writes go
// straight onto the run object (the store's runs watcher persists them via
// PUT /api/runs/:id/annotate).
import { ref, computed, watch, nextTick } from 'vue'
import { Switch, Delete, RefreshRight, Close } from '@element-plus/icons-vue'
import { formatClock, formatDuration, formatStamp, scenarioShort } from '../format'
import { runAvg } from '../avg'
import RunAvgTiles from '../common/RunAvgTiles.vue'
import { useTokenPulseStore, type Run } from '../store'
import { type BenchRow as Row, ctxMarked } from '../api'

const store = useTokenPulseStore()

const props = defineProps<{
  run: Run
  inCompare: boolean
}>()

defineEmits<{
  'toggle-compare': [string]
  'delete-run': [string]
  'recheck-run': [string]
  'recheck-failed': [string]
}>()

// Failed tiers get a run-level entry point: the run header grows a button when
// any point failed (e.g. a hard 400 overflow tier), because a failed tier
// produces no ledger observation and can never converge on its own.
// Re-measure entries open only once the run is over (README 宗旨 #3).
const recheckEnabled = computed(() => !['pending', 'running'].includes(String(props.run.status)))

const failedCount = computed(
  () => ((props.run?.rows || []) as { ok: boolean }[]).filter((r) => !r.ok).length,
)

// The calibration re-measure button mirrors what the table offers: it shows
// only when some tier actually has a re-measure affordance — a failed tier or
// a context-tier deviation/short/overflow (the same condition that lights up
// the row-level ↻). Status-only badges (截断/停) are informational and a
// calibration re-run cannot fix them, so they no longer light the button up.
const needsRecheck = computed(() => {
  const rows = (props.run?.rows || []) as Row[]
  return failedCount.value > 0 || rows.some((r) => ctxMarked(r))
})

const runModelId = ref('')
const runNote = ref('')
const showSaveFlash = ref(false)

// One derivation for the summary tiles, which used to call runAvg() twelve
// times between them — twice per tile, because each tile's own null check
// re-read it.
const selectedAvg = computed(() => (props.run ? runAvg(props.run.rows) : null))

// Built here rather than as a template literal in the markup: vue-tsc does not
// narrow the run through a template literal in an attribute binding, so the
// inline form read providerName on a possibly-undefined value.
const providerLabel = computed(() => {
  const r = props.run
  return r ? `${r.providerName} · ${r.baseUrl}` : ''
})

/** The distinct scenarios the selected run actually measured, derived from its
 *  rows rather than from run.name. The name is a display string that may be
 *  blank, overridden by the user, or (for a multi-scenario run) a comma-joined
 *  blob — none of which can be split back apart reliably. Rows carry one
 *  scenario each, so this is the only source that cannot drift. */
const runScenarios = computed(() => {
  const rows = (props.run?.rows || []) as Row[]
  return [...new Set(rows.map((r) => r.scenario).filter(Boolean))].sort()
})

watch(
  () => props.run,
  (run) => {
    if (run) {
      runModelId.value = run.modelId
      runNote.value = run.note
    }
  },
  { immediate: true },
)

/** Writes the model id to its own column (benchmark_runs.model_id).
 *
 *  This used to write the run's display name instead, so the field labelled
 *  "模型 ID" persisted to a different column than the one it named. The run
 *  title is derived (format.ts runTitleParts) and is not editable here. */
function updateRunModelId() {
  if (!props.run) return
  props.run.modelId = runModelId.value
  flashSaved()
}

function updateRunNote() {
  if (!props.run) return
  props.run.note = runNote.value
  flashSaved()
}

// ===== 属性（meta）编辑 =====
// 整体替换语义：每次变更都赋一个新对象（触发 store 的 deep watch → PUT
// annotate），删到空即清空。键/值候选来自服务端分面，allow-create 兜新词。
const newAttrKey = ref('')
const newAttrValue = ref('')

const attrEntries = computed(() => Object.entries(props.run?.meta || {}))

function valueOptionsFor(key: string): string[] {
  const k = store.metaFacets.keys.find((x) => x.key === key)
  return k ? k.values.map((v) => v.value) : []
}

function addAttr() {
  if (!props.run) return
  const key = newAttrKey.value.trim()
  const value = newAttrValue.value.trim()
  if (!key || !value) return
  props.run.meta = { ...props.run.meta, [key]: value }
  newAttrKey.value = ''
  newAttrValue.value = ''
  flashSaved()
}

function removeAttr(key: string) {
  if (!props.run) return
  const next = { ...props.run.meta }
  delete next[key]
  props.run.meta = next
  flashSaved()
}

function flashSaved() {
  showSaveFlash.value = true
  nextTick(() => {
    setTimeout(() => {
      showSaveFlash.value = false
    }, 2000)
  })
}
</script>

<style scoped>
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

/* ===== 属性编辑器 =====
   已有属性是 chips（键加粗、值正常、悬停出删除叉）；添加行是 键/值/按钮
   三段：键固定宽（候选都是短词），值吃剩余宽度（值可能很长）。 */
.attr-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-bottom: 8px;
}

.attr-chip {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  height: 24px;
  padding: 0 8px;
  border: 1px solid var(--line2);
  border-radius: 4px;
  background: var(--panel2, rgba(255, 255, 255, 0.03));
  font-size: 12px;
  color: var(--ink);
}

.attr-chip b {
  font-family: var(--mono);
  font-weight: 600;
  color: var(--green);
}

.attr-sep {
  margin: 0 2px;
  color: var(--ink3);
}

.attr-del {
  margin-left: 4px;
  font-size: 12px;
  color: var(--ink3);
  cursor: pointer;
}

.attr-del:hover {
  color: var(--red, #f56c6c);
}

.attr-empty {
  font-size: 12px;
  color: var(--ink3);
}

.attr-add {
  display: flex;
  align-items: center;
  gap: 8px;
}

.attr-key-inp {
  width: 150px;
  flex: none;
}

.attr-val-inp {
  flex: 1;
  min-width: 0;
}
</style>
