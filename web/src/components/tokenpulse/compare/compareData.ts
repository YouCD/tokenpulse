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
    label: 'Prefill 速度',
    unit: 'tok/s',
    better: 'high',
    fmt: (v: number) => formatTps(v),
  },
  decTps: { label: 'Decode 速度', unit: 'tok/s', better: 'high', fmt: (v: number) => formatTps(v) },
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
        // Rebuilt through runTitleParts rather than appended to run.name, which
        // lists every scenario at once ("… · 写作 · 开发 · 12/10 11:02") —
        // appending would read "… · 12/10 11:02 · 写作". Same shape as the
        // single-scenario branch, and the timestamp is what separates two runs
        // of the same model and scenario instead of collapsing them to "· 2".
        name: runTitleParts(run.modelId, [sc], run.createdAt),
        color: run.color,
        rows: rows.filter((r) => r.scenario === sc),
      })
    }
  }
  return out
}

/** Whether any compared run carries more than one scenario. Drives the conditional
 *  场景 column: a single-scenario comparison would otherwise show a column of
 *  identical values, which is noise. */
export function isMultiScenario(compareRuns: Run[]): boolean {
  return compareRuns.some((r) => {
    const set = new Set((r.rows as Row[]).map((x) => x.scenario).filter(Boolean))
    return set.size > 1
  })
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

export type Cell = { entry: CmpEntry; v: number | null; text: string; best?: boolean }

export interface OverallRow {
  key: string
  label: string
  unit: string
  color: string
  better: 'high' | 'low' | 'none'
  cells: Cell[]
}

export function buildOverallTable(entries: CmpEntry[]): OverallRow[] {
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
      unit: 's',
      color: 'var(--amber)',
      better: 'low',
      fmt: (v) => formatDuration(v),
      get: (o) => o.ttft,
    },
    {
      key: 'pfillTps',
      label: 'Prefill 速度',
      unit: 'tok/s',
      color: 'var(--magenta)',
      better: 'high',
      fmt: formatTps,
      get: (o) => o.pfillTps,
    },
    {
      key: 'decTps',
      label: 'Decode 速度',
      unit: 'tok/s',
      color: 'var(--green)',
      better: 'high',
      fmt: formatTps,
      get: (o) => o.decTps,
    },
    {
      key: 'dec',
      label: 'Decode 耗时',
      unit: 's',
      color: 'var(--blue)',
      better: 'low',
      fmt: (v) => formatDuration(v),
      get: (o) => o.dec,
    },
    {
      key: 'out',
      label: '输出 Tokens',
      unit: 'tok',
      color: 'var(--cyan)',
      better: 'none',
      fmt: formatInt,
      get: (o) => o.out,
    },
    {
      key: 'total',
      label: '总耗时',
      unit: 's',
      color: 'var(--amber)',
      better: 'low',
      fmt: (v) => formatDuration(v),
      get: (o) => o.total,
    },
    {
      key: 'okRate',
      label: '成功率',
      unit: '%',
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
  ]
  return defs.map((d) => {
    const cells: Cell[] = entries.map((entry) => {
      const o = overallOf(entry.rows)
      if (d.key === 'okText') return { entry, v: null, text: o.okText }
      const v = d.get(o)
      return { entry, v, text: v == null ? '—' : d.fmt(v) }
    })
    let best: number | null = null
    if (d.better !== 'none') {
      const vals = cells.map((c) => c.v).filter((v): v is number => v != null)
      if (vals.length) best = d.better === 'high' ? Math.max(...vals) : Math.min(...vals)
    }
    if (best != null)
      cells.forEach((c) => {
        c.best = c.v !== null && Math.abs(c.v - best!) < 1e-9
      })
    return { ...d, cells }
  })
}

export interface LengthRow {
  len: number | null
  cells: Cell[]
}

export function buildLengthTable(entries: CmpEntry[], metric: string): LengthRow[] {
  const lens = [
    ...new Set(entries.flatMap((e) => e.rows.map((x) => x.len))),
  ].sort((a, b) => a - b)
  const build = (len: number | null): LengthRow => {
    const cells: Cell[] = entries.map((entry) => {
      // Filtered within one scenario's rows, so a split run's 写作 and 开发
      // rows can never land in the same cell.
      const rows = entry.rows.filter((r) => r.ok && (len == null || r.len === len))
      if (!rows.length) return { entry, v: null, text: '—' }
      const v = rows.reduce((s, r) => s + (r as any)[metric], 0) / rows.length
      const text = metric === 'ttft' || metric === 'total' ? (v / 1000).toFixed(2) : formatTps(v)
      return { entry, v, text }
    })
    const better = metric === 'ttft' || metric === 'total' ? 'low' : 'high'
    let best: number | null = null
    const vals = cells.map((c) => c.v).filter((v): v is number => v != null)
    if (vals.length) best = better === 'high' ? Math.max(...vals) : Math.min(...vals)
    if (best != null)
      cells.forEach((c) => {
        c.best = c.v !== null && Math.abs(c.v - best!) < 1e-9
      })
    return { len, cells }
  }
  return [...lens.map(build), build(null)]
}