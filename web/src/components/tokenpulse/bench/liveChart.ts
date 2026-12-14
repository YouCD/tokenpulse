// Canvas drawing for the bench 实时遥测 panel: the live token-stream chart and
// the idle "water waves" standby look. Extracted from BenchView.vue so the
// panel component only owns layout and state.
//
// UNITS: durations from the backend are milliseconds (ttft_ms); the chart's
// x-axis renders them as seconds.
import { cssVar } from '../../../theme'
import { formatDuration, formatInt, formatLength } from '../format'
import type { LiveState } from '../composables/useLiveRun'

/** Draws one frame of the live chart onto `canvas`. Called every animation
 *  frame while the bench view is visible (see MonitorPanel's render loop). */
export function drawLiveCanvas(canvas: HTMLCanvasElement, live: LiveState) {
  const ctx = canvas.getContext('2d')
  if (!ctx) return

  const w = canvas.clientWidth
  const h = canvas.clientHeight

  canvas.width = w * 2
  canvas.height = h * 2
  ctx.scale(2, 2)

  ctx.font = '10px JetBrains Mono, monospace'
  ctx.fillStyle = cssVar('--faint', '#6b7fa3')

  // STANDBY only when there is genuinely nothing to show: no live run and no
  // finished data. An active run (e.g. reattached after a page refresh) draws
  // the live telemetry even before its first tick, instead of the idle waves.
  const hasData = live.points.length > 0 || live.ttft > 0
  if (!live.active && !hasData) {
    ctx.fillText('● STANDBY — 等待测速任务', 12, 18)
    ctx.textAlign = 'right'
    ctx.fillText('TOKEN STREAM MONITOR', w - 12, 18)
    ctx.textAlign = 'left'
    drawIdleWaves(ctx, w, h)
    return
  }

  // Draw telemetry when active (or when finished data is still on screen)
  const cur = live.cur || {
    len: 0,
    rep: 0,
    estPf: 0,
    estTotal: 0,
    wallT0: live.wallT0,
  }
  const pts = live.points
  const maxTok = live.run?.config?.maxTokens || 1024
  // Decode points are timestamped from the first token (prefill excluded), so
  // shift the whole stream by the TTFT to place it after the prefill band, the
  // way a reader expects: prefill [0,ttft] then decode [ttft, ttft+stream].
  const off = live.ttft || 0

  const elapsed = Math.max(Date.now() - (cur.wallT0 || live.wallT0), 0)
  const tNow = pts.length ? pts[pts.length - 1].t + off : Math.max(elapsed, off)
  // Fold TTFT into the x-window so a long prefill (e.g. 64k ctx ~50s) keeps the
  // PREFILL band and the TTFT marker on-canvas instead of overflowing.
  const xMax = Math.max(tNow * 1.12, off * 1.05, cur.estTotal || 0, 1200)

  const M = { l: 44, r: 14, t: 26, b: 22 }
  const X = (t: number) => M.l + (t / xMax) * (w - M.l - M.r)
  const Y = (n: number) => h - M.b - (n / maxTok) * (h - M.t - M.b)

  ctx.fillStyle = cssVar('--faint', '#6b7fa3')
  for (let i = 0; i <= 3; i++) {
    const n = (maxTok * i) / 3
    const y = Y(n)
    ctx.strokeStyle = 'rgba(60,90,150,.22)'
    ctx.beginPath()
    ctx.moveTo(M.l, y)
    ctx.lineTo(w - M.r, y)
    ctx.stroke()
    ctx.textAlign = 'right'
    ctx.fillText(formatInt(n), M.l - 6, y + 3)
  }

  ctx.textAlign = 'center'
  for (let i = 0; i <= 4; i++) {
    const t = (xMax * i) / 4
    ctx.fillText((t / 1000).toFixed(1) + 's', X(t), h - 7)
  }

  ctx.textAlign = 'left'

  // Draw PREFILL region (0 → ttft)
  const pfEnd = off || tNow
  ctx.fillStyle = live.ttft
    ? 'rgba(232,121,249,.1)'
    : `rgba(232,121,249,${0.08 + 0.05 * Math.sin(performance.now() * 0.008)})`
  ctx.fillRect(M.l, M.t, Math.max(X(pfEnd) - M.l, 0), h - M.t - M.b)
  if (X(pfEnd) - M.l > 64) {
    ctx.fillStyle = 'rgba(232,121,249,.8)'
    ctx.fillText('PREFILL', M.l + 8, M.t + 13)
  }

  // Draw TTFT line at the prefill/decode boundary
  if (off) {
    const x = X(off)
    ctx.setLineDash([4, 4])
    ctx.strokeStyle = 'rgba(251,191,36,.75)'
    ctx.beginPath()
    ctx.moveTo(x, M.t)
    ctx.lineTo(x, h - M.b)
    ctx.stroke()
    ctx.setLineDash([])
    ctx.fillStyle = '#fbbf24'
    ctx.fillText(`TTFT ${formatDuration(live.ttft)}`, Math.min(x + 6, w - 110), M.t + 13)
  }

  // Draw token stream
  if (pts.length) {
    ctx.beginPath()
    ctx.moveTo(X(off), Y(0))
    let pn = 0
    for (const p of pts) {
      const x = X(p.t + off)
      const y = Y(p.n)
      ctx.lineTo(x, Y(pn))
      ctx.lineTo(x, y)
      pn = p.n
    }
    ctx.shadowColor = 'rgba(34,211,238,.8)'
    ctx.shadowBlur = 9
    ctx.strokeStyle = '#22d3ee'
    ctx.lineWidth = 2
    ctx.stroke()
    ctx.shadowBlur = 0

    const lp = pts[pts.length - 1]
    const lx = X(lp.t + off)
    const ly = Y(lp.n)
    // Head-dot pulse only while the run is active; static dot once finished.
    const pulse = live.active ? Math.sin(performance.now() * 0.012) : 0
    ctx.fillStyle = '#fff'
    ctx.beginPath()
    ctx.arc(lx, ly, 2.6 + pulse * 1.1, 0, 7)
    ctx.fill()
    ctx.strokeStyle = '#22d3ee'
    ctx.lineWidth = 1.4
    ctx.beginPath()
    ctx.arc(lx, ly, 5.5 + pulse * 1.6, 0, 7)
    ctx.stroke()
  }

  ctx.fillStyle = '#22d3ee'
  ctx.fillText(
    `● 累计输出 ${formatInt(live.tokens || (pts.length ? pts[pts.length - 1].n : 0))} tok`,
    M.l + 8,
    h - 7,
  )
  ctx.textAlign = 'right'
  ctx.fillStyle = cssVar('--faint', '#6b7fa3')
  ctx.fillText(
    `${formatLength(cur.len)} ctx · 第${cur.rep}轮 · ${
      live.run?.providerKind === 'sim' ? 'SIM ×3' : 'LIVE'
    }`,
    w - M.r,
    18,
  )
  ctx.textAlign = 'left'
}

// Idle placeholder: two drifting sine "water waves" (cyan→magenta gradient)
// with a glowing marker dot riding the front wave — the TOKEN STREAM MONITOR
// standby look.
function drawIdleWaves(ctx: CanvasRenderingContext2D, w: number, h: number) {
  const t = performance.now() * 0.001
  const mid = h * 0.62

  const gradFront = ctx.createLinearGradient(0, 0, w, 0)
  gradFront.addColorStop(0, 'rgba(34,211,238,.9)')
  gradFront.addColorStop(0.55, 'rgba(59,130,246,.45)')
  gradFront.addColorStop(1, 'rgba(59,130,246,.12)')
  const gradBack = ctx.createLinearGradient(0, 0, w, 0)
  gradBack.addColorStop(0, 'rgba(59,130,246,.12)')
  gradBack.addColorStop(0.6, 'rgba(99,102,241,.4)')
  gradBack.addColorStop(1, 'rgba(217,70,239,.85)')

  const waveY = (
    x: number,
    amp: number,
    k1: number,
    k2: number,
    s1: number,
    s2: number,
    off: number,
  ) => mid + off + Math.sin(x * k1 + t * s1) * amp * Math.sin(x * k2 + t * s2)

  // back wave (magenta on the right)
  ctx.beginPath()
  for (let x = 0; x <= w; x += 4) {
    const y = waveY(x, 14, 0.011, 0.002, -0.9, 0.35, 4)
    if (x === 0) ctx.moveTo(x, y)
    else ctx.lineTo(x, y)
  }
  ctx.strokeStyle = gradBack
  ctx.lineWidth = 1.2
  ctx.stroke()

  // front wave (cyan, with glow)
  ctx.beginPath()
  for (let x = 0; x <= w; x += 4) {
    const y = waveY(x, 20, 0.009, 0.0016, 1.1, 0.5, -6)
    if (x === 0) ctx.moveTo(x, y)
    else ctx.lineTo(x, y)
  }
  ctx.strokeStyle = gradFront
  ctx.lineWidth = 1.6
  ctx.shadowColor = 'rgba(34,211,238,.5)'
  ctx.shadowBlur = 6
  ctx.stroke()
  ctx.shadowBlur = 0

  // glowing marker dot sweeping left→right, wrapping around every ~7s
  const dx = ((t / 7) % 1) * w
  const dy = waveY(dx, 20, 0.009, 0.0016, 1.1, 0.5, -6)
  ctx.fillStyle = '#22d3ee'
  ctx.shadowColor = 'rgba(34,211,238,.9)'
  ctx.shadowBlur = 8
  ctx.beginPath()
  ctx.arc(dx, dy, 2.6, 0, 7)
  ctx.fill()
  ctx.shadowBlur = 0
}
