// Shared formatters for the tokenpulse UI.
//
// UNIT CONTRACT: all backend durations are in MILLISECONDS
// (ttft_ms / decode_window_ms / total_ms / elapsed_ms).
// Speeds are tokens per second (prefill_tok_s / decode_tok_s).

// CONTEXT_LENGTHS is the single source of truth for the context-tier
// checkbox list shown in BenchView. Any selection value outside this list
// is a "ghost" (invisible, uncheckable) and must not be sent to the backend.
export const CONTEXT_LENGTHS = [4096, 8192, 16384, 32768, 65536, 131072, 262144, 524288, 1048576]

export function isValidLength(len: number): boolean {
  return CONTEXT_LENGTHS.includes(len)
}

// SCENARIOS is the single source of truth for the scenario checkbox list in
// BenchView. The ids must match buildMessages() in internal/bench/matrix.go:
// that function silently falls back to "creative" for any id it does not know,
// so a typo here would render one label in the UI while sending a different
// prompt to the model. Add a backend scenario before offering it here.
export const SCENARIOS: Array<{ id: string; label: string }> = [
  { id: 'creative', label: '写作' },
  { id: 'code', label: '开发' },
]

export function isValidScenario(id: string): boolean {
  return SCENARIOS.some((s) => s.id === id)
}

// Compact scenario label for table cells, where the full SCENARIOS label
// (写作 / 开发) is too wide. Unknown ids fall through to the raw id
// rather than to a placeholder: an unrecognised value means the backend ran a
// prompt this UI has never seen, and showing the raw id is the honest outcome.
export function scenarioShort(id: string): string {
  if (id === 'creative') return '写作'
  if (id === 'code') return '开发'
  return id || '—'
}

// toCsv renders rows as CSV text. Quoting is not optional decoration here:
// the cells are built with formatTps/formatInt, which insert thousands
// separators, so an unquoted "4,080" splits into two fields and shifts every
// later column in the row. Run and model names can contain commas too.
// Per RFC 4180 a literal quote is escaped by doubling it.
export function toCsv(rows: Array<Array<string | number>>): string {
  const cell = (v: string | number): string => {
    const s = String(v)
    return /[",\r\n]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s
  }
  return rows.map((row) => row.map(cell).join(',')).join('\n')
}

/**
 * formatStampShort renders an epoch-milliseconds timestamp as "MM/DD HH:mm:ss".
 *
 * Shared because the run title is built from it (App.vue) while the run list
 * shows the same instant beside each name — two different renderings of one
 * timestamp would make the title look inconsistent with the row under it.
 *
 * The seconds are not decoration. Two runs of the same model and scenario are
 * the normal case here, and they can start seconds apart; at minute resolution
 * their titles come out byte-identical and the comparison chart falls back to
 * de-duplicating them as "· 2", which is the exact problem the timestamp was
 * added to solve.
 */
export function formatStampShort(ts: number): string {
  const d = new Date(ts)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${p(d.getMonth() + 1)}/${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(
    d.getSeconds(),
  )}`
}

/**
 * Time face ("HH:mm:ss") of an epoch-milliseconds timestamp: the sidebar
 * card drops the date part while a status badge sits in the title row's
 * right cluster, but keeps the wall-clock instant — same-day runs are still
 * told apart by it, and the full stamp stays in the title tooltip.
 */
export function formatStampTime(ts: number): string {
  const d = new Date(ts)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}

/** Clock face (HH:MM:SS local) for a Unix-seconds timestamp: scenario spans
 *  read as a wall-clock window ("21:33:05 → 21:34:12"), not a full stamp.
 *  0 renders as an em dash so missing timestamps stay visible as missing. */
export function formatClock(unixSec: number): string {
  if (!unixSec) return '—'
  const d = new Date(unixSec * 1000)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`
}

/**
 * runTitleParts builds a run's display name from its pieces.
 *
 * Both the run list (all of a run's scenarios at once) and the comparison
 * chart (one scenario per series, because a dual-scenario run is split into
 * two columns) go through here, so a series name always has the same shape as
 * the run it came from.
 *
 * The timestamp is what keeps two runs of the same model and scenario apart,
 * which is the normal case for a benchmarking tool — you re-run after changing
 * a flag. Without it the chart de-duplicates identical series names as "· 2",
 * which says nothing about which line is which.
 */
export function runTitleParts(modelId: string, scenarios: string[], createdAt: number): string {
  const parts = [modelId, ...scenarios.map(scenarioShort), formatStampShort(createdAt)].filter(
    Boolean,
  )
  return parts.join(' · ')
}

/**
 * runTitleParts is the single title builder. The run list feeds it an empty
 * scenario list — scenarios render as tags on the card's metrics row instead —
 * while the comparison chart splits a dual-scenario run into one series per
 * scenario and passes that scenario in.
 */

// formatDuration renders a millisecond duration with a human-friendly unit:
//   < 1ms    → 2 decimals, e.g. "0.45ms"
//   < 100ms  → 1 decimal,  e.g. "12.3ms"
//   < 1s     → integer,    e.g. "270ms"
//   < 10s    → 2 decimals, e.g. "1.92s"
//   < 60s    → 1 decimal,  e.g. "12.5s"
//   ≥ 60s    → minutes,    e.g. "1.5min"
export function formatDuration(ms: number | null | undefined): string {
  if (ms == null) return '—'
  if (ms < 1) return ms.toFixed(2) + 'ms'
  if (ms < 1000) return (ms < 100 ? ms.toFixed(1) : String(Math.round(ms))) + 'ms'
  if (ms < 60000) return (ms / 1000).toFixed(ms < 10000 ? 2 : 1) + 's'
  return (ms / 60000).toFixed(1) + 'min'
}

export function formatInt(n: number): string {
  return Math.round(n).toLocaleString('en-US')
}

// Throughput is quoted at one decimal below 1000 tok/s and grouped with
// thousands separators above it, where the decimals stop carrying information.
export function formatTps(v: number): string {
  if (v == null) return '—'
  return v >= 1000 ? formatInt(v) : v.toFixed(1)
}

export function formatPct(v: number): string {
  if (v == null) return '—'
  return v.toFixed(1) + '%'
}

/** Compact context-tier label: 4096 → "4k". Shared by every view that lists
 *  context lengths (bench chips, results tabs/tables, compare tables) so the
 *  same tier never renders two ways on screen at once. */
export function formatLength(n: number): string {
  return n >= 1024 ? n / 1024 + 'k' : '' + n
}

/** Full timestamp "YYYY/MM/DD HH:mm:ss" for tooltips and detail headers.
 *  Same shape as formatStampShort plus the year — kept separate because the
 *  run list shows the short form beside the title. */
export function formatStamp(ts: number): string {
  const d = new Date(ts)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}/${p(d.getMonth() + 1)}/${p(d.getDate())} ${p(d.getHours())}:${p(
    d.getMinutes(),
  )}:${p(d.getSeconds())}`
}
