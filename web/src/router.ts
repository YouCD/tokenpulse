// Hash-mode router: the URL carries the active view (#/bench, #/results,
// #/compare) so refresh / back-forward / deep links all work. The Go server
// serves a single index.html, and hash mode needs no server-side rewrite.
//
// Route components are empty stubs — App.vue renders everything; the router
// is used purely as URL state.
import { createRouter, createWebHashHistory } from 'vue-router'

const VIEW_KEY = 'tokenpulse-view'
const RESULT_KEY = 'tokenpulse-result-run'

function initialTarget(): string {
  let view = 'bench'
  try {
    const saved = localStorage.getItem(VIEW_KEY)
    if (saved === 'bench' || saved === 'results' || saved === 'compare') view = saved
  } catch {
    /* private mode */
  }
  if (view === 'results') {
    try {
      const runId = localStorage.getItem(RESULT_KEY)
      if (runId) return `/results/${encodeURIComponent(runId)}`
    } catch {
      /* private mode */
    }
    return '/results'
  }
  return `/${view}`
}

const stub = { render: () => null }

export const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    { path: '/', redirect: initialTarget },
    { path: '/bench', name: 'bench', component: stub },
    { path: '/results', name: 'results', component: stub },
    { path: '/results/:runId', name: 'results-run', component: stub },
    { path: '/compare', name: 'compare', component: stub },
    { path: '/:pathMatch(.*)*', redirect: initialTarget },
  ],
})
