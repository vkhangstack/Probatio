// Typed client for the Probatio Go API.

export type Severity = 'error' | 'warning' | 'info'
export type Verdict = 'pass' | 'review' | 'fail'

export interface Pt { X: number; Y: number }
export interface Rect { Min: Pt; Max: Pt }
export interface Seg { A: Pt; B: Pt }

export interface Project {
  id: number
  name: string
  description: string
  createdAt: string
  updatedAt: string
  revisionCount?: number
  lastVerdict?: Verdict | null
  lastScore?: number | null
  lastRunAt?: string | null
}

export interface RevisionRow {
  id: number
  projectId: number
  label: string
  notes: string
  createdAt: string
  lastRunId?: number | null
  lastStatus?: string | null
  lastVerdict?: Verdict | null
  lastScore?: number | null
  lastErrors?: number | null
  lastWarnings?: number | null
  lastMaxTempC?: number | null
  lastWorstDropPct?: number | null
}

export interface RevisionFile { id: number; kind: 'pcb' | 'source' | 'bom' | 'gerber' | 'firmware'; name: string; sizeBytes: number; sha256: string }

export interface Rail { net: string; voltage: number; source: string[]; maxDropPct: number; maxCurrentA?: number; assumed?: boolean }
export interface Load { ref: string; net: string; returnNet: string; currentA: number; assumed?: boolean }
export interface Regulator { ref: string; inNet: string; outNet: string; returnNet: string; type: 'linear' | 'switching' | 'switch'; efficiency?: number; quiescentA?: number; ronOhm?: number; dropV?: number }
export interface PartThermal { ref: string; powerW?: number; maxTempC?: number; thetaJB?: number }
export interface Scenario {
  ambientC: number
  airflowMs: number
  platingUm: number
  fabProfile: string
  rails: Rail[] | null
  loads: Load[] | null
  regulators: Regulator[] | null
  parts: PartThermal[] | null
  assumed?: string[] | null
  assumedMsgs?: Msg[] | null
}

export interface Msg { code: string; args?: Record<string, string> }

export interface Module {
  kind: string
  name: string
  refs: string[]
  pins: number
  rowPitch: number
  center: Pt
  axisDeg: number
  lengthMm: number
  widthMm: number
  layer: string
  socketHeightMm: number
  vinNet?: string
  v3Net?: string
  usbEnd: number
}

export interface Finding {
  id: string
  code?: string
  args?: Record<string, string>
  category: string
  severity: Severity
  title: string
  detail: string
  fix?: string
  refs?: string[]
  x?: number
  y?: number
  layer?: string
  value?: number
  limit?: number
}

export interface Element {
  kind: string; net: string; layer?: string; a: Pt; b: Pt; width: number; areaMm2: number
  currentA: number; dropMv: number; powerW: number; jAmm2: number; riseC: number; limitA: number; ref?: string
}
export interface LoadResult { ref: string; net: string; returnNet: string; currentA: number; supplyV: number; returnV: number; effectiveV: number; dropPct: number; connected: boolean; assumed?: boolean }
export interface NetResult { net: string; voltageV: number; isReturn: boolean; totalA: number; maxDropMv: number; copperLossW: number; nodes: number; topElements: Element[]; unreachedPads?: string[]; converged: boolean }
export interface PartTemp { ref: string; powerW: number; boardC: number; junctionC: number; maxTempC: number; marginC: number; x: number; y: number; basis: string; basisMsg?: Msg }

export interface GerberLayer {
  file: string; kind: string; side?: string; copperIdx?: number; plated?: boolean; function?: string; units: string
  bbox?: { MinX: number; MinY: number; MaxX: number; MaxY: number }
  flashes: number; draws: number; regions: number; minDrawWidth?: number
  tools?: { name: string; diameter: number; hits: number; function?: string }[]
  hits: number
}

export interface FirmwareResult {
  file: string
  image: { mcu?: 'esp32' | 'stm32'; kind: 'app' | 'flash' | 'bin' | 'hex' | 'elf'; project?: string; version?: string; idf?: string; built?: string; flashMb: number; sizeKb?: number; base?: string }
  chip?: string
  simulated: boolean; seconds: number; console: string; crash?: string; reset: boolean; pinMap?: string
  outputs: { gpio: number; name?: string; mode: '' | 'gpio' | 'pwm' | 'i2c' | 'peripheral'; signal?: string; peakPct: number; freqHz?: number; pin?: string; net?: string; drives?: string; loadA?: number }[]
}

export interface GPIOPin { gpio: number; pin: string; net?: string; drives?: string; inputOnly?: boolean; reserved?: 'flash' | 'console' }
export interface GPIOMap { source: string; pins: GPIOPin[] }

/** A part figure the simulation used and where it came from. */
export interface Param { ref: string; kind: 'current' | 'rated' | 'efficiency' | 'ron' | 'vf' | 'tjmax' | 'theta'; value: number; source: 'datasheet' | 'similar' | 'kicad' | 'assumed' | 'user'; part?: string; url?: string }

export interface Report {
  generatedAt: string
  mode?: 'full' | 'fab-only'
  source?: { format: string; label: string; messages?: string[] }
  durationMs: number
  board: {
    version: string; widthMm: number; heightMm: number; thicknessMm: number; copperLayers: string[]
    footprints: number; pads: number; tracks: number; vias: number; zones: number; nets: string[]
    bbox: Rect; outline: Seg[]
    parts: { ref: string; value: string; lib: string; layer: string; box: Rect; x: number; y: number }[]
    tracks2d: { a: Pt; b: Pt; w: number; l: string; n: string }[]
    modules?: Module[]
    warnings?: string[]
  }
  scenario: Scenario
  fabProfile: { name: string; minTrack: number; minSpace: number; minDrill: number; minAnnular: number }
  score: { verdict: Verdict; errors: number; warnings: number; infos: number; score: number }
  findings: Finding[]
  bom?: { lines: number; placed: number; dnp: number; missingInBom?: string[]; missingOnPcb?: string[]; mismatched?: string[]; noMpn: number }
  gerber?: { layers: GerberLayer[]; copperLayers: number; outlineW: number; outlineH: number; platedHoles: number; npthHoles: number; skipped?: string[]; job?: { projectName: string; layerNumber: number; boardThickness: number } }
  power?: { nets: NetResult[]; loads: LoadResult[]; hotspots: Element[] }
  thermal?: {
    ambientC: number; hConv: number; cellMm: number; origin: Pt; cols: number; rows: number
    maps: { layer: string; temps: (number | null)[][] }[]
    maxC: number; maxAt: Pt; totalW: number; copperW: number; parts: PartTemp[]; converged: boolean
  }
  firmware?: FirmwareResult
  gpio?: GPIOMap
  params?: Param[]
  notes: string[]
  noteMsgs?: Msg[]
}

export interface Run {
  id: number
  revisionId: number
  status: 'queued' | 'running' | 'done' | 'failed'
  verdict?: Verdict | null
  score?: number | null
  errors: number
  warnings: number
  maxTempC?: number | null
  worstDropPct?: number | null
  errorMessage?: string | null
  createdAt: string
  finishedAt?: string | null
  scenario: Partial<Scenario>
  report: Report | null
}

export type BenchStepResult = 'PASS' | 'FAIL' | 'SKIP' | 'BLOCKED' | 'NOT_RUN'
export interface BenchRun {
  id: number
  revisionId: number
  verdict: 'PASS' | 'FAIL' | 'INCOMPLETE' | 'ABORTED'
  port: string
  firmware: string
  steps: { name: string; result: BenchStepResult; code: string; detail: string }[]
  startedAt: string
  finishedAt: string
  createdAt: string
  log?: string
}

export interface StoredFinding { id: number; runId: number; key: string; code?: string; args?: Record<string, string>; category: string; severity: Severity; title: string; detail: string; fix: string; refs: string[] }

export interface ModelStatus {
  status: 'ready' | 'failed' | 'building' | 'unavailable'
  reason?: string
  sha256?: string
  missing?: string[]
  log?: string
  tool?: string
  sizeBytes?: number
}

export class ApiError extends Error {
  status: number
  code?: string
  constructor(status: number, message: string, code?: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

async function req<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, init)
  if (res.status === 204) return undefined as T
  const text = await res.text()
  let body: unknown = null
  try {
    body = text ? JSON.parse(text) : null
  } catch {
    body = null
  }
  if (!res.ok) {
    const b = body as { error?: string; code?: string } | null
    throw new ApiError(res.status, b?.error ?? `${res.status} ${res.statusText}`, b?.code)
  }
  return body as T
}

// Reports stored by older servers have null where a list is empty.
function withLists(run: Run): Run {
  const r = run.report
  if (!r) return run
  const b = r.board
  return {
    ...run,
    report: {
      ...r,
      findings: r.findings ?? [],
      notes: r.notes ?? [],
      board: { ...b, copperLayers: b.copperLayers ?? [], nets: b.nets ?? [], outline: b.outline ?? [], parts: b.parts ?? [], tracks2d: b.tracks2d ?? [] },
      gerber: r.gerber && { ...r.gerber, layers: r.gerber.layers ?? [] },
      power: r.power && { nets: r.power.nets ?? [], loads: r.power.loads ?? [], hotspots: r.power.hotspots ?? [] },
      thermal: r.thermal && { ...r.thermal, maps: r.thermal.maps ?? [], parts: r.thermal.parts ?? [] },
      firmware: r.firmware && { ...r.firmware, outputs: r.firmware.outputs ?? [] },
    },
  }
}

const json = (method: string, data: unknown): RequestInit => ({
  method,
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify(data),
})

export const api = {
  projects: () => req<Project[]>('/api/projects'),
  project: (id: number) => req<Project>(`/api/projects/${id}`),
  createProject: (name: string, description: string) => req<Project>('/api/projects', json('POST', { name, description })),
  deleteProject: (id: number) => req<void>(`/api/projects/${id}`, { method: 'DELETE' }),
  revisions: (projectId: number) => req<RevisionRow[]>(`/api/projects/${projectId}/revisions`),
  revision: (id: number) => req<{ revision: RevisionRow; files: RevisionFile[] }>(`/api/revisions/${id}`),
  deleteRevision: (id: number) => req<void>(`/api/revisions/${id}`, { method: 'DELETE' }),
  upload: (projectId: number, form: FormData) => req<{ revision: RevisionRow; runId: number; sourceFormat: string; importMessages: string[] }>(`/api/projects/${projectId}/revisions`, { method: 'POST', body: form }),
  suggestScenario: (revisionId: number) => req<{ scenario: Scenario; nets: string[]; parts: { ref: string; value: string }[] }>(`/api/revisions/${revisionId}/scenario`),
  runs: (revisionId: number) => req<Run[]>(`/api/revisions/${revisionId}/runs`),
  createRun: (revisionId: number, sc: Partial<Scenario>) => req<Run>(`/api/revisions/${revisionId}/runs`, json('POST', sc)),
  run: (id: number) => req<Run>(`/api/runs/${id}`).then(withLists),
  compare: (a: number, b: number) => req<{ resolved: StoredFinding[]; introduced: StoredFinding[]; persisting: StoredFinding[] }>(`/api/runs/${a}/compare/${b}`),
  capabilities: () => req<{ import: boolean; model3d: boolean; formats: string[]; fabOnly: boolean; firmware: boolean; kicadCLI?: string }>('/api/capabilities'),
  modelStatus: (revisionId: number) => req<ModelStatus>(`/api/revisions/${revisionId}/model`),
  rebuildModel: (revisionId: number) => req<{ status: string }>(`/api/revisions/${revisionId}/model`, { method: 'POST' }),
  modelUrl: (revisionId: number) => `/api/revisions/${revisionId}/model.glb`,
  benchRuns: (revisionId: number) => req<BenchRun[]>(`/api/revisions/${revisionId}/bench`),
  createBench: (revisionId: number, r: Omit<BenchRun, 'id' | 'revisionId' | 'createdAt'>) => req<{ id: number }>(`/api/revisions/${revisionId}/bench`, json('POST', r)),
  benchRun: (id: number) => req<BenchRun>(`/api/bench/${id}`),
  fabProfiles: () => req<Record<string, { name: string }>>('/api/fab-profiles'),
}
