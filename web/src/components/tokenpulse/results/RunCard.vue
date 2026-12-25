<template>
  <div
    class="runcard"
    :class="{ on: selected, 'is-dragging': dragging }"
    :style="{ '--rc': run.color }"
    :data-run-id="run.id"
    @click="emit('select', run.id)"
  >
    <el-row class="rc-row" align="middle" :gutter="8">
      <!-- Left rail: drag grip above the bulk checkbox, stacked vertically
           so neither crowds the model id row. -->
      <el-col :span="2" class="rc-left-col">
        <el-tooltip
          content="拖到分区头换组 — 拖动时其余分组自动折叠"
          placement="top"
          popper-class="drag-handle-pop"
        >
          <!-- Six-dot grip (inline SVG): the EP Rank icon reads as a
               crosshair at this size, not a drag handle. -->
          <svg
            class="drag-handle"
            width="10"
            height="16"
            viewBox="0 0 10 16"
            @pointerdown="emit('drag-start', run.id, $event)"
            @click.stop
          >
            <circle cx="2.6" cy="2.6" r="1.5" fill="currentColor" />
            <circle cx="7.4" cy="2.6" r="1.5" fill="currentColor" />
            <circle cx="2.6" cy="8" r="1.5" fill="currentColor" />
            <circle cx="7.4" cy="8" r="1.5" fill="currentColor" />
            <circle cx="2.6" cy="13.4" r="1.5" fill="currentColor" />
            <circle cx="7.4" cy="13.4" r="1.5" fill="currentColor" />
          </svg>
        </el-tooltip>
        <el-checkbox
          :model-value="checked"
          @click.stop
          @change="emit('update:checked', !!$event)"
          class="cbx"
        />
      </el-col>
      <el-col :span="22" class="rc-right-col">
        <!-- Row 1: the model id owns the whole line. Time, badge and the
             action rows sit below so none of them competes with the id for
             width (the id is what users scan the list by). -->
        <el-row class="rc2-top" justify="space-between" align="middle">
          <el-col :span="24" class="rc-name-col">
            <!-- No hover bubble on the name: the id is already fully visible
                 on the card, the tooltip only added noise. -->
            <span class="rc2-name"><span class="rc2-mid">{{ run.modelId }}</span></span>
          </el-col>
        </el-row>
        <!-- Row 2: timestamp left; status badge then scenario chips on the
             right (badge ahead of the chips, same 18px chip rhythm). run
             级重测入口已移除：重测一律从表内行级 ↻ / 重测失败档按钮发起。
             属性 chips 不挤这一行，见下面的独立 .rc2-metas 行。
             The stamp keeps the full date+time face for every status: the
             badge lives in this row now, so it no longer squeezes the stamp
             out of the title row. -->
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
                run.status === 'cancelled' ? '已取消' : run.status === 'running' ? '运行中' : '失败'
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
        <!-- Row 3: metrics on the left, export/delete cluster pinned to the
             right edge. The status badge lives in the title row, so this
             row never splits. -->
        <el-row class="rc2-stats" justify="space-between" align="middle">
          <el-col :span="16" class="rc-metrics-col">
            <el-tooltip
              content="Decode 平均速度：该组所有成功测点 decode 阶段平均吞吐（tokens/s）"
              placement="top"
            >
              <span class="rc2-stat">
                <span style="color: var(--green)">
                  <b>{{ getRunAvg(run)?.decTps ? formatTps(getRunAvg(run)!.decTps) : '—' }}</b>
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
                  <b>{{ getRunAvg(run)?.pfillTps ? formatTps(getRunAvg(run)!.pfillTps) : '—' }}</b>
                  t/s
                </span>
              </span>
            </el-tooltip>
          </el-col>
          <el-col :span="8" class="rc-del-col">
            <!-- Export keeps its hint (the CSV action is less obvious than
                 the trash icon); delete stays bare. -->
            <el-tooltip content="导出这组数据为 CSV" placement="top">
              <el-button class="rc-exp" size="small" text @click.stop="emit('export-run', run.id)">
                <el-icon><Download /></el-icon>
              </el-button>
            </el-tooltip>
            <el-button class="rc-del" size="small" text @click.stop="emit('delete-run', run.id)">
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
</template>

<script setup lang="ts">
import { Delete, Download } from '@element-plus/icons-vue'
import { formatStampShort, formatTps, scenarioShort } from '../format'
import { runAvg, type RunAvg } from '../avg'
import type { Run } from '../store'

defineProps<{
  run: Run
  /** Bulk-selection state of this card (parent's runBulkSelection map). */
  checked: boolean
  /** This card is the one being dragged (source card hides while dragging). */
  dragging: boolean
  /** This card is the currently selected run. */
  selected: boolean
}>()

const emit = defineEmits<{
  'update:checked': [boolean]
  select: [string]
  'drag-start': [string, PointerEvent]
  'export-run': [string]
  'delete-run': [string]
}>()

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

// ===== Attribute (meta) chips =====
// 卡片上的属性 chips：最多直出 2 个，其余折叠进 +N。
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
</script>
