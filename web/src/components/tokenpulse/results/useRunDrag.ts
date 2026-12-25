import { ref } from 'vue'
import { ElMessage } from 'element-plus'
import { useTokenPulseStore } from '../store'

/**
 * Pointer-based drag-to-move between run sections (user's pick over HTML5
 * DnD): the native drag session kept dying silently — display:none on the
 * source aborts it in Chrome, tooltip poppers eat the mousedown that arms
 * it. Pointer events have no session to abort: the handle's pointerdown
 * starts tracking, a move past the threshold activates the drag,
 * elementFromPoint finds the drop head, and pointerup drops. Only the
 * handle starts a drag; the card face stays click/select friendly, and a
 * plain press-release (no move) does nothing.
 */
export function useRunDrag(
  store: ReturnType<typeof useTokenPulseStore>,
  sections: { value: { key: string }[] },
  collapsedSections: Record<string, boolean>,
) {
  /** id of the run currently being dragged (null when idle). */
  const draggingId = ref<string | null>(null)
  /** Section head currently hovered during a drag (highlighted drop target). */
  const dragOverKey = ref<string | null>(null)
  /** Card shadow: cloned HTML of the dragged card + its viewport position. */
  const ghostHtml = ref<string | null>(null)
  const ghostPos = ref({ x: 0, y: 0 })
  const ghostWidth = ref(300)

  const DRAG_THRESHOLD = 6
  /** Press state between pointerdown and activation (null when not pressing). */
  let press: { id: string; startX: number; startY: number } | null = null
  let collapseSnapshot: Record<string, boolean> | null = null

  function onHandlePointerDown(id: string, ev: PointerEvent) {
    if (ev.button !== 0) return
    ev.preventDefault()
    press = { id, startX: ev.clientX, startY: ev.clientY }
    window.addEventListener('pointermove', onPointerMove)
    window.addEventListener('pointerup', onPointerUp, { once: true })
    window.addEventListener('pointercancel', onPointerCancel, { once: true })
  }

  function activateDrag(id: string, x: number, y: number) {
    draggingId.value = id
    // Clone the card's HTML for the shadow BEFORE folding the sections (the
    // source card goes display:none on collapse, but its markup is already
    // captured here).
    const src = document.querySelector(`.runcard[data-run-id="${id}"]`) as HTMLElement | null
    ghostHtml.value = src ? src.outerHTML : null
    ghostWidth.value = src?.offsetWidth || 300
    ghostPos.value = { x, y }
    // Fold every section, including the source's and 未分组: with pointer
    // tracking on window, hiding the source card cannot kill anything — all
    // drop-target heads are on screen at once.
    if (!collapseSnapshot) {
      collapseSnapshot = { ...collapsedSections }
      for (const sec of sections.value) collapsedSections[sec.key] = true
      ElMessage.info('已折叠全部分组 — 拖到分区头即可换组')
    }
  }

  function headKeyAt(x: number, y: number): string | null {
    const el = document.elementFromPoint(x, y)?.closest('.rs-head') as HTMLElement | null
    if (!el) return null
    // Map the DOM head back to its section key by position in the rendered
    // .runs-section list (the head carries no data attribute).
    const idx = [...document.querySelectorAll('.runs-section')].findIndex((s) => s.contains(el))
    return idx >= 0 ? (sections.value[idx]?.key ?? null) : null
  }

  function onPointerMove(ev: PointerEvent) {
    if (!press) return
    if (!draggingId.value) {
      if (Math.hypot(ev.clientX - press.startX, ev.clientY - press.startY) < DRAG_THRESHOLD) return
      activateDrag(press.id, ev.clientX, ev.clientY)
    }
    ghostPos.value = { x: ev.clientX, y: ev.clientY }
    dragOverKey.value = headKeyAt(ev.clientX, ev.clientY)
  }

  function endPress() {
    press = null
    window.removeEventListener('pointermove', onPointerMove)
  }

  function onPointerUp(ev: PointerEvent) {
    if (!press) return
    const id = press.id
    endPress()
    if (!draggingId.value) return // press released without ever dragging
    const key = headKeyAt(ev.clientX, ev.clientY)
    draggingId.value = null
    ghostHtml.value = null
    dragOverKey.value = null
    restoreCollapseSnapshot()
    if (key) void moveRunToSection(key, id)
  }

  function onPointerCancel() {
    endPress()
    if (draggingId.value) {
      draggingId.value = null
      ghostHtml.value = null
      dragOverKey.value = null
      restoreCollapseSnapshot()
    }
  }

  function restoreCollapseSnapshot() {
    if (!collapseSnapshot) return
    const snap = collapseSnapshot
    collapseSnapshot = null
    for (const key of Object.keys(collapsedSections)) {
      if (!(key in snap)) delete collapsedSections[key]
    }
    Object.assign(collapsedSections, snap)
  }

  async function moveRunToSection(key: string, id: string) {
    if (key === '__none__') {
      // Drop on 未分组 = remove from every group the run belongs to.
      for (const g of store.groups) {
        if (g.runIds.includes(id)) await store.removeRunsFromGroup(g.id, [id])
      }
      ElMessage.success('已移出分组')
    } else {
      // Additive, same semantics as the bulk bar's 加入分组 (a run may belong
      // to several groups; it is not auto-removed from the others).
      await store.addRunsToGroup(key, [id])
      const g = store.groups.find((x) => x.id === key)
      ElMessage.success(`已加入 ${g?.name || ''}`)
    }
  }

  return {
    draggingId,
    dragOverKey,
    ghostHtml,
    ghostPos,
    ghostWidth,
    onHandlePointerDown,
    moveRunToSection,
  }
}
