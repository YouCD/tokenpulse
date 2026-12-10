<template>
  <div class="sum-tiles">
    <div v-for="t in tiles" :key="t.label" class="tile" :style="{ '--c': t.color }">
      <div class="tile-l">
        <el-tooltip :content="t.label" placement="top">
          <span class="tile-label">{{ t.label }}</span>
        </el-tooltip>
      </div>
      <div class="tile-v">
        <span>{{ t.value }}</span>
        <span v-if="t.unit" class="unit">{{ t.unit }}</span>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { RunAvg } from '../avg'
import { formatDuration, formatInt, formatPct, formatTps } from '../format'

/** The run's summary tiles.
 *
 *  Takes the already-computed average rather than a Run so there is exactly one
 *  place that derives it — the tiles used to call getRunAvg() twelve times
 *  between them, once per tile per operand of its own null check.
 *
 *  Presentational on purpose: `avg` is null when no point succeeded, and every
 *  tile renders "—" for it. */
const props = defineProps<{
  avg: RunAvg | null
}>()

/** One tile. `value` is pre-formatted so the colour/label/unit table below stays
 *  declarative instead of interleaving template expressions. */
interface Tile {
  label: string
  value: string
  unit?: string
  color: string
}

const tiles = computed<Tile[]>(() => {
  const a = props.avg
  const dash = '—'
  // Each tile tests its own value for truthiness rather than for null, so a
  // genuine 0 renders as "—" too. Kept as-is from the markup this replaced;
  // changing it would alter what users read without being asked to.
  return [
    { label: '平均 TTFT', value: a?.ttft ? formatDuration(a.ttft) : dash, color: 'var(--amber)' },
    {
      label: '平均 Prefill',
      value: a?.pfillTps ? formatTps(a.pfillTps) : dash,
      unit: 'tok/s',
      color: 'var(--magenta)',
    },
    {
      label: '平均 Decode',
      value: a?.decTps ? formatTps(a.decTps) : dash,
      unit: 'tok/s',
      color: 'var(--green)',
    },
    {
      label: '平均 Decode 耗时',
      value: a?.dec ? formatDuration(a.dec) : dash,
      color: 'var(--blue)',
    },
    {
      label: '总输出',
      value: a?.sumOut ? formatInt(a.sumOut) : dash,
      unit: 'tok',
      color: 'var(--cyan)',
    },
    { label: '成功率', value: a?.rate ? formatPct(a.rate) : dash, color: 'var(--teal)' },
  ]
})
</script>

<style scoped>
/* .tile-l is a flex row, and it has to stay one: BenchView puts a colour dot in
   front of its labels, which is what the gap and align-items there are for, so
   turning it into a block just for this component would break those.

   An ellipsis also needs the text inside a real element — a bare text node in a
   flex container becomes an anonymous flex item, which cannot carry overflow, so
   text-overflow would silently do nothing. Hence the span.

   min-width: 0 is the part that actually truncates. A flex item defaults to
   min-width: auto, meaning never narrower than its content; left alone the label
   widens the tile instead of being cut off. */
.tile-label {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
