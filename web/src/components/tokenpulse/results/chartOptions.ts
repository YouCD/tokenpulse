// Chart option builders for the results 按上下文长度浏览 panel. Extracted
// from ResultsView.vue so the panel component owns layout/state only.
//
// UNITS: backend durations are milliseconds; the TTFT/耗时 series convert to
// seconds for the y-axis while the tooltip keeps the raw label.
import { cssVar, chartTooltipStyle } from '../../../theme'

/** Resolve a CSS color var into an "r,g,b" string for rgba() gradients. */
export function cssVarRGB(name: string, fallback: string): string {
  const v = cssVar(name, fallback).trim()
  const m = v.match(/^#([0-9a-f]{6})$/i)
  if (!m) return fallback
  const h = m[1]
  return [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16)).join(',')
}

export interface LenAvg {
  len: number
  decTps: number
  ttft: number
  pfillTps: number
  dec: number
}

/** Left chart: TTFT (amber, left axis S) + PREFILL tok/s (magenta dashed, right axis). */
export function buildTtftOption(byLen: LenAvg[], formatLength: (n: number) => string) {
  const xs = byLen.map((a) => formatLength(a.len))
  const dim = cssVar('--dim', '#8fa3c8')
  const amberC = cssVar('--amber', '#fbbf24')
  const magentaC = cssVar('--magenta', '#e879f9')
  const axisLabel = { color: dim, fontFamily: 'JetBrains Mono, monospace', fontSize: 10 }
  const splitLine = { lineStyle: { color: cssVar('--soft-line', 'rgba(28,42,69,.55)') } }
  // ECharts built-in title: the chart name renders inside the canvas now
  // (title row on top, legend directly below it).
  const mkTitle = (text: string) => ({
    text,
    left: 0,
    top: 0,
    textStyle: {
      color: cssVar('--ink', '#e9f1ff'),
      fontFamily: 'Space Grotesk, Noto Sans SC, sans-serif',
      fontSize: 12.5,
      fontWeight: 700,
    },
  })
  // ECharts built-in legend: circle markers matching the series symbols,
  // mono 10px dim text — replaces the hand-rolled HTML legend row.
  const legend = {
    top: 24,
    left: 0,
    icon: 'circle',
    itemWidth: 8,
    itemHeight: 8,
    itemGap: 18,
    textStyle: { color: dim, fontFamily: 'JetBrains Mono, monospace', fontSize: 10 },
  }
  const xAxis = {
    type: 'category' as const,
    data: xs,
    name: '上下文长度（tokens）',
    // Centered under the axis: at nameLocation 'end' the name sat on the
    // tick-label row and collided with the last label (256k).
    nameLocation: 'middle' as const,
    nameGap: 30,
    nameTextStyle: { color: dim, fontSize: 10 },
    axisLine: { lineStyle: { color: cssVar('--line', '#1c2a45') } },
    axisLabel,
    splitLine: { show: false },
  }
  const mkY = (name: string) => ({
    type: 'value' as const,
    name,
    nameTextStyle: { color: dim, fontSize: 10 },
    axisLine: { lineStyle: { color: cssVar('--line', '#1c2a45') } },
    axisLabel,
    splitLine,
  })
  const mkArea = (rgb: string) => ({
    color: {
      type: 'linear',
      x: 0,
      y: 0,
      x2: 0,
      y2: 1,
      colorStops: [
        { offset: 0, color: `rgba(${rgb},.22)` },
        { offset: 1, color: `rgba(${rgb},0)` },
      ],
    },
  })

  return {
    backgroundColor: 'transparent',
    grid: { left: 50, right: 74, top: 82, bottom: 52 },
    title: mkTitle('TTFT & PREFILL 吞吐'),
    tooltip: { trigger: 'axis', ...chartTooltipStyle() },
    legend,
    xAxis,
    yAxis: [mkY('S'), { ...mkY('TOK/S'), splitLine: { show: false } }],
    series: [
      {
        name: 'TTFT',
        type: 'line',
        yAxisIndex: 0,
        data: byLen.map((a) => +(a.ttft / 1000).toFixed(3)),
        symbol: 'circle',
        symbolSize: 7,
        // Units on the hover readout: the default formatter shows a bare
        // number, which is ambiguous between the two y-axes (s vs tok/s).
        tooltip: { valueFormatter: (v: number) => (v == null ? '—' : `${v} s`) },
        itemStyle: { color: amberC },
        lineStyle: { color: amberC, width: 2 },
        areaStyle: mkArea(cssVarRGB('--amber', '251,191,36')),
      },
      {
        name: 'PREFILL',
        type: 'line',
        yAxisIndex: 1,
        data: byLen.map((a) => Math.round(a.pfillTps)),
        symbol: 'circle',
        symbolSize: 7,
        tooltip: { valueFormatter: (v: number) => (v == null ? '—' : `${v} tok/s`) },
        itemStyle: { color: magentaC },
        lineStyle: { color: magentaC, width: 2, type: 'dashed' },
        areaStyle: mkArea(cssVarRGB('--magenta', '232,121,249')),
      },
    ],
  }
}

/** Right chart: DECODE speed (green, left axis) + decode duration (blue dashed, right axis S). */
export function buildDecodeOption(byLen: LenAvg[], formatLength: (n: number) => string) {
  const xs = byLen.map((a) => formatLength(a.len))
  const dim = cssVar('--dim', '#8fa3c8')
  const greenC = cssVar('--green', '#a3e635')
  const blueC = cssVar('--blue', '#60a5fa')
  const axisLabel = { color: dim, fontFamily: 'JetBrains Mono, monospace', fontSize: 10 }
  const splitLine = { lineStyle: { color: cssVar('--soft-line', 'rgba(28,42,69,.55)') } }
  const mkTitle = (text: string) => ({
    text,
    left: 0,
    top: 0,
    textStyle: {
      color: cssVar('--ink', '#e9f1ff'),
      fontFamily: 'Space Grotesk, Noto Sans SC, sans-serif',
      fontSize: 12.5,
      fontWeight: 700,
    },
  })
  const legend = {
    top: 24,
    left: 0,
    icon: 'circle',
    itemWidth: 8,
    itemHeight: 8,
    itemGap: 18,
    textStyle: { color: dim, fontFamily: 'JetBrains Mono, monospace', fontSize: 10 },
  }
  const xAxis = {
    type: 'category' as const,
    data: xs,
    name: '上下文长度（tokens）',
    nameLocation: 'middle' as const,
    nameGap: 30,
    nameTextStyle: { color: dim, fontSize: 10 },
    axisLine: { lineStyle: { color: cssVar('--line', '#1c2a45') } },
    axisLabel,
    splitLine: { show: false },
  }
  const mkY = (name: string) => ({
    type: 'value' as const,
    name,
    nameTextStyle: { color: dim, fontSize: 10 },
    axisLine: { lineStyle: { color: cssVar('--line', '#1c2a45') } },
    axisLabel,
    splitLine,
  })
  const mkArea = (rgb: string) => ({
    color: {
      type: 'linear',
      x: 0,
      y: 0,
      x2: 0,
      y2: 1,
      colorStops: [
        { offset: 0, color: `rgba(${rgb},.22)` },
        { offset: 1, color: `rgba(${rgb},0)` },
      ],
    },
  })

  return {
    backgroundColor: 'transparent',
    grid: { left: 50, right: 74, top: 82, bottom: 52 },
    title: mkTitle('DECODE 吞吐 & 耗时'),
    tooltip: { trigger: 'axis', ...chartTooltipStyle() },
    legend,
    xAxis,
    yAxis: [mkY('TOK/S'), { ...mkY('S'), splitLine: { show: false } }],
    series: [
      {
        name: '速度',
        type: 'line',
        yAxisIndex: 0,
        data: byLen.map((a) => +a.decTps.toFixed(1)),
        symbol: 'circle',
        symbolSize: 7,
        // Units on the hover readout (see the TTFT chart for why).
        tooltip: { valueFormatter: (v: number) => (v == null ? '—' : `${v} tok/s`) },
        itemStyle: { color: greenC },
        lineStyle: { color: greenC, width: 2 },
        areaStyle: mkArea(cssVarRGB('--green', '163,230,53')),
      },
      {
        name: '耗时',
        type: 'line',
        yAxisIndex: 1,
        data: byLen.map((a) => +(a.dec / 1000).toFixed(3)),
        symbol: 'circle',
        symbolSize: 7,
        tooltip: { valueFormatter: (v: number) => (v == null ? '—' : `${v} s`) },
        itemStyle: { color: blueC },
        lineStyle: { color: blueC, width: 2, type: 'dashed' },
      },
    ],
  }
}
