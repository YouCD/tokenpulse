// Shared screenshot-share helper: rasterizes a card with html-to-image and
// hands the PNG to the OS share sheet when the browser supports file sharing,
// with a plain download as fallback. Extracted from ContextBrowserPanel's 分享
// button so every panel can offer the same contract.
import { ref } from 'vue'
import { toPng } from 'html-to-image'
import { ElMessage } from 'element-plus'

// Module-level guard so two panels can never rasterize at the same time, but
// the loading state itself is per-call: sharing from one card must not spin
// another card's button (they used to share one ref, so clicking one button
// lit every 分享 button on the screen).
let busy = false

export function useShareShot() {
  const sharing = ref(false)

  async function shareShot(
    el: HTMLElement | null | undefined,
    fileName: string,
    title: string,
  ): Promise<void> {
    if (!el || busy) return
    busy = true
    sharing.value = true
    let dataUrl: string
    try {
      // The cards paint a gradient over the page bg; fill the canvas with the
      // page color so the PNG reads like the screen in either theme.
      const base = {
        pixelRatio: 2,
        backgroundColor: getComputedStyle(document.body).backgroundColor || '#05070d',
      }
      // html-to-image embeds webfonts by re-fetching the font CSS/files; when
      // the CDN is unreachable that rejects and kills the snapshot. Only embed
      // when the page actually loaded the faces, retry font-free on failure.
      const fontsLoaded = !!document.fonts?.check?.('12px "JetBrains Mono"')
      // Entrance animations would restart at opacity 0 inside the static SVG
      // snapshot; suppress them for the capture (see .tp-capturing in css).
      el.classList.add('tp-capturing')
      try {
        dataUrl = await toPng(el, { ...base, skipFonts: !fontsLoaded })
      } catch {
        dataUrl = await toPng(el, { ...base, skipFonts: true })
      } finally {
        el.classList.remove('tp-capturing')
      }
    } catch (err: any) {
      // Capture failed: report and release the spinner.
      if (err?.name !== 'AbortError') ElMessage.error('截图分享失败：' + (err?.message || err))
      busy = false
      sharing.value = false
      return
    }
    // Capture settled: release the spinner BEFORE the OS share sheet. share()
    // stays pending for as long as the sheet is open (and on some platforms
    // never resolves), so keeping the button loading through it read as a
    // stuck spinner. The busy flag still blocks concurrent captures below.
    busy = false
    sharing.value = false
    try {
      const blob = await (await fetch(dataUrl)).blob()
      const file = new File([blob], fileName, { type: 'image/png' })
      if (navigator.canShare?.({ files: [file] })) {
        await navigator.share({ files: [file], title })
      } else {
        const url = URL.createObjectURL(blob)
        const a = document.createElement('a')
        a.href = url
        a.download = file.name
        a.click()
        // Revoke only after the download has started; revoking synchronously
        // can cancel the blob fetch in some browsers.
        setTimeout(() => URL.revokeObjectURL(url), 4000)
        ElMessage.success('浏览器不支持直接分享，已下载截图 PNG')
      }
    } catch (err: any) {
      // AbortError = the user dismissed the share sheet; not an error to report.
      if (err?.name !== 'AbortError') ElMessage.error('截图分享失败：' + (err?.message || err))
    }
  }

  return { sharing, shareShot }
}
