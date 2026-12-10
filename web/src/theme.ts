// Theme handling: dark (default) / light, persisted, system-preference aware.
// The active theme is reflected as data-theme on <html>; CSS variables in
// tokenpulse.css / main.css do the rest. Charts and canvas read colors via
// cssVar() so they follow the theme too.

const KEY = 'tokenpulse-theme'

export type Theme = 'dark' | 'light'

export function currentTheme(): Theme {
  try {
    const saved = localStorage.getItem(KEY)
    if (saved === 'light' || saved === 'dark') return saved
  } catch {
    /* private mode */
  }
  return window.matchMedia?.('(prefers-color-scheme: light)').matches ? 'light' : 'dark'
}

/** Apply a theme and notify charts/canvas listeners. */
export function applyTheme(t: Theme) {
  document.documentElement.dataset.theme = t
  try {
    localStorage.setItem(KEY, t)
  } catch {
    /* private mode */
  }
  window.dispatchEvent(new CustomEvent('tp-theme-change', { detail: t }))
}

/** Read a CSS custom property from :root (for echarts/canvas colors). */
export function cssVar(name: string, fallback = ''): string {
  const v = getComputedStyle(document.documentElement).getPropertyValue(name).trim()
  return v || fallback
}

/**
 * Theme-aware ECharts tooltip style. Spread into a tooltip option so the
 * popup follows the active palette (dark: deep-navy surface, light: white).
 */
export function chartTooltipStyle() {
  return {
    backgroundColor: cssVar('--overlay', '#16223a'),
    borderColor: cssVar('--line2', '#2b3f63'),
    borderWidth: 1,
    padding: [8, 12] as [number, number],
    textStyle: { color: cssVar('--ink', '#e9f1ff'), fontSize: 12 },
    extraCssText:
      'box-shadow: var(--shadow-pop, 0 10px 26px rgba(0,0,0,.4));' +
      'border-radius: 10px;backdrop-filter: blur(6px);',
  }
}
