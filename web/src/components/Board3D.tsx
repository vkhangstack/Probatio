import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Environment, Lightformer, OrbitControls, useGLTF } from '@react-three/drei'
import { Canvas, useThree, type ThreeEvent } from '@react-three/fiber'
import { Component, Suspense, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import * as THREE from 'three'
import type { OrbitControls as OrbitControlsImpl } from 'three-stdlib'
import { api, type Finding, type Module, type Report } from '../api'
import { heatCanvas, heatColor, rampCss } from '../heat'
import { useMsg, useT } from '../i18n'
import { Button, cx } from '../ui'

// Scene units are millimetres. KiCad (x, y) maps to three (x, z); +y is the top side,
// exactly like the GLB that kicad-cli writes (after scaling metres → mm).

type Mode = 'real' | 'thermal'
type View = 'iso' | 'top' | 'bottom'

const sevColor = { error: '#e11d48', warning: '#f59e0b', info: '#0284c7' } as const

interface Props {
  report: Report
  revisionId: number
  selected?: Finding | null
  onSelect?: (f: Finding) => void
}

interface Surface {
  top: number
  bottom: number
}

export default function Board3D({ report, revisionId, selected, onSelect }: Props) {
  const t = useT()
  const msg = useMsg()
  const qc = useQueryClient()
  const status = useQuery({
    queryKey: ['model', revisionId],
    queryFn: () => api.modelStatus(revisionId),
    refetchInterval: (q) => (q.state.data?.status === 'building' ? 2000 : false),
  })
  const th = report.thermal
  const [mode, setMode] = useState<Mode>('real')
  const [showParts, setShowParts] = useState(true)
  const [heatLayer, setHeatLayer] = useState<'top' | 'bottom'>('top')
  const [view, setView] = useState<View>('iso')
  const [viewNonce, setViewNonce] = useState(0)
  const [picked, setPicked] = useState<string | null>(null)
  const [hover, setHover] = useState<string | null>(null)
  const [surface, setSurface] = useState<Surface>({ top: report.board.thicknessMm, bottom: 0 })

  const ready = status.data?.status === 'ready'
  const url = ready ? `${api.modelUrl(revisionId)}?v=${status.data?.sha256 ?? ''}` : null
  const missing = useMemo(() => new Set(status.data?.missing ?? []), [status.data])

  const partTemp = useMemo(() => new Map((th?.parts ?? []).map((p) => [p.ref, p])), [th])
  const partInfo = useMemo(() => new Map(report.board.parts.map((p) => [p.ref, p])), [report])
  const lo = th?.ambientC ?? 25
  const hi = Math.max(th?.maxC ?? lo + 1, lo + 1)

  const pick = (ref: string | null) => setPicked((p) => (p === ref ? null : ref))
  const setCam = (v: View) => {
    setView(v)
    setViewNonce((n) => n + 1)
  }

  const b = report.board
  const cx0 = (b.bbox.Min.X + b.bbox.Max.X) / 2
  const cz0 = (b.bbox.Min.Y + b.bbox.Max.Y) / 2
  const span = Math.max(b.bbox.Max.X - b.bbox.Min.X, b.bbox.Max.Y - b.bbox.Min.Y)

  const pickedPart = picked ? partInfo.get(picked) : undefined
  const pickedTemp = picked ? partTemp.get(picked) : undefined
  const pickedFindings = picked ? report.findings.filter((f) => f.refs?.includes(picked)) : []

  return (
    <div>
      <div className="mb-2 flex flex-wrap items-center gap-2 text-xs">
        <Seg value={mode} onChange={setMode} options={[['real', t('v3d.real')], ...(th ? ([['thermal', t('v3d.thermal')]] as [Mode, string][]) : [])]} />
        <Seg value={view} onChange={setCam} options={[['iso', t('v3d.iso')], ['top', t('v3d.top')], ['bottom', t('v3d.bottom')]]} />
        {mode === 'thermal' && th && <Seg value={heatLayer} onChange={setHeatLayer} options={[['top', 'F.Cu'], ['bottom', 'B.Cu']]} />}
        <label className="inline-flex cursor-pointer items-center gap-1.5 text-slate-600">
          <input type="checkbox" className="accent-indigo-600" checked={showParts} onChange={(e) => setShowParts(e.target.checked)} />
          {t('v3d.parts')}
        </label>
        <span className="ml-auto truncate text-slate-500">{hover ?? t('v3d.hint')}</span>
      </div>

      <div className="relative h-[560px] overflow-hidden rounded-lg bg-gradient-to-b from-slate-800 to-slate-950">
        <Canvas
          shadows
          dpr={[1, 2]}
          camera={{ fov: 35, near: 0.1, far: 5000, position: [cx0 + span * 0.6, span * 1.1, cz0 + span * 1.2] }}
          gl={{ antialias: true, toneMapping: THREE.ACESFilmicToneMapping }}
          onPointerMissed={() => setPicked(null)}
        >
          <ambientLight intensity={0.35} />
          <directionalLight position={[cx0 + span, span * 2, cz0 + span * 0.5]} intensity={1.6} castShadow shadow-mapSize={[2048, 2048]} />
          <directionalLight position={[cx0 - span, -span, cz0 - span]} intensity={0.5} />
          <Environment resolution={256}>
            <Lightformer form="rect" intensity={2} position={[0, 5, 0]} rotation-x={Math.PI / 2} scale={[10, 10, 1]} />
            <Lightformer form="rect" intensity={1} position={[-5, 1, -1]} rotation-y={Math.PI / 2} scale={[10, 2, 1]} />
            <Lightformer form="rect" intensity={1} position={[5, 1, 1]} rotation-y={-Math.PI / 2} scale={[10, 2, 1]} />
          </Environment>

          <ErrorBoundary fallback={<Procedural report={report} showParts={showParts} mode={mode} partTemp={partTemp} lo={lo} hi={hi} picked={picked} onPick={pick} onHover={setHover} />}>
            <Suspense fallback={<Procedural report={report} showParts={showParts} mode={mode} partTemp={partTemp} lo={lo} hi={hi} picked={picked} onPick={pick} onHover={setHover} />}>
              {url ? (
                <>
                  <KiCadModel url={url} report={report} showParts={showParts} mode={mode} partTemp={partTemp} lo={lo} hi={hi} picked={picked} onPick={pick} onHover={setHover} onSurface={setSurface} />
                  <MissingParts report={report} missing={missing} top={surface.top} showParts={showParts} picked={picked} onPick={pick} onHover={setHover} />
                </>
              ) : (
                <Procedural report={report} showParts={showParts} mode={mode} partTemp={partTemp} lo={lo} hi={hi} picked={picked} onPick={pick} onHover={setHover} />
              )}
            </Suspense>
          </ErrorBoundary>

          {showParts && (report.board.modules ?? []).map((m) => <DevKit key={m.refs.join('+')} m={m} top={surface.top} picked={picked} onPick={pick} onHover={setHover} />)}
          {mode === 'thermal' && th && <HeatPlane report={report} side={heatLayer} surface={surface} lo={lo} hi={hi} />}
          <Markers report={report} top={surface.top} selected={selected} onSelect={onSelect} />
          <CameraRig view={view} nonce={viewNonce} report={report} top={surface.top} />
        </Canvas>

        <div className="pointer-events-none absolute left-2 top-2 flex flex-col gap-1">
          {status.data?.status === 'building' && <Badge tone="info">{t('v3d.building')}</Badge>}
          {status.data?.status === 'unavailable' && <Badge tone="warn">{t('v3d.unavailable')}</Badge>}
          {status.data?.status === 'failed' && <Badge tone="warn">{t('v3d.failed')}</Badge>}
          {ready && missing.size > 0 && <Badge tone="warn">{t('v3d.missing', { list: [...missing].join(', ') })}</Badge>}
        </div>

        {mode === 'thermal' && th && (
          <div className="absolute bottom-2 right-2 rounded-md bg-slate-900/80 px-2 py-1.5 text-[11px] text-slate-100">
            <div className="mb-1 h-2 w-40 rounded" style={{ background: rampCss }} />
            <div className="flex justify-between tabular-nums">
              <span>{lo.toFixed(0)} °C</span>
              <span>{hi.toFixed(0)} °C</span>
            </div>
          </div>
        )}

        {status.data?.status === 'failed' && (
          <div className="absolute bottom-2 left-2">
            <Button
              variant="secondary"
              onClick={async () => {
                await api.rebuildModel(revisionId)
                qc.invalidateQueries({ queryKey: ['model', revisionId] })
              }}
            >
              {t('v3d.rebuild')}
            </Button>
          </div>
        )}

        {pickedPart && (
          <div className="absolute right-2 top-2 w-64 rounded-lg bg-white/95 p-3 text-xs shadow-lg ring-1 ring-slate-200">
            <div className="flex items-start justify-between">
              <div>
                <div className="text-sm font-semibold">{pickedPart.ref} <span className="font-normal text-slate-500">{pickedPart.value}</span></div>
                <div className="break-all font-mono text-[10px] text-slate-400">{pickedPart.lib}</div>
              </div>
              <button className="text-slate-400 hover:text-slate-700" onClick={() => setPicked(null)} aria-label={t('common.close')}>✕</button>
            </div>
            <div className="mt-1 text-slate-500">{pickedPart.layer === 'B.Cu' ? t('v3d.side.bottom') : t('v3d.side.top')}{missing.has(pickedPart.ref) ? t('v3d.noModel') : ''}</div>
            {pickedTemp && (
              <div className="mt-2 grid grid-cols-3 gap-1 tabular-nums">
                <Kv k={t('v3d.power')} v={pickedTemp.powerW > 0 ? `${(pickedTemp.powerW * 1000).toFixed(0)} mW` : '—'} />
                <Kv k={t('v3d.junction')} v={`${pickedTemp.junctionC.toFixed(0)} °C`} />
                <Kv k={t('v3d.margin')} v={`${pickedTemp.marginC.toFixed(0)} °C`} tone={pickedTemp.marginC < 0 ? 'bad' : pickedTemp.marginC < 15 ? 'warn' : 'good'} />
              </div>
            )}
            {pickedFindings.length > 0 && (
              <ul className="mt-2 space-y-1 border-t border-slate-100 pt-2">
                {pickedFindings.slice(0, 5).map((f) => (
                  <li key={f.id}>
                    <button className="text-left hover:underline" onClick={() => onSelect?.(f)}>
                      <span className="mr-1 inline-block h-2 w-2 rounded-full" style={{ background: sevColor[f.severity] }} />
                      {msg(f, 't', f.title)}
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}
      </div>
    </div>
  )
}

// ---------------- KiCad GLB ----------------

interface PartLayerProps {
  report: Report
  showParts: boolean
  mode: Mode
  partTemp: Map<string, { junctionC: number }>
  lo: number
  hi: number
  picked: string | null
  onPick: (ref: string | null) => void
  onHover: (s: string | null) => void
}

function KiCadModel({ url, onSurface, ...p }: PartLayerProps & { url: string; onSurface: (s: Surface) => void }) {
  const gltf = useGLTF(url)
  const refs = useMemo(() => new Set(p.report.board.parts.map((x) => x.ref)), [p.report])

  // Prepare once per model: metres → mm, give every component its own materials (so they can be tinted),
  // shadows, and find the board surfaces.
  const prepared = useMemo(() => {
    const scene = gltf.scene.clone(true)
    scene.scale.setScalar(1000)
    scene.updateMatrixWorld(true)
    const parts = new Map<string, THREE.Object3D>()
    const root = scene.children.length === 1 ? scene.children[0] : scene
    for (const c of root.children) {
      if (refs.has(c.name)) parts.set(c.name, c)
    }
    scene.traverse((o) => {
      const m = o as THREE.Mesh
      if (!m.isMesh) return
      m.castShadow = true
      m.receiveShadow = true
    })
    for (const node of parts.values()) {
      node.traverse((o) => {
        const m = o as THREE.Mesh
        if (!m.isMesh) return
        const mats = (Array.isArray(m.material) ? m.material : [m.material]).map((x) => {
          const c = (x as THREE.MeshStandardMaterial).clone()
          c.userData.baseColor = c.color.clone()
          return c
        })
        m.material = Array.isArray(m.material) ? mats : mats[0]
      })
    }
    // Board surfaces: meshes outside components that cover most of the board area.
    const bb = p.report.board.bbox
    const area = (bb.Max.X - bb.Min.X) * (bb.Max.Y - bb.Min.Y)
    let top = -Infinity
    let bottom = Infinity
    const inPart = new Set<THREE.Object3D>()
    parts.forEach((n) => n.traverse((o) => inPart.add(o)))
    scene.traverse((o) => {
      const m = o as THREE.Mesh
      if (!m.isMesh || inPart.has(m)) return
      const box = new THREE.Box3().setFromObject(m)
      const a = (box.max.x - box.min.x) * (box.max.z - box.min.z)
      if (a > area * 0.5) {
        top = Math.max(top, box.max.y)
        bottom = Math.min(bottom, box.min.y)
      }
    })
    if (!Number.isFinite(top)) {
      const box = new THREE.Box3().setFromObject(scene)
      top = box.max.y
      bottom = box.min.y
    }
    return { scene, parts, surface: { top, bottom } }
  }, [gltf, refs, p.report])

  useEffect(() => onSurface(prepared.surface), [prepared, onSurface])

  // Visibility, thermal tint and selection highlight.
  useEffect(() => {
    prepared.parts.forEach((node, ref) => {
      node.visible = p.showParts
      const t = p.partTemp.get(ref)
      const heat = p.mode === 'thermal' && t ? heatColor((t.junctionC - p.lo) / (p.hi - p.lo)) : null
      node.traverse((o) => {
        const m = o as THREE.Mesh
        if (!m.isMesh) return
        for (const mat of (Array.isArray(m.material) ? m.material : [m.material]) as THREE.MeshStandardMaterial[]) {
          const base = mat.userData.baseColor as THREE.Color
          if (heat) {
            mat.color.setRGB(heat[0] / 255, heat[1] / 255, heat[2] / 255, THREE.SRGBColorSpace).lerp(base, 0.25)
          } else {
            mat.color.copy(base)
          }
          mat.emissive.set(ref === p.picked ? '#6366f1' : '#000000')
          mat.emissiveIntensity = ref === p.picked ? 0.6 : 0
        }
      })
    })
  }, [prepared, p.showParts, p.mode, p.partTemp, p.lo, p.hi, p.picked])

  const refOf = (o: THREE.Object3D | null): string | null => {
    for (let n = o; n; n = n.parent) if (prepared.parts.has(n.name)) return n.name
    return null
  }

  return (
    <primitive
      object={prepared.scene}
      onClick={(e: ThreeEvent<MouseEvent>) => {
        const ref = refOf(e.object)
        if (ref) {
          e.stopPropagation()
          p.onPick(ref)
        }
      }}
      onPointerMove={(e: ThreeEvent<PointerEvent>) => {
        e.stopPropagation()
        const ref = refOf(e.object)
        const part = ref ? p.report.board.parts.find((x) => x.ref === ref) : undefined
        const t = ref ? p.partTemp.get(ref) : undefined
        p.onHover(part ? `${part.ref} · ${part.value}${t ? ` · ${t.junctionC.toFixed(0)} °C` : ''}` : `x ${e.point.x.toFixed(1)} · y ${e.point.z.toFixed(1)} mm`)
        document.body.style.cursor = ref ? 'pointer' : 'auto'
      }}
      onPointerOut={() => {
        p.onHover(null)
        document.body.style.cursor = 'auto'
      }}
    />
  )
}

/** Parts whose KiCad 3D model was not found are drawn as boxes so the board is not missing pieces. */
function MissingParts({ report, missing, top, showParts, picked, onPick, onHover }: { report: Report; missing: Set<string>; top: number; showParts: boolean; picked: string | null; onPick: (r: string) => void; onHover: (s: string | null) => void }) {
  if (!showParts || missing.size === 0) return null
  const parts = report.board.parts.filter((p) => missing.has(p.ref))
  const bottom = top - report.board.thicknessMm
  return (
    <group>
      {parts.map((p) => (
        <PartBox key={p.ref} part={p} top={top} bottom={bottom} color={guessColor(p.ref, p.lib)} picked={picked === p.ref} onPick={onPick} onHover={onHover} />
      ))}
    </group>
  )
}

// ---------------- procedural fallback ----------------

function Procedural({ report, showParts, mode, partTemp, lo, hi, picked, onPick, onHover }: PartLayerProps) {
  const b = report.board
  const t = b.thicknessMm
  const shape = useMemo(() => outlineShape(b.outline, b.bbox), [b])
  const traces = useMemo(() => {
    const top: THREE.Matrix4[] = []
    const bot: THREE.Matrix4[] = []
    for (const tr of b.tracks2d) {
      const dx = tr.b.X - tr.a.X
      const dz = tr.b.Y - tr.a.Y
      const len = Math.hypot(dx, dz) + tr.w
      const m = new THREE.Matrix4().compose(
        new THREE.Vector3((tr.a.X + tr.b.X) / 2, 0, (tr.a.Y + tr.b.Y) / 2),
        new THREE.Quaternion().setFromAxisAngle(new THREE.Vector3(0, 1, 0), -Math.atan2(dz, dx)),
        new THREE.Vector3(len, 1, tr.w),
      )
      ;(tr.l === 'B.Cu' ? bot : tr.l === 'F.Cu' ? top : top).push(m)
    }
    return { top, bot }
  }, [b])
  return (
    <group>
      <mesh rotation-x={Math.PI / 2} position-y={t} castShadow receiveShadow>
        <extrudeGeometry args={[shape, { depth: t, bevelEnabled: false }]} />
        <meshStandardMaterial color="#1f6f43" roughness={0.55} metalness={0.05} />
      </mesh>
      <Traces mats={traces.top} y={t + 0.02} />
      <Traces mats={traces.bot} y={-0.02} />
      {showParts &&
        b.parts.map((p) => {
          const tt = partTemp.get(p.ref)
          const heat = mode === 'thermal' && tt ? heatColor((tt.junctionC - lo) / (hi - lo)) : null
          return (
            <PartBox key={p.ref + p.x + p.y} part={p} top={t} bottom={0} color={heat ? `rgb(${heat.join(',')})` : guessColor(p.ref, p.lib)} picked={picked === p.ref} onPick={onPick} onHover={onHover} />
          )
        })}
    </group>
  )
}

function Traces({ mats, y }: { mats: THREE.Matrix4[]; y: number }) {
  const ref = useRef<THREE.InstancedMesh>(null)
  useLayoutEffect(() => {
    if (!ref.current) return
    mats.forEach((m, i) => ref.current!.setMatrixAt(i, m))
    ref.current.instanceMatrix.needsUpdate = true
  }, [mats])
  if (mats.length === 0) return null
  return (
    <group position-y={y}>
      <instancedMesh ref={ref} args={[undefined, undefined, mats.length]}>
        <boxGeometry args={[1, 0.035, 1]} />
        <meshStandardMaterial color="#3f9a62" roughness={0.45} metalness={0.2} />
      </instancedMesh>
    </group>
  )
}

function PartBox({ part, top, bottom, color, picked, onPick, onHover }: { part: Report['board']['parts'][number]; top: number; bottom: number; color: string; picked: boolean; onPick: (r: string) => void; onHover: (s: string | null) => void }) {
  const w = Math.max(0.3, part.box.Max.X - part.box.Min.X)
  const d = Math.max(0.3, part.box.Max.Y - part.box.Min.Y)
  const h = guessHeight(part.ref, part.lib, Math.min(w, d))
  const back = part.layer === 'B.Cu'
  return (
    <mesh
      position={[(part.box.Min.X + part.box.Max.X) / 2, back ? bottom - h / 2 : top + h / 2, (part.box.Min.Y + part.box.Max.Y) / 2]}
      castShadow
      receiveShadow
      onClick={(e) => {
        e.stopPropagation()
        onPick(part.ref)
      }}
      onPointerOver={(e) => {
        e.stopPropagation()
        onHover(`${part.ref} · ${part.value}`)
      }}
      onPointerOut={() => onHover(null)}
    >
      <boxGeometry args={[w * 0.85, h, d * 0.85]} />
      <meshStandardMaterial color={color} roughness={0.6} metalness={0.1} emissive={picked ? '#6366f1' : '#000'} emissiveIntensity={picked ? 0.6 : 0} />
    </mesh>
  )
}

function guessHeight(ref: string, lib: string, minSide: number): number {
  const l = lib.toUpperCase()
  if (l.includes('CP_ELEC')) return 5.4
  if (l.includes('PINSOCKET')) return 8.5
  if (l.includes('PINHEADER')) return 2.5
  if (l.includes('USB')) return 3.2
  if (l.includes('JST')) return 6
  if (l.includes('BUZZER')) return 9.5
  if (l.includes('ESP32') || l.includes('MODULE')) return 3
  if (/^(R|C|L|D|LED)\d/.test(ref) && l.includes('SMD')) return Math.min(1.2, minSide * 0.45)
  if (l.includes('THT')) return 3
  return Math.min(2, Math.max(0.8, minSide * 0.3))
}

function guessColor(ref: string, lib: string): string {
  const l = lib.toUpperCase()
  if (ref.startsWith('C') && !l.includes('CP_')) return '#b08a5a'
  if (l.includes('CP_')) return '#c0c4c8'
  if (ref.startsWith('R')) return '#222326'
  if (ref.startsWith('D') && l.includes('LED')) return '#e11d48'
  if (ref.startsWith('J') || ref.startsWith('P')) return l.includes('USB') ? '#b9bec5' : '#e9e2cf'
  if (ref.startsWith('SW')) return '#9ca3af'
  return '#151618'
}

function outlineShape(segs: Report['board']['outline'], bbox: Report['board']['bbox']): THREE.Shape {
  // Chain Edge.Cuts segments into the largest closed loop; fall back to the bounding box.
  const pts = chain(segs)
  const s = new THREE.Shape()
  if (pts.length >= 3) {
    pts.forEach((p, i) => (i === 0 ? s.moveTo(p.X, p.Y) : s.lineTo(p.X, p.Y)))
  } else {
    s.moveTo(bbox.Min.X, bbox.Min.Y)
    s.lineTo(bbox.Max.X, bbox.Min.Y)
    s.lineTo(bbox.Max.X, bbox.Max.Y)
    s.lineTo(bbox.Min.X, bbox.Max.Y)
  }
  s.closePath()
  return s
}

function chain(segs: Report['board']['outline']) {
  const near = (a: { X: number; Y: number }, b: { X: number; Y: number }) => Math.hypot(a.X - b.X, a.Y - b.Y) < 0.01
  const used = new Array(segs.length).fill(false)
  let best: { X: number; Y: number }[] = []
  let bestA = 0
  for (let s0 = 0; s0 < segs.length; s0++) {
    if (used[s0]) continue
    used[s0] = true
    const poly = [segs[s0].A, segs[s0].B]
    for (;;) {
      const end = poly[poly.length - 1]
      const i = segs.findIndex((s, k) => !used[k] && (near(s.A, end) || near(s.B, end)))
      if (i < 0) break
      used[i] = true
      poly.push(near(segs[i].A, end) ? segs[i].B : segs[i].A)
    }
    let a = 0
    for (let i = 0; i < poly.length; i++) {
      const p = poly[i]
      const q = poly[(i + 1) % poly.length]
      a += p.X * q.Y - q.X * p.Y
    }
    if (Math.abs(a) > bestA) {
      bestA = Math.abs(a)
      best = poly
    }
  }
  return best
}

// ---------------- plug-in dev board ----------------

/** An ESP32 DevKit sitting on its two female headers: black PCB, WROOM can with antenna, USB, buttons, pins. */
function DevKit({ m, top, picked, onPick, onHover }: { m: Module; top: number; picked: string | null; onPick: (r: string) => void; onHover: (s: string | null) => void }) {
  const ref = m.refs[0]
  const sel = picked !== null && m.refs.includes(picked)
  const L = m.lengthMm
  const W = m.widthMm
  const pcbT = 1.6
  const y0 = top + m.socketHeightMm + 2.5 // socket + male pin shoulder
  const usb = m.usbEnd >= 0 ? L / 2 : -L / 2
  const away = -Math.sign(usb) || -1 // WROOM antenna sits at the end opposite the USB
  const pins = m.pins / 2
  const emissive = sel ? '#6366f1' : '#000000'
  return (
    <group
      position={[m.center.X, 0, m.center.Y]}
      rotation-y={(-m.axisDeg * Math.PI) / 180}
      onClick={(e) => {
        e.stopPropagation()
        onPick(ref)
      }}
      onPointerOver={(e) => {
        e.stopPropagation()
        onHover(`${m.name} · ${m.refs.join(' + ')}${m.vinNet ? ` · VIN ${m.vinNet}` : ''}${m.v3Net ? ` · 3V3 ${m.v3Net}` : ''}`)
      }}
      onPointerOut={() => onHover(null)}
    >
      {/* module PCB */}
      <mesh position={[0, y0 + pcbT / 2, 0]} castShadow receiveShadow>
        <boxGeometry args={[L, pcbT, W]} />
        <meshStandardMaterial color="#121418" roughness={0.6} emissive={emissive} emissiveIntensity={sel ? 0.5 : 0} />
      </mesh>
      {/* WROOM-32 module: shield can + antenna PCB */}
      <mesh position={[away * (L / 2 - 18 / 2 - 7), y0 + pcbT + 1.6, 0]} castShadow>
        <boxGeometry args={[18, 3.2, 16]} />
        <meshStandardMaterial color="#c9ccd1" metalness={0.85} roughness={0.3} />
      </mesh>
      <mesh position={[away * (L / 2 - 3.5), y0 + pcbT + 0.4, 0]} castShadow>
        <boxGeometry args={[7, 0.8, 18]} />
        <meshStandardMaterial color="#1d2b22" roughness={0.7} />
      </mesh>
      {/* USB connector */}
      <mesh position={[usb - Math.sign(usb) * 3.2, y0 + pcbT + 1.5, 0]} castShadow>
        <boxGeometry args={[6, 3, 8]} />
        <meshStandardMaterial color="#b8bcc2" metalness={0.9} roughness={0.25} />
      </mesh>
      {/* EN / BOOT buttons */}
      {[-1, 1].map((sgn) => (
        <mesh key={sgn} position={[usb - Math.sign(usb) * 4, y0 + pcbT + 0.8, sgn * 8.5]} castShadow>
          <boxGeometry args={[3.5, 1.6, 4]} />
          <meshStandardMaterial color="#e5e7eb" roughness={0.5} />
        </mesh>
      ))}
      {/* voltage regulator + USB-UART chip */}
      <mesh position={[usb - Math.sign(usb) * 12, y0 + pcbT + 0.8, 6]} castShadow>
        <boxGeometry args={[6.5, 1.6, 3.5]} />
        <meshStandardMaterial color="#202124" roughness={0.5} />
      </mesh>
      <mesh position={[usb - Math.sign(usb) * 12, y0 + pcbT + 0.5, -5]} castShadow>
        <boxGeometry args={[5, 1, 5]} />
        <meshStandardMaterial color="#202124" roughness={0.5} />
      </mesh>
      {/* gold pins along both rows */}
      {[-1, 1].map((side) =>
        Array.from({ length: pins }, (_, i) => (
          <mesh key={`${side}-${i}`} position={[(i - (pins - 1) / 2) * 2.54, y0 + pcbT + 0.05, (side * m.rowPitch) / 2]}>
            <cylinderGeometry args={[0.55, 0.55, 0.1, 10]} />
            <meshStandardMaterial color="#d4a017" metalness={0.9} roughness={0.25} />
          </mesh>
        )),
      )}
    </group>
  )
}

// ---------------- overlays ----------------

function HeatPlane({ report, side, surface, lo, hi }: { report: Report; side: 'top' | 'bottom'; surface: Surface; lo: number; hi: number }) {
  const th = report.thermal!
  const layer = side === 'top' ? report.board.copperLayers[0] : report.board.copperLayers[report.board.copperLayers.length - 1]
  const map = th.maps.find((m) => m.layer === layer) ?? th.maps[0]
  const tex = useMemo(() => {
    const t = new THREE.CanvasTexture(heatCanvas(map.temps, lo, hi, 225))
    t.colorSpace = THREE.SRGBColorSpace
    t.flipY = side === 'top'
    t.needsUpdate = true
    return t
  }, [map, lo, hi, side])
  useEffect(() => () => tex.dispose(), [tex])
  const w = th.cols * th.cellMm
  const h = th.rows * th.cellMm
  const y = side === 'top' ? surface.top + 0.03 : surface.bottom - 0.03
  return (
    <mesh position={[th.origin.X + w / 2, y, th.origin.Y + h / 2]} rotation-x={side === 'top' ? -Math.PI / 2 : Math.PI / 2} renderOrder={2}>
      <planeGeometry args={[w, h]} />
      <meshBasicMaterial map={tex} transparent depthWrite={false} polygonOffset polygonOffsetFactor={-2} toneMapped={false} />
    </mesh>
  )
}

function Markers({ report, top, selected, onSelect }: { report: Report; top: number; selected?: Finding | null; onSelect?: (f: Finding) => void }) {
  const pins = report.findings.filter((f) => f.x != null && f.y != null)
  const span = Math.max(report.board.widthMm, report.board.heightMm)
  const r = Math.max(0.5, span / 90)
  return (
    <group>
      {pins.map((f) => {
        const sel = selected?.id === f.id
        const hgt = r * 6
        return (
          <group
            key={f.id}
            position={[f.x!, top, f.y!]}
            onClick={(e) => {
              e.stopPropagation()
              onSelect?.(f)
            }}
          >
            <mesh position-y={hgt / 2}>
              <cylinderGeometry args={[r * 0.12, r * 0.12, hgt, 8]} />
              <meshBasicMaterial color="white" transparent opacity={0.7} />
            </mesh>
            <mesh position-y={hgt}>
              <sphereGeometry args={[sel ? r * 1.6 : r, 20, 16]} />
              <meshStandardMaterial color={sevColor[f.severity]} emissive={sevColor[f.severity]} emissiveIntensity={sel ? 0.9 : 0.4} />
            </mesh>
          </group>
        )
      })}
    </group>
  )
}

function CameraRig({ view, nonce, report, top }: { view: View; nonce: number; report: Report; top: number }) {
  const { camera } = useThree()
  const controls = useRef<OrbitControlsImpl>(null)
  const b = report.board
  const c = new THREE.Vector3((b.bbox.Min.X + b.bbox.Max.X) / 2, top, (b.bbox.Min.Y + b.bbox.Max.Y) / 2)
  const span = Math.max(b.widthMm, b.heightMm)
  useEffect(() => {
    const d = span * 1.6
    const pos =
      view === 'top' ? new THREE.Vector3(c.x, c.y + d * 1.25, c.z + 0.001) : view === 'bottom' ? new THREE.Vector3(c.x, c.y - d * 1.25, c.z + 0.001) : new THREE.Vector3(c.x + d * 0.45, c.y + d * 0.8, c.z + d * 0.9)
    camera.position.copy(pos)
    camera.up.set(0, 1, 0)
    if (view !== 'iso') camera.up.set(0, 0, view === 'top' ? -1 : 1)
    camera.lookAt(c)
    if (controls.current) {
      controls.current.target.copy(c)
      controls.current.update()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [nonce, span, top])
  return <OrbitControls ref={controls} makeDefault enableDamping dampingFactor={0.12} target={c} minDistance={span * 0.15} maxDistance={span * 6} />
}

// ---------------- small UI bits ----------------

function Seg<T extends string>({ value, onChange, options }: { value: T; onChange: (v: T) => void; options: [T, string][] }) {
  return (
    <div className="inline-flex rounded-lg bg-slate-100 p-0.5">
      {options.map(([k, label]) => (
        <button key={k} className={cx('rounded-md px-2.5 py-1 font-medium', value === k ? 'bg-white shadow-sm' : 'text-slate-500')} onClick={() => onChange(k)}>
          {label}
        </button>
      ))}
    </div>
  )
}

function Badge({ tone, children }: { tone: 'info' | 'warn'; children: ReactNode }) {
  return <span className={cx('rounded-md px-2 py-1 text-[11px] font-medium shadow', tone === 'info' ? 'bg-indigo-600/90 text-white' : 'bg-amber-400/95 text-amber-950')}>{children}</span>
}

function Kv({ k, v, tone }: { k: string; v: string; tone?: 'good' | 'warn' | 'bad' }) {
  return (
    <div className="rounded bg-slate-50 px-1.5 py-1">
      <div className="text-[10px] text-slate-400">{k}</div>
      <div className={cx('font-semibold', tone === 'bad' ? 'text-rose-600' : tone === 'warn' ? 'text-amber-600' : tone === 'good' ? 'text-emerald-600' : 'text-slate-800')}>{v}</div>
    </div>
  )
}

class ErrorBoundary extends Component<{ fallback: ReactNode; children: ReactNode }, { err: boolean }> {
  state = { err: false }
  static getDerivedStateFromError() {
    return { err: true }
  }
  render() {
    return this.state.err ? this.props.fallback : this.props.children
  }
}
