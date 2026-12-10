import type { BenchRow } from './api'

/** Aggregated figures over the successful points of a run.
 *
 *  Pulled out of ResultsView so the summary tiles and the inline figures in the
 *  detail table read the same numbers from one implementation instead of each
 *  re-deriving a mean. */
export interface RunAvg {
  /** Successful points. */
  n: number
  /** All points, including failures — the denominator for `rate`. */
  total: number
  ttft: number
  prefill: number
  pfillTps: number
  dec: number
  decTps: number
  out: number
  totalMs: number
  sumOut: number
  /** Success rate in percent. */
  rate: number
}

/** Keys of BenchRow that are meaningful to average. `total` is exposed as
 *  `totalMs`, which is why the average helper is typed against BenchRow rather
 *  than RunAvg. */
type MeanableKey = 'ttft' | 'prefill' | 'pfillTps' | 'dec' | 'decTps' | 'out' | 'total'

/** Averages a run's successful rows, or returns null when none succeeded.
 *
 *  Null rather than zeros: a mean over zero samples is meaningless, and callers
 *  render "—" for it. Returning 0 would let `avg.ttft ? … : '—'` read as "no
 *  data" only by accident, since 0 is falsy. */
export function runAvg(rows: BenchRow[]): RunAvg | null {
  const ok = rows.filter((r) => r.ok)
  if (!ok.length) return null

  const m = (k: MeanableKey) => ok.reduce((a, r) => a + r[k], 0) / ok.length

  return {
    n: ok.length,
    total: rows.length,
    ttft: m('ttft'),
    prefill: m('prefill'),
    pfillTps: m('pfillTps'),
    dec: m('dec'),
    decTps: m('decTps'),
    out: m('out'),
    totalMs: m('total'),
    sumOut: ok.reduce((a, r) => a + r.out, 0),
    rate: (ok.length / rows.length) * 100,
  }
}
