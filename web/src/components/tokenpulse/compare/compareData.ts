// Comparison data model: series splitting, overall table, and per-length
// table. Extracted from CompareView.vue; pure functions over rows so both the
// tables panel and the chart panel share one derivation.
//
// UNITS: backend durations are milliseconds; the tables and chart convert to
// seconds for display (s) while speeds stay tokens per second.
import { formatDuration, formatInt, formatTps, runTitleParts } from '../format'
import type { Run } from '../store'
import type { BenchRow as Row } from '../api'

/** One comparable column. A run that ticked several scenarios is split into one
 *  entry per scenario: the backend emits a point per (model, scenario, ctx,
 *  conc, rep), so averaging a multi-scenario run's rows by ctx alone would
 *  blend 写作 and 开发 into a single number with nothing on screen to say so.
 *  `key` stays unique across the split; `run` still points at the real run so
 *  the annotation cards can keep binding to it. */
export interface CmpEntry {
  key: string
  run: Run
  name: string
  color: string
  rows: Row[]
}

/** Metric metadata for the chart tooltip. */
export const METRICS: Record<
  string,
  { label: string; unit: string; better: 'low' | 'high' | 'none'; fmt: (v: number) => string }
> = {
  ttft: { label: 'TTFT', unit: '', better: 'low', fmt: (v: number) => formatDuration(v) },
  pfillTps: {
    label: 'Prefill',
    unit: 'tok/s',
    better: 'high',
    fmt: (v: number) => formatTps(v),
  },
  decTps: { label: 'Decode', unit: 'tok/s', better: 'high', fmt: (v: number) => formatTps(v) },
  dec: { label: 'Decode 耗时', unit: '', better: 'low', fmt: (v: number) => formatDuration(v) },
  out: { label: '输出 Tokens', unit: 'tok', better: 'none', fmt: (v: number) => formatInt(v) },
  total: { label: '总耗时', unit: '', better: 'low', fmt: (v: number) => formatDuration(v) },
}

export function buildCmpSeries(compareRuns: Run[]): CmpEntry[] {
  const out: CmpEntry[] = []
  for (const run of compareRuns) {
    const rows = (run.rows || []) as Row[]
    const scens = [...new Set(rows.map((r) => r.scenario).filter(Boolean))].sort()
    if (scens.length <= 1) {
      // Single scenario: keep the run's own name, one column, unchanged.
      out.push({ key: run.id, run, name: run.name, color: run.color, rows })
      continue
    }
    for (const sc of scens) {
      out.push({
        key: `${run.id}::${sc}`,
        run,
        // No scenario in the display name: the compare view's scenario switch
        // always scopes every table/chart to one scenario, so "· 写作" in the
        // column headers was redundant (the whole screen already says 写作).
        // Same shape as the single-scenario branch and run.name; the timestamp
        // is what separates two runs of the same model instead of collapsing
        // them to "· 2".
        name: runTitleParts(run.modelId, [], run.createdAt),
        color: run.color,
        rows: rows.filter((r) => r.scenario === sc),
      })
    }
  }
  return out
}

export function overallOf(rows: Row[]) {
  const ok = rows.filter((r) => r.ok)
  const avg = (f: (r: Row) => number) =>
    ok.length ? ok.reduce((s, r) => s + f(r), 0) / ok.length : null
  return {
    ttft: avg((r) => r.ttft),
    pfillTps: avg((r) => r.pfillTps),
    decTps: avg((r) => r.decTps),
    dec: avg((r) => r.dec),
    out: avg((r) => r.out),
    total: avg((r) => r.total),
    okRate: rows.length ? (ok.length / rows.length) * 100 : null,
    okText: `${ok.length}/${rows.length}`,
  }
}

export interface OverallCell {
  key: string
  v: number | null
  text: string
  best?: boolean
}

export interface OverallRow {
  entry: CmpEntry
  cells: OverallCell[]
}

export interface OverallPivot {
  /** Metric definitions forming the columns (label/unit/color/better). */
  defs: Array<{
    key: string
    label: string
    unit: string
    color: string
    better: 'high' | 'low' | 'none'
  }>
  rows: OverallRow[]
}

/** Overall-metrics pivot, transposed against the old layout (user's pick):
 *  one row per run, one column per metric. Best highlighting runs down each
 *  metric column across the runs — same "best for this metric" semantics as
 *  before, now vertical. */
export function buildOverallPivot(entries: CmpEntry[]): OverallPivot {
  const defs: Array<{
    key: string
    label: string
    unit: string
    color: string
    better: 'high' | 'low' | 'none'
    fmt: (v: number) => string
    get: (o: ReturnType<typeof overallOf>) => number | null
  }> = [
    {
      key: 'ttft',
      label: 'TTFT',
      unit: '',
      color: 'var(--amber)',
      better: 'low',
      fmt: (v) => formatDuration(v),
      get: (o) => o.ttft,
    },
    {
      key: 'pfillTps',
      label: 'Prefill',
      unit: 'tok/s',
      color: 'var(--magenta)',
      better: 'high',
      fmt: formatTps,
      get: (o) => o.pfillTps,
    },
    {
      key: 'decTps',
      label: 'Decode',
      unit: 'tok/s',
      color: 'var(--green)',
      better: 'high',
      fmt: formatTps,
      get: (o) => o.decTps,
    },
    {
      key: 'dec',
      label: 'Decode 耗时',
      unit: '',
      color: 'var(--blue)',
      better: 'low',
      fmt: (v) => formatDuration(v),
      get: (o) => o.dec,
    },
    {
      key: 'total',
      label: '总耗时',
      unit: '',
      color: 'var(--amber)',
      better: 'low',
      fmt: (v) => formatDuration(v),
      get: (o) => o.total,
    },
    {
      key: 'okRate',
      label: '成功率',
      unit: '',
      color: 'var(--green)',
      better: 'high',
      fmt: (v) => v.toFixed(1) + '%',
      get: (o) => o.okRate,
    },
    {
      key: 'okText',
      label: '有效请求',
      unit: '',
      color: 'var(--dim)',
      better: 'none',
      fmt: () => '',
      get: () => null,
    },
    {
      key: 'out',
      label: '输出',
      unit: '',
      color: 'var(--cyan)',
      better: 'none',
      fmt: formatInt,
      get: (o) => o.out,
    },
  ]
  const rows: OverallRow[] = entries.map((entry) => {
    const o = overallOf(entry.rows)
    const cells: OverallCell[] = defs.map((d) => {
      if (d.key === 'okText') return { key: d.key, v: null, text: o.okText }
      const v = d.get(o)
      return { key: d.key, v, text: v == null ? '—' : d.fmt(v) }
    })
    return { entry, cells }
  })
  defs.forEach((d, di) => {
    if (d.better === 'none') return
    const vals = rows.map((r) => r.cells[di].v).filter((v): v is number => v != null)
    if (!vals.length) return
    const best = d.better === 'high' ? Math.max(...vals) : Math.min(...vals)
    rows.forEach((r) => {
      const c = r.cells[di]
      c.best = c.v !== null && Math.abs(c.v - best) < 1e-9
    })
  })
  return {
    defs: defs.map(({ key, label, unit, color, better }) => ({ key, label, unit, color, better })),
    rows,
  }
}

export interface LengthCell {
  len: number | null
  v: number | null
  text: string
  best?: boolean
}

export interface LengthRow {
  entry: CmpEntry
  cells: LengthCell[]
}

export interface LengthPivot {
  /** Context lengths forming the columns, sorted ascending; the trailing
   *  平均 column (len === null) is implicit in every row's last cell. */
  lens: number[]
  rows: LengthRow[]
}

/** Per-length pivot, transposed against the old layout (user's pick): one
 *  row per run, one column per context length plus a trailing 平均 column.
 *  Best highlighting runs down each length column across the runs — same
 *  "best for this length" semantics as before, now vertical. */
export function buildLengthPivot(entries: CmpEntry[], metric: string): LengthPivot {
  const lens = [...new Set(entries.flatMap((e) => e.rows.map((x) => x.len)))].sort((a, b) => a - b)
  const cols: Array<number | null> = [...lens, null]
  const better = metric === 'ttft' || metric === 'total' ? 'low' : 'high'
  const rows: LengthRow[] = entries.map((entry) => {
    const cells: LengthCell[] = cols.map((len) => {
      // Filtered within one scenario's rows, so a split run's 写作 and 开发
      // rows can never land in the same cell.
      const rs = entry.rows.filter((r) => r.ok && (len == null || r.len === len))
      if (!rs.length) return { len, v: null, text: '—' }
      const v = rs.reduce((s, r) => s + (r as any)[metric], 0) / rs.length
      const text = metric === 'ttft' || metric === 'total' ? (v / 1000).toFixed(2) : formatTps(v)
      return { len, v, text }
    })
    return { entry, cells }
  })
  cols.forEach((_len, ci) => {
    const vals = rows.map((r) => r.cells[ci].v).filter((v): v is number => v != null)
    if (!vals.length) return
    const best = better === 'high' ? Math.max(...vals) : Math.min(...vals)
    rows.forEach((r) => {
      const c = r.cells[ci]
      c.best = c.v !== null && Math.abs(c.v - best) < 1e-9
    })
  })
  return { lens, rows }
}
