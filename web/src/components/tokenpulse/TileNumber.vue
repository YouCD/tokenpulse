<template>
  <CountTo
    v-if="value != null"
    :start-val="prev"
    :end-val="value"
    :decimals="decimals"
    :separator="separator"
    :duration="duration"
  />
  <span v-else>—</span>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { CountTo } from 'vue3-count-to'

const props = withDefaults(
  defineProps<{
    value: number | null
    decimals?: number
    separator?: string
    duration?: number
    resetKey?: string
  }>(),
  { decimals: 0, separator: ',', duration: 700, resetKey: '' },
)

// CountTo restarts the animation from start-val whenever end-val changes,
// so we feed it the previous value to get a "roll from old to new" effect
// instead of always counting up from 0.
// When resetKey changes the display scale is considered incompatible
// (e.g. ms → s) and we snap instead of animating across units.
const prev = ref(props.value ?? 0)
let lastKey = props.resetKey
watch(
  () => props.value,
  (nv, ov) => {
    if (props.resetKey !== lastKey) {
      lastKey = props.resetKey
      prev.value = nv ?? 0
    } else {
      prev.value = ov ?? 0
    }
  },
)
</script>
