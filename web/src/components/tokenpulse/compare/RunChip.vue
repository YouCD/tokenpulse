<template>
  <el-tooltip
    :content="note"
    :disabled="!note"
    placement="top"
    popper-class="cmp-chip-pop"
  >
    <el-button
      size="small"
      class="cmp-chip"
      :class="{ 'is-active': active }"
      :style="{ '--c': run.color }"
      @click="emit('toggle')"
    >
      <span class="cc-dot" :style="{ background: run.color }"></span>
      <!-- Model truncates, timestamp never does: the chip used to
           ellipsize the combined "model · stamp" string, which cut the stamp
           mid-digits ("00:0…") — the one part of the label that identifies
           the run. The tag pills (标签 info, kv attributes) stack in the
           middle slot between them in the exact same shape the results
           sidebar uses (.rc2-metas + el-tag success, 2 shown + rest
           collapsed); the note (备注) lives in the hover tooltip. -->
      <span class="cc-body">
        <span class="cc-model">{{ run.modelId }}</span>
        <div v-if="metaChips.shown.length" class="rc2-metas">
          <!-- popper-class carries pointer-events:none (see
               .cmp-chip-pop): an open tag tooltip would otherwise sit under
               the cursor and eat wheel gestures, freezing the panel's
               scroll. -->
          <el-tooltip
            v-for="m in metaChips.shown"
            :key="m.key"
            :content="`${m.key}: ${m.value}`"
            placement="top"
            popper-class="cmp-chip-pop"
          >
            <el-tag size="small" type="success"> {{ m.key }}:{{ m.value }} </el-tag>
          </el-tooltip>
          <el-tooltip
            v-if="metaChips.rest"
            :content="metaChips.restText"
            placement="top"
            popper-class="cmp-chip-pop"
          >
            <el-tag size="small" type="success">+{{ metaChips.rest }}</el-tag>
          </el-tooltip>
        </div>
        <span class="cc-ts">{{ formatStamp(run.createdAt) }}</span>
      </span>
      <el-icon v-if="active"><CircleClose /></el-icon>
    </el-button>
  </el-tooltip>
</template>

<script setup lang="ts">
// One run chip, shared by the compare picker's fixed 已选择 strip and the
// scrollable group sections below it (extracted so the two places can never
// drift apart). Pure presentational: click emits `toggle`, the parent owns
// the selection state.
import { computed } from 'vue'
import { CircleClose } from '@element-plus/icons-vue'
import { formatStamp } from '../format'
import type { Run } from '../store'

const props = defineProps<{
  run: Run
  active: boolean
}>()

const emit = defineEmits<{
  toggle: []
}>()

/** The run's note (备注), trimmed. Rendered in the hover tooltip only — no
 *  time/date line, no tags — so a long note can be read without crowding the
 *  chip face. */
const note = computed(() => (props.run.note || '').trim())

/** Tag pills on the chip's middle slot: at most 2 rendered directly, the
 *  rest collapsed into a +N chip — same recipe as the results sidebar's
 *  .rc2-metas row, so attributes read identically in both views. */
const metaChips = computed(() => {
  const entries = Object.entries(props.run.meta || {})
  const shown = entries.slice(0, 2).map(([key, value]) => ({ key, value }))
  const rest = entries.slice(2)
  return {
    shown,
    rest: rest.length,
    restText: rest.map(([k, v]) => `${k}:${v}`).join('、'),
  }
})
</script>