// Cell-level caliber tooltips shared by every results table (RecordsPanel,
// ContextBrowserPanel, …). The 口径 (caliber) explanations live in the column
// headers; these quote the row's own numbers so a reading can be cross-checked
// against its gross counterpart without leaving the table.
//
// Unit contract: durations on BenchRow are milliseconds, speeds tok/s.
import type { BenchRow } from './api'
import { formatDuration, formatTps } from './format'

/** Prefill 速度格悬浮：净口径已扣的 RTT 与毛口径对照。 */
export function preCaliberTip(row: BenchRow): string {
  if (row.pfillNetTps && row.rttMs) {
    return `净口径：已扣网络往返 ${Math.round(row.rttMs)}ms（毛值 ${formatTps(row.pfillTps)} tok/s）`
  }
  return '毛口径：prompt tokens ÷ TTFT（RTT 基线未测得，无净值）'
}

/** Decode 净速格悬浮：校正说明 + 毛值对照。 */
export function decNetTip(row: BenchRow): string {
  const base =
    '净口径：completion tokens ÷ 空窗校正窗口（>1s 空窗逐段封顶，剔除传输/调度停滞拖尾）'
  if (!row.decTpsAdj) return `${base}；旧存档无净口径字段，暂以均口径回退`
  if (row.gapCorrected) {
    return `${base}；均口径 ${formatTps(row.decTps)} tok/s（已扣最长 ${formatDuration(row.maxGapMs)} 空窗）`
  }
  return `${base}；空窗未超过 1s 校正门限，净/均口径一致`
}

/** 停滞徽标悬浮：两档门限科普 + 本行实测。 */
export function stallTip(row: BenchRow): string {
  return (
    `decode 中途停滞 ${row.stallCount} 次，累计 ${formatDuration(row.stallMs)}（最长空窗 ${formatDuration(row.maxGapMs)}）。` +
    '两档门限：≥0.5s 记为停滞（只标注留痕、不改读数）；>1s 空窗的超出部分在净口径中封顶扣除'
  )
}