import { computed, ref, watch, type Ref } from 'vue'
import type { BenchRow as Row, ApiRequestResult } from '../api'

/** One archived reference of a superseded measurement (重测历史). */
export interface RevisionPrevReq {
  req_i: number
  payload_sha256?: string
  response_path?: string
}

/** One point-revisions entry: values archived before re-measure N merged over. */
export interface RevisionEntry {
  revision: number
  note: string
  at?: string
  prev?: { prev_reqs?: RevisionPrevReq[]; [key: string]: unknown }
}

/**
 * Forensic-artifact helpers for a request row: download URLs / file names for
 * the persisted wire bodies and response records, plus the re-measure history
 * (superseded measurements' artifact references, fetched on open). Shared by
 * RequestDetail (anomaly → request jumps) and RequestArtifacts (the two
 * artifact sections).
 */
/** Pure download-URL / file-name helpers for a request row (no fetching). */
export function useRequestArtifactLinks(request: Ref<Row>, runId: Ref<string>) {
  function artifactQuery(reqI: number, kind: 'payload' | 'response', revision = 0): string {
    const q = new URLSearchParams({
      scenario: request.value.scenario,
      ctx: String(request.value.len),
      conc: String(request.value.conc),
      rep: String(request.value.rep),
      req_i: String(reqI),
    })
    if (revision > 0) q.set('revision', String(revision))
    return `/api/runs/${encodeURIComponent(runId.value)}/request-${kind}?${q.toString()}`
  }

  function reqById(reqI: number): ApiRequestResult | undefined {
    return (request.value.reqs || []).find((r) => r.req_i === reqI)
  }

  /** Download href for a request's wire body, or null when not persisted /
   *  no run id. Used by both the artifact section and the anomaly jump. */
  function payloadUrl(reqI: number): string | null {
    if (!runId.value || !reqById(reqI)?.payload_sha256) return null
    return artifactQuery(reqI, 'payload')
  }

  function responseUrl(reqI: number): string | null {
    if (!runId.value || !reqById(reqI)?.response_path) return null
    return artifactQuery(reqI, 'response')
  }

  function payloadFileName(reqI: number, revision = 0): string {
    const r = request.value
    const rev = revision > 0 ? `_rev${revision}` : ''
    return `payload_${r.scenario}_${r.len}_c${r.conc}_rep${r.rep}_req${reqI}${rev}.json`
  }

  function responseFileName(reqI: number, revision = 0): string {
    const r = request.value
    const rev = revision > 0 ? `_rev${revision}` : ''
    return `response_${r.scenario}_${r.len}_c${r.conc}_rep${r.rep}_req${reqI}${rev}.json`
  }

  return { artifactQuery, payloadUrl, responseUrl, payloadFileName, responseFileName }
}

/** Re-measure history for a request row: superseded measurements' artifact
 *  references, fetched on open (see the watch below). */
export function useRequestRevisions(request: Ref<Row>, runId: Ref<string>) {
  const revisions = ref<RevisionEntry[]>([])

  function revPrevReqs(rev: RevisionEntry): RevisionPrevReq[] {
    return rev.prev?.prev_reqs || []
  }

  // Re-measure history: a merged recheck replaces the point's request rows, so
  // the live rows only reference the latest measurement; superseded
  // measurements' artifact references are archived in point_revisions and
  // served via revision=N. Fetch on open — points without revisions come back
  // empty and the section stays hidden.
  watch(
    () => [request.value, runId.value] as const,
    async ([req, rid]) => {
      revisions.value = []
      if (!req || !rid) return
      try {
        const q = new URLSearchParams({
          scenario: req.scenario,
          ctx: String(req.len),
          conc: String(req.conc),
          rep: String(req.rep),
        })
        const resp = await fetch(`/api/runs/${encodeURIComponent(rid)}/point-revisions?${q}`)
        if (!resp.ok) return
        const data = (await resp.json()) as { revisions?: RevisionEntry[] }
        if (request.value !== req || runId.value !== rid) return // stale fetch
        revisions.value = data.revisions || []
      } catch {
        /* best-effort: history is supplementary to the live measurement */
      }
    },
    { immediate: true },
  )

  return { revisions, revPrevReqs }
}

/** Full artifact surface for a request row: download links plus the
 *  re-measure history. (RequestDetail uses only the link helpers, so it
 *  imports useRequestArtifactLinks directly and never fetches revisions.) */
export function useRequestArtifacts(request: Ref<Row>, runId: Ref<string>) {
  // Requests whose forensic artifacts were persisted (payload and/or response).
  const artifactReqs = computed<ApiRequestResult[]>(() =>
    (request.value.reqs || []).filter((r) => r.payload_sha256 || r.response_path),
  )
  return {
    ...useRequestArtifactLinks(request, runId),
    ...useRequestRevisions(request, runId),
    artifactReqs,
  }
}
