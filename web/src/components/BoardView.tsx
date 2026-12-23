import { useMemo, useState } from 'react'
import type { Finding, Report } from '../api'
import { heatCanvas, rampCss } from '../heat'
import { useT } from '../i18n'
import { cx } from '../ui'

function heatImage(temps: (number | null)[][], lo: number, hi: number): string {
  return heatCanvas(temps, lo, hi).toDataURL()
}

const sevColor = { error: '#e11d48', warning: '#f59e0b', info: '#0284c7' }

export default function BoardView({ report, selected, onSelect }: { report: Report; selected?: Finding | null; onSelect?: (f: Finding) => void }) {
  const t = useT()
  const b = report.board
  const th = report.thermal
  const layers = b.copperLayers
  const [mode, setMode] = useState<'heat' | 'copper'>(th ? 'heat' : 'copper')
  const [layer, setLayer] = useState(layers[0] ?? 'F.Cu')
  const [hover, setHover] = useState<string | null>(null)

  const pad = 2
  const vb = `${b.bbox.Min.X - pad} ${b.bbox.Min.Y - pad} ${b.bbox.Max.X - b.bbox.Min.X + 2 * pad} ${b.bbox.Max.Y - b.bbox.Min.Y + 2 * pad}`

  const lo = th?.ambientC ?? 25
  const hi = Math.max(th?.maxC ?? lo + 1, lo + 1)
  const map = th?.maps.find((m) => m.layer === layer) ?? th?.maps[0]
  const heat = useMemo(() => (map ? heatImage(map.temps, lo, hi) : null), [map, lo, hi])

  const pinned = report.findings.filter((f) => f.x != null && f.y != null)
  const hotspotRefs = new Set((report.thermal?.parts ?? []).filter((p) => p.marginC < 15).map((p) => p.ref))

  const tempAt = (x: number, y: number) => {
    if (!th || !map) return null
    const i = Math.floor((x - th.origin.X) / th.cellMm)
    const j = Math.floor((y - th.origin.Y) / th.cellMm)
    return map.temps[j]?.[i] ?? null
  }

  return (
    <div>
      <div className="mb-2 flex flex-wrap items-center gap-2 text-xs">
        <div className="inline-flex rounded-lg bg-slate-100 p-0.5">
          {th && (
            <button className={cx('rounded-md px-2.5 py-1 font-medium', mode === 'heat' ? 'bg-white shadow-sm' : 'text-slate-500')} onClick={() => setMode('heat')}>{t('v2d.thermal')}</button>
          )}
          <button className={cx('rounded-md px-2.5 py-1 font-medium', mode === 'copper' ? 'bg-white shadow-sm' : 'text-slate-500')} onClick={() => setMode('copper')}>{t('v2d.copper')}</button>
        </div>
        <div className="inline-flex rounded-lg bg-slate-100 p-0.5">
          {layers.map((l) => (
            <button key={l} className={cx('rounded-md px-2.5 py-1 font-mono', layer === l ? 'bg-white shadow-sm' : 'text-slate-500')} onClick={() => setLayer(l)}>{l}</button>
          ))}
        </div>
        <span className="ml-auto text-slate-500">{hover ?? t('v2d.hint')}</span>
      </div>
      <div className="relative overflow-hidden rounded-lg bg-slate-900">
        <svg
          viewBox={vb}
          className="block h-auto max-h-[560px] w-full"
          onMouseMove={(e) => {
            const svg = e.currentTarget
            const pt = svg.createSVGPoint()
            pt.x = e.clientX
            pt.y = e.clientY
            const m = svg.getScreenCTM()
            if (!m) return
            const p = pt.matrixTransform(m.inverse())
            const temp = tempAt(p.x, p.y)
            const part = b.parts.find((q) => p.x >= q.box.Min.X && p.x <= q.box.Max.X && p.y >= q.box.Min.Y && p.y <= q.box.Max.Y)
            setHover(`x ${p.x.toFixed(1)} y ${p.y.toFixed(1)} mm${temp != null ? ` · ${temp.toFixed(1)} °C` : ''}${part ? ` · ${part.ref} ${part.value}` : ''}`)
          }}
          onMouseLeave={() => setHover(null)}
        >
          <rect x={b.bbox.Min.X} y={b.bbox.Min.Y} width={b.bbox.Max.X - b.bbox.Min.X} height={b.bbox.Max.Y - b.bbox.Min.Y} fill="#14532d" opacity={0.35} />
          {mode === 'heat' && heat && th && (
            <image href={heat} x={th.origin.X} y={th.origin.Y} width={th.cols * th.cellMm} height={th.rows * th.cellMm} preserveAspectRatio="none" style={{ imageRendering: 'auto' }} />
          )}
          {b.tracks2d
            .filter((t) => t.l === layer)
            .map((t, i) => (
              <line key={i} x1={t.a.X} y1={t.a.Y} x2={t.b.X} y2={t.b.Y} stroke={mode === 'heat' ? 'rgba(255,255,255,0.35)' : layer === 'B.Cu' ? '#60a5fa' : '#f59e0b'} strokeWidth={t.w} strokeLinecap="round" />
            ))}
          {b.outline.map((s, i) => (
            <line key={i} x1={s.A.X} y1={s.A.Y} x2={s.B.X} y2={s.B.Y} stroke="#e2e8f0" strokeWidth={0.2} />
          ))}
          {b.parts.map((p) => (
            <g key={p.ref + p.x + p.y} opacity={p.layer === 'B.Cu' && layer !== 'B.Cu' ? 0.45 : 1}>
              <rect
                x={p.box.Min.X}
                y={p.box.Min.Y}
                width={p.box.Max.X - p.box.Min.X}
                height={p.box.Max.Y - p.box.Min.Y}
                fill="none"
                stroke={hotspotRefs.has(p.ref) ? '#fb7185' : 'rgba(226,232,240,0.7)'}
                strokeWidth={hotspotRefs.has(p.ref) ? 0.25 : 0.12}
                rx={0.2}
              />
              <text x={(p.box.Min.X + p.box.Max.X) / 2} y={(p.box.Min.Y + p.box.Max.Y) / 2} fontSize={Math.max(0.6, Math.min(1.4, (p.box.Max.X - p.box.Min.X) / 3))} fill="#f8fafc" textAnchor="middle" dominantBaseline="central" style={{ pointerEvents: 'none' }}>
                {p.ref}
              </text>
            </g>
          ))}
          {pinned.map((f) => {
            const sel = selected?.id === f.id
            return (
              <g key={f.id} className="cursor-pointer" onClick={() => onSelect?.(f)}>
                <circle cx={f.x} cy={f.y} r={sel ? 1.6 : 1.0} fill={sevColor[f.severity]} stroke="white" strokeWidth={0.25} opacity={0.95}>
                  <title>{f.title}</title>
                </circle>
                {sel && <circle cx={f.x} cy={f.y} r={2.6} fill="none" stroke="white" strokeWidth={0.2} className="animate-pulse" />}
              </g>
            )
          })}
        </svg>
        {mode === 'heat' && th && (
          <div className="absolute bottom-2 right-2 rounded-md bg-slate-900/80 px-2 py-1.5 text-[11px] text-slate-100">
            <div className="mb-1 h-2 w-40 rounded" style={{ background: rampCss }} />
            <div className="flex justify-between tabular-nums">
              <span>{lo.toFixed(0)} °C</span>
              <span>{hi.toFixed(0)} °C</span>
            </div>
          </div>
        )}
      </div>
    </div>
  )
}
