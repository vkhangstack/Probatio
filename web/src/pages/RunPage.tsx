import { useQuery, useQueryClient } from '@tanstack/react-query'
import { lazy, Suspense as ReactSuspense, useMemo, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { api, type BenchRun, type Finding, type FirmwareResult, type Param, type Report, type Run } from '../api'
import { useServerStatus } from '../components/DesktopServer'
import BoardView from '../components/BoardView'
import LiveBench from '../components/LiveBench'
import ScenarioEditor from '../components/ScenarioEditor'
import { desktop, isDesktop, openInBrowser } from '../desktop'
import { useMsg, useT, type Key } from '../i18n'
import { Card, ErrorBox, SevBadge, Spinner, Stat, VerdictBadge, cx, useFmtTime } from '../ui'

const Board3D = lazy(() => import('../components/Board3D'))

type Tab = 'findings' | 'power' | 'thermal' | 'fab' | 'firmware' | 'bench' | 'scenario' | 'history'

// dropLimit is the drop the scenario allows on a rail, in percent.
function dropLimit(report: Report, net: string): number {
  return report.scenario.rails?.find((r) => r.net === net)?.maxDropPct || 5
}

function dropTone(drop: number, limit: number): 'bad' | 'warn' | 'good' {
  return drop > limit ? 'bad' : drop > 0.6 * limit ? 'warn' : 'good'
}

export default function RunPage() {
  const t = useT()
  const fmtTime = useFmtTime()
  const id = Number(useParams().id)
  const [saveError, setSaveError] = useState<unknown>(null)
  const run = useQuery({
    queryKey: ['run', id],
    queryFn: () => api.run(id),
    refetchInterval: (q) => (q.state.data && (q.state.data.status === 'queued' || q.state.data.status === 'running') ? 1000 : false),
  })
  const rev = useQuery({ queryKey: ['revision', run.data?.revisionId], queryFn: () => api.revision(run.data!.revisionId), enabled: !!run.data })

  // Webviews cannot download, so the desktop app saves through a native dialog.
  const save = async (fileId: number, name: string) => {
    setSaveError(null)
    try {
      await desktop.saveRevisionFile(run.data!.revisionId, fileId, name)
    } catch (e) {
      setSaveError(e)
    }
  }

  if (run.isLoading) return <Spinner label={t('run.loading')} />
  if (run.error) return <ErrorBox error={run.error} />
  const r = run.data!
  const back = rev.data ? `/projects/${rev.data.revision.projectId}` : '/'

  return (
    <div className="space-y-5">
      <div>
        <Link to={back} className="text-xs text-slate-500 hover:text-slate-700">{rev.data ? t('run.back') : t('run.backProjects')}</Link>
        <div className="flex flex-wrap items-center gap-3">
          <h1 className="text-xl font-semibold">{rev.data?.revision.label ?? t('run.revision', { id: r.revisionId })}</h1>
          <span className="text-sm text-slate-500">{t('run.meta', { id: r.id, time: fmtTime(r.createdAt) })}</span>
          {r.status === 'done' && <VerdictBadge verdict={r.verdict} large />}
        </div>
        {rev.data && (
          <div className="mt-1 flex flex-wrap gap-2 text-xs text-slate-500">
            {rev.data.files.map((f) => (
              <a key={f.id} href={`/api/revisions/${r.revisionId}/files/${f.id}`} onClick={isDesktop ? (e) => { e.preventDefault(); void save(f.id, f.name) } : undefined} className="rounded bg-slate-100 px-1.5 py-0.5 font-mono hover:bg-slate-200">
                {f.kind}: {f.name}
              </a>
            ))}
          </div>
        )}
        <ErrorBox error={saveError} />
      </div>
      {(r.status === 'queued' || r.status === 'running') && (
        <Card><Spinner label={r.status === 'queued' ? t('run.queued') : t('run.running')} /></Card>
      )}
      {r.status === 'failed' && <ErrorBox error={t('run.failed', { msg: r.errorMessage ?? t('run.unknownError') })} />}
      {r.status === 'done' && r.report && <ReportView run={r} report={r.report} />}
    </div>
  )
}

function ReportView({ run, report }: { run: Run; report: Report }) {
  const t = useT()
  const msg = useMsg()
  const [tab, setTab] = useState<Tab>('findings')
  const [selected, setSelected] = useState<Finding | null>(null)
  const [boardView, setBoardView] = useState<'3d' | '2d'>('3d')
  const onPin = (f: Finding) => {
    setSelected(f)
    setTab('findings')
  }
  const nav = useNavigate()
  const qc = useQueryClient()
  const s = report.score
  // the load closest to (or furthest past) what its own rail allows
  const worst = (report.power?.loads ?? [])
    .filter((l) => l.connected)
    .map((l) => ({ ref: l.ref, drop: l.dropPct, limit: dropLimit(report, l.net) }))
    .sort((a, b) => b.drop / b.limit - a.drop / a.limit)[0]
  const th = report.thermal
  const tightest = th?.parts.find((p) => p.powerW > 0)

  const fabOnly = report.mode === 'fab-only'
  const allTabs: [Tab, string, number?][] = [
    ['findings', t('tab.findings'), report.findings.length],
    ['power', t('tab.power')],
    ['thermal', t('tab.thermal')],
    ['fab', t('tab.fab')],
    ...(report.firmware ? [['firmware', t('tab.firmware')] as [Tab, string]] : []),
    ['bench', t('tab.bench')],
    ['scenario', t('tab.scenario')],
    ['history', t('tab.history')],
  ]
  const tabs = fabOnly ? allTabs.filter(([k]) => k !== 'power' && k !== 'thermal' && k !== 'scenario') : allTabs

  return (
    <>
      {report.source && report.source.format !== 'kicad' && (
        <div className="rounded-lg border border-indigo-200 bg-indigo-50 px-4 py-2.5 text-sm text-indigo-900">
          {t('import.banner', { tool: report.source.label, n: report.source.messages?.length ?? 0 })}
        </div>
      )}
      {fabOnly && <div className="rounded-lg border border-sky-200 bg-sky-50 px-4 py-2.5 text-sm text-sky-900">{t('fabonly.banner')}</div>}
      <div className="grid grid-cols-2 gap-3 md:grid-cols-5">
        <Stat label={t('stat.score')} value={s.score} hint={t('stat.scoreHint', { e: s.errors, w: s.warnings })} tone={s.verdict === 'fail' ? 'bad' : s.verdict === 'review' ? 'warn' : 'good'} />
        <Stat label={t('stat.board')} value={`${report.board.widthMm.toFixed(1)}×${report.board.heightMm.toFixed(1)}`} hint={t('stat.boardHint', { layers: report.board.copperLayers.length, parts: report.board.footprints })} />
        {fabOnly ? (
          <>
            <Stat label={t('stat.bomLines')} value={report.bom?.lines ?? '—'} hint={report.bom ? t('stat.bomHint', { placed: report.bom.placed, dnp: report.bom.dnp, nompn: report.bom.noMpn }) : t('fab.noBom')} />
            <Stat label={t('stat.holes')} value={report.gerber ? report.gerber.platedHoles + report.gerber.npthHoles : '—'} hint={report.gerber ? t('stat.holesHint', { pth: report.gerber.platedHoles, npth: report.gerber.npthHoles }) : t('fab.noGerber')} />
            <Stat label={t('stat.layers')} value={report.gerber?.layers.length ?? '—'} hint={t('stat.layersHint', { cu: report.gerber?.copperLayers ?? 0 })} />
          </>
        ) : (
          <>
          <Stat label={t('stat.hotspot')} value={th ? `${th.maxC.toFixed(0)} °C` : '—'} hint={th ? t('stat.hotspotHint', { rise: (th.maxC - th.ambientC).toFixed(0), amb: th.ambientC }) : undefined} tone={th && th.maxC > 85 ? 'bad' : th && th.maxC > 65 ? 'warn' : 'good'} />
          <Stat label={t('stat.drop')} value={worst ? `${worst.drop.toFixed(2)} %` : '—'} hint={worst ? t('stat.dropAt', { ref: worst.ref, limit: worst.limit, n: report.power?.loads.length ?? 0 }) : t('stat.dropHint', { n: 0 })} tone={worst ? dropTone(worst.drop, worst.limit) : 'good'} />
          <Stat label={t('stat.margin')} value={tightest ? `${tightest.marginC.toFixed(0)} °C` : '—'} hint={tightest ? t('stat.marginHint', { ref: tightest.ref, t: tightest.junctionC.toFixed(0) }) : t('stat.noDissipation')} tone={tightest && tightest.marginC < 0 ? 'bad' : tightest && tightest.marginC < 15 ? 'warn' : 'good'} />
          </>
        )}
      </div>

      {!fabOnly && report.scenario.assumed && report.scenario.assumed.length > 0 && (
        <div className="rounded-lg border border-amber-200 bg-amber-50 px-4 py-2.5 text-sm text-amber-900">
          <b>{t('assumed.title')}</b> {t('assumed.body')}{' '}
          {report.scenario.assumed.map((a, i) => msg(report.scenario.assumedMsgs?.[i], 't', a)).join('; ')}.{' '}
          <button className="font-medium underline" onClick={() => setTab('scenario')}>{t('assumed.link')}</button> {t('assumed.tail')}
        </div>
      )}

      <div className="grid gap-5 xl:grid-cols-[minmax(0,1.1fr)_minmax(0,1fr)]">
        <Card
          title={t('board.title')}
          className="xl:sticky xl:top-4 xl:self-start"
          actions={
            !fabOnly && <div className="inline-flex rounded-lg bg-slate-100 p-0.5 text-xs">
              {(['3d', '2d'] as const).map((v) => (
                <button key={v} onClick={() => setBoardView(v)} className={cx('rounded-md px-2.5 py-1 font-medium uppercase', boardView === v ? 'bg-white shadow-sm' : 'text-slate-500')}>{v}</button>
              ))}
            </div>
          }
        >
          {fabOnly ? (
            <FabOnlyBoard report={report} />
          ) : boardView === '3d' ? (
            <ReactSuspense fallback={<div className="flex h-[560px] items-center justify-center rounded-lg bg-slate-900"><Spinner label={t('board.loading3d')} /></div>}>
              <Board3D report={report} revisionId={run.revisionId} selected={selected} onSelect={onPin} />
            </ReactSuspense>
          ) : (
            <BoardView report={report} selected={selected} onSelect={onPin} />
          )}
        </Card>
        <div className="min-w-0">
          <nav className="mb-3 flex flex-wrap gap-1 border-b border-slate-200">
            {tabs.map(([k, label, n]) => (
              <button key={k} onClick={() => setTab(k)} className={cx('-mb-px border-b-2 px-3 py-2 text-sm font-medium', tab === k ? 'border-indigo-600 text-indigo-700' : 'border-transparent text-slate-500 hover:text-slate-700')}>
                {label}
                {n != null && <span className="ml-1.5 rounded-full bg-slate-100 px-1.5 text-xs text-slate-600">{n}</span>}
              </button>
            ))}
          </nav>
          {tab === 'findings' && <FindingsTab report={report} selected={selected} onSelect={setSelected} />}
          {tab === 'power' && <PowerTab report={report} />}
          {tab === 'thermal' && <ThermalTab report={report} />}
          {tab === 'fab' && <FabTab report={report} />}
          {tab === 'firmware' && report.firmware && <FirmwareTab fw={report.firmware} />}
          {tab === 'bench' && <BenchTab revisionId={run.revisionId} report={report} />}
          {tab === 'scenario' && (
            <Card>
              <ScenarioEditor
                revisionId={run.revisionId}
                initial={report.scenario}
                onRun={(rid) => {
                  qc.invalidateQueries({ queryKey: ['runs', run.revisionId] })
                  nav(`/runs/${rid}`)
                }}
              />
            </Card>
          )}
          {tab === 'history' && <HistoryTab run={run} />}
        </div>
      </div>
    </>
  )
}

/** Fab-only revisions have no copper model: show the outline and the package at a glance. */
function FabOnlyBoard({ report }: { report: Report }) {
  const t = useT()
  const g = report.gerber
  const b = report.board
  const w = b.widthMm || 100
  const h = b.heightMm || 60
  const sc = 360 / Math.max(w, h)
  return (
    <div className="space-y-3">
      <div className="flex h-[300px] items-center justify-center rounded-lg bg-slate-900">
        {g && b.widthMm > 0 ? (
          <svg width={w * sc + 40} height={h * sc + 40} viewBox={`-20 -20 ${w * sc + 40} ${h * sc + 40}`}>
            <rect x={0} y={0} width={w * sc} height={h * sc} rx={2} fill="#14532d" stroke="#e2e8f0" strokeWidth={1.5} />
            <text x={(w * sc) / 2} y={(h * sc) / 2} fill="#e2e8f0" fontSize={14} textAnchor="middle" dominantBaseline="central">
              {w.toFixed(1)} × {h.toFixed(1)} mm
            </text>
          </svg>
        ) : (
          <span className="text-sm text-slate-400">{t('fabonly.noOutline')}</span>
        )}
      </div>
      {g && (
        <div className="grid grid-cols-3 gap-2 text-center text-xs text-slate-600">
          <div className="rounded bg-slate-50 py-2"><div className="text-lg font-semibold text-slate-800">{g.copperLayers}</div>{t('fabonly.copper')}</div>
          <div className="rounded bg-slate-50 py-2"><div className="text-lg font-semibold text-slate-800">{g.platedHoles}</div>{t('fabonly.pth')}</div>
          <div className="rounded bg-slate-50 py-2"><div className="text-lg font-semibold text-slate-800">{g.npthHoles}</div>{t('fabonly.npth')}</div>
        </div>
      )}
    </div>
  )
}

const categories = ['all', 'current', 'power', 'thermal', 'fab', 'bom', 'dfm', 'firmware'] as const

function FindingsTab({ report, selected, onSelect }: { report: Report; selected: Finding | null; onSelect: (f: Finding) => void }) {
  const t = useT()
  const msg = useMsg()
  const [cat, setCat] = useState<(typeof categories)[number]>('all')
  const list = report.findings.filter((f) => cat === 'all' || f.category === cat)
  const counts = useMemo(() => {
    const c: Record<string, number> = {}
    report.findings.forEach((f) => (c[f.category] = (c[f.category] ?? 0) + 1))
    return c
  }, [report])
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap gap-1.5">
        {categories.map((c) => (
          <button key={c} onClick={() => setCat(c)} className={cx('rounded-full px-2.5 py-0.5 text-xs font-medium ring-1 ring-inset', cat === c ? 'bg-indigo-600 text-white ring-indigo-600' : 'bg-white text-slate-600 ring-slate-200 hover:bg-slate-50')}>
            {t(`cat.${c}`)} {c !== 'all' && counts[c] ? `(${counts[c]})` : ''}
          </button>
        ))}
      </div>
      {list.length === 0 && <div className="rounded-lg border border-emerald-200 bg-emerald-50 px-4 py-6 text-center text-sm text-emerald-800">{t('findings.none')}</div>}
      <ul className="space-y-2">
        {list.map((f) => (
          <li key={f.id}>
            <button onClick={() => onSelect(f)} className={cx('w-full rounded-lg border bg-white px-3 py-2.5 text-left shadow-sm transition', selected?.id === f.id ? 'border-indigo-400 ring-2 ring-indigo-100' : 'border-slate-200 hover:border-slate-300')}>
              <div className="flex items-start gap-2">
                <SevBadge sev={f.severity} />
                <div className="min-w-0 flex-1">
                  <div className="text-sm font-medium text-slate-900">{msg(f, 't', f.title)}</div>
                  <div className="mt-0.5 text-xs uppercase tracking-wide text-slate-400">{t(`cat.${f.category}` as Key)}{f.layer ? ` · ${f.layer}` : ''}{f.x != null ? ` · (${f.x.toFixed(1)}, ${f.y!.toFixed(1)}) mm` : ''}</div>
                  {selected?.id === f.id && (
                    <div className="mt-2 space-y-1.5 text-sm">
                      <p className="text-slate-700">{msg(f, 'd', f.detail)}</p>
                      {f.fix && <p className="rounded bg-indigo-50 px-2 py-1 text-indigo-900"><b>{t('findings.fix')}</b> {msg(f, 'f', f.fix)}</p>}
                      {f.refs && f.refs.length > 0 && <p className="font-mono text-xs text-slate-500">{f.refs.join(' ')}</p>}
                    </div>
                  )}
                </div>
              </div>
            </button>
          </li>
        ))}
      </ul>
      <details className="text-xs text-slate-500">
        <summary className="cursor-pointer">{t('findings.method')}</summary>
        <ul className="mt-1 list-disc space-y-1 pl-5">{report.notes.map((n, i) => <li key={i}>{msg(report.noteMsgs?.[i], 't', n)}</li>)}</ul>
      </details>
    </div>
  )
}

function PowerTab({ report }: { report: Report }) {
  const t = useT()
  const p = report.power
  if (!p || p.nets.length === 0) return <Card><p className="text-sm text-slate-500">{t('power.none')}</p></Card>
  return (
    <div className="space-y-4">
      <Card title={t('power.loads')}>
        <table className="w-full text-sm">
          <thead className="text-left text-xs text-slate-500">
            <tr><th className="py-1">{t('power.col.part')}</th><th>{t('power.col.rail')}</th><th className="text-right">{t('power.col.current')}</th><th className="text-right">{t('power.col.vpins')}</th><th className="text-right">{t('power.col.bounce')}</th><th className="text-right">{t('power.col.drop')}</th></tr>
          </thead>
          <tbody className="divide-y divide-slate-100 tabular-nums">
            {p.loads.map((l) => (
              <tr key={l.ref + l.net}>
                <td className="py-1.5 font-medium">{l.ref}{l.assumed && <span className="ml-1 text-[10px] text-amber-600">{t('power.assumed')}</span>}</td>
                <td className="font-mono text-xs">{l.net}</td>
                <td className="text-right">{milliamps(l.currentA)}</td>
                <td className="text-right">{l.connected ? `${l.effectiveV.toFixed(3)} V` : <span className="text-rose-600">{t('power.open')}</span>}</td>
                <td className="text-right">{(l.returnV * 1000).toFixed(1)} mV</td>
                <td className={cx('text-right font-semibold', { bad: 'text-rose-600', warn: 'text-amber-600', good: 'text-emerald-600' }[dropTone(l.dropPct, dropLimit(report, l.net))])}>{l.dropPct.toFixed(2)} %</td>
              </tr>
            ))}
          </tbody>
        </table>
      </Card>
      <Card title={t('power.nets')}>
        <table className="w-full text-sm">
          <thead className="text-left text-xs text-slate-500"><tr><th className="py-1">{t('power.col.net')}</th><th className="text-right">{t('power.col.current')}</th><th className="text-right">{t('power.col.maxDrop')}</th><th className="text-right">{t('power.col.loss')}</th><th className="text-right">{t('power.col.nodes')}</th></tr></thead>
          <tbody className="divide-y divide-slate-100 tabular-nums">
            {p.nets.map((n) => (
              <tr key={n.net}>
                <td className="py-1.5 font-mono text-xs">{n.net}{n.isReturn && <span className="ml-1 font-sans text-[10px] text-slate-400">{t('power.return')}</span>}</td>
                <td className="text-right">{n.totalA.toFixed(3)} A</td>
                <td className="text-right">{n.maxDropMv.toFixed(1)} mV</td>
                <td className="text-right">{(n.copperLossW * 1000).toFixed(1)} mW</td>
                <td className="text-right text-slate-400">{n.nodes}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </Card>
      {report.params && report.params.length > 0 && <ParamsCard params={report.params} />}
      <Card title={t('power.bottlenecks')}>
        <table className="w-full text-sm">
          <thead className="text-left text-xs text-slate-500"><tr><th className="py-1">{t('power.col.net')}</th><th>{t('power.col.element')}</th><th className="text-right">{t('power.col.width')}</th><th className="text-right">{t('power.col.current')}</th><th className="text-right">{t('power.col.density')}</th><th className="text-right">{t('power.col.rise')}</th><th className="text-right">{t('power.col.limit')}</th></tr></thead>
          <tbody className="divide-y divide-slate-100 tabular-nums">
            {p.hotspots.slice(0, 15).map((e, i) => (
              <tr key={i}>
                <td className="py-1.5 font-mono text-xs">{e.net}</td>
                <td className="text-xs">{t(`kind.${e.kind}` as Key)} {e.layer}{e.ref ? ` ${e.ref}` : ''}</td>
                <td className="text-right">{e.width.toFixed(2)} mm</td>
                <td className="text-right">{e.currentA.toFixed(2)} A</td>
                <td className="text-right">{e.jAmm2.toFixed(0)} A/mm²</td>
                <td className={cx('text-right font-semibold', e.riseC > 20 ? 'text-rose-600' : e.riseC > 10 ? 'text-amber-600' : 'text-slate-700')}>{e.riseC < 1000 ? e.riseC.toFixed(1) : '>1000'} °C</td>
                <td className="text-right">{e.limitA.toFixed(2)} A</td>
              </tr>
            ))}
          </tbody>
        </table>
      </Card>
    </div>
  )
}

const milliamps = (a: number) => `${(a * 1000).toFixed(a > 0 && a < 0.01 ? 1 : 0)} mA`

function paramValue(p: Param): string {
  switch (p.kind) {
    case 'current': return milliamps(p.value)
    case 'rated': return `${p.value.toFixed(2)} A`
    case 'efficiency': return `${(p.value * 100).toFixed(1)} %`
    case 'ron': return `${(p.value * 1000).toFixed(0)} mΩ`
    case 'vf': return `${p.value.toFixed(2)} V`
    case 'tjmax': return `${p.value.toFixed(0)} °C`
    case 'theta': return `${p.value.toFixed(0)} °C/W`
  }
}

const sourceStyle = { datasheet: 'bg-emerald-50 text-emerald-700', user: 'bg-sky-50 text-sky-700', similar: 'bg-amber-50 text-amber-700', kicad: 'bg-sky-50 text-sky-700', assumed: 'bg-amber-50 text-amber-700' }

// ParamsCard shows which part figures are from a datasheet and which are still guesses.
function ParamsCard({ params }: { params: Param[] }) {
  const t = useT()
  return (
    <Card title={t('params.title')}>
      <p className="mb-2 text-xs text-slate-500">{t('params.hint')}</p>
      <table className="w-full text-sm">
        <thead className="text-left text-xs text-slate-500"><tr><th className="py-1">{t('power.col.part')}</th><th>{t('params.col.what')}</th><th className="text-right">{t('params.col.value')}</th><th className="pl-4">{t('params.col.source')}</th></tr></thead>
        <tbody className="divide-y divide-slate-100 tabular-nums">
          {params.map((p) => (
            <tr key={p.ref + p.kind}>
              <td className="py-1.5 font-medium">{p.ref}</td>
              <td className="text-xs text-slate-600">{t(`params.${p.kind}`)}</td>
              <td className="text-right">{paramValue(p)}</td>
              <td className="pl-4 text-xs">
                <span className={cx('mr-2 rounded px-1.5 py-0.5', sourceStyle[p.source])}>{t(`params.src.${p.source}`)}</span>
                {p.url && <a className="text-indigo-600 hover:underline" href={p.url} target="_blank" rel="noreferrer" onClick={(e) => { if (isDesktop) { e.preventDefault(); openInBrowser(p.url!) } }}>{p.part}</a>}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </Card>
  )
}

function ThermalTab({ report }: { report: Report }) {
  const t = useT()
  const msg = useMsg()
  const th = report.thermal
  if (!th) return null
  return (
    <div className="space-y-4">
      <div className="grid grid-cols-3 gap-3">
        <Stat label={t('thermal.total')} value={`${th.totalW.toFixed(2)} W`} hint={t('thermal.totalHint', { mw: (th.copperW * 1000).toFixed(0) })} />
        <Stat label={t('thermal.h')} value={th.hConv.toFixed(1)} hint={t('thermal.hHint')} />
        <Stat label={t('thermal.grid')} value={`${th.cellMm.toFixed(2)} mm`} hint={t('thermal.gridHint', { c: th.cols, r: th.rows })} />
      </div>
      <Card title={t('thermal.parts')}>
        <table className="w-full text-sm">
          <thead className="text-left text-xs text-slate-500"><tr><th className="py-1">{t('power.col.part')}</th><th className="text-right">{t('thermal.col.power')}</th><th className="text-right">{t('thermal.col.board')}</th><th className="text-right">{t('thermal.col.junction')}</th><th className="text-right">{t('thermal.col.rating')}</th><th className="text-right">{t('thermal.col.margin')}</th><th>{t('thermal.col.basis')}</th></tr></thead>
          <tbody className="divide-y divide-slate-100 tabular-nums">
            {th.parts.slice(0, 40).map((p) => (
              <tr key={p.ref}>
                <td className="py-1.5 font-medium">{p.ref}</td>
                <td className="text-right">{p.powerW > 0 ? `${(p.powerW * 1000).toFixed(0)} mW` : '—'}</td>
                <td className="text-right">{p.boardC.toFixed(1)} °C</td>
                <td className="text-right">{p.junctionC.toFixed(1)} °C</td>
                <td className="text-right text-slate-500">{p.maxTempC.toFixed(0)} °C</td>
                <td className={cx('text-right font-semibold', p.marginC < 0 ? 'text-rose-600' : p.marginC < 15 ? 'text-amber-600' : 'text-emerald-600')}>{p.marginC.toFixed(0)} °C</td>
                <td className="max-w-48 truncate pl-3 text-xs text-slate-500" title={msg(p.basisMsg, 't', p.basis)}>{msg(p.basisMsg, 't', p.basis)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </Card>
    </div>
  )
}

function FirmwareTab({ fw }: { fw: FirmwareResult }) {
  const t = useT()
  const i = fw.image
  const stm32 = i.mcu === 'stm32'
  return (
    <div className="space-y-4">
      <Card title={t('fw.title')}>
        <div className="space-y-2 text-sm">
          <p><span className="font-mono">{fw.file}</span>{[i.project, i.version, i.idf && `ESP-IDF ${i.idf}`, i.built, i.sizeKb && `${i.sizeKb} KB`, i.base].filter(Boolean).map((s) => ` · ${s}`).join('')}</p>
          <p className="text-slate-600">{stm32
            ? fw.simulated ? t('fw.ranStm32', { s: fw.seconds.toFixed(1), chip: fw.chip ?? 'STM32' }) : t('fw.notRunStm32')
            : fw.simulated ? t('fw.ran', { s: fw.seconds.toFixed(0) }) : t('fw.notRun')} {fw.pinMap ? t('fw.pinMap', { part: fw.pinMap }) : t(stm32 ? 'fw.noPinMapStm32' : 'fw.noPinMap')}</p>
          {fw.crash && <p className="rounded bg-rose-50 px-2 py-1 font-mono text-xs text-rose-700">{fw.crash}</p>}
          {fw.outputs.length === 0 ? <p className="text-slate-500">{t('fw.noOutputs')}</p> : (
            <div className="overflow-x-auto">
              <table className="w-full text-xs">
                <thead className="text-left text-slate-500"><tr><th className="py-1">GPIO</th><th>{t('fw.col.pin')}</th><th>{t('fw.col.net')}</th><th>{t('fw.col.mode')}</th><th className="text-right">{t('fw.col.peak')}</th><th className="pl-4">{t('fw.col.drives')}</th></tr></thead>
                <tbody className="divide-y divide-slate-100 tabular-nums">
                  {fw.outputs.map((o) => (
                    <tr key={o.gpio}>
                      <td className="py-1">{o.name ?? o.gpio}</td>
                      <td className="font-mono">{o.pin ?? '—'}</td>
                      <td className="font-mono">{o.net ?? '—'}</td>
                      <td>{o.mode ? `${o.mode.toUpperCase()}${o.signal ? ` ${o.signal}` : ''}${o.freqHz ? ` ${(o.freqHz / 1000).toFixed(1)} kHz` : ''}` : t('fw.notDriven')}</td>
                      <td className="text-right">{o.mode === 'pwm' || o.mode === 'gpio' ? `${o.peakPct.toFixed(0)} %` : '—'}</td>
                      <td className="pl-4">{o.drives ? `${o.drives}${o.loadA ? ` (${o.loadA.toFixed(2)} A)` : ''}` : '—'}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      </Card>
      {fw.simulated && (
        <Card title={t('fw.console')}>
          <pre className="max-h-96 overflow-auto whitespace-pre-wrap rounded bg-slate-900 p-3 text-xs text-slate-100">{fw.console || t('fw.noConsole')}</pre>
        </Card>
      )}
    </div>
  )
}

const benchTone: Record<BenchRun['verdict'], string> = {
  PASS: 'bg-emerald-100 text-emerald-800',
  FAIL: 'bg-rose-100 text-rose-800',
  INCOMPLETE: 'bg-amber-100 text-amber-800',
  ABORTED: 'bg-slate-200 text-slate-700',
}
const stepTone: Record<BenchRun['steps'][number]['result'], string> = {
  PASS: 'text-emerald-700',
  FAIL: 'text-rose-700',
  SKIP: 'text-amber-700',
  BLOCKED: 'text-slate-500',
  NOT_RUN: 'text-slate-400',
}

/** Results of firmware/bringup on the real board, uploaded by `probatio bench`. */
function BenchTab({ revisionId, report }: { revisionId: number; report: Report }) {
  const t = useT()
  const runs = useQuery({ queryKey: ['bench', revisionId], queryFn: () => api.benchRuns(revisionId), refetchInterval: 5000 })
  const status = useServerStatus()
  const server = isDesktop ? (status.data?.url ?? 'http://localhost:8080') : window.location.origin
  return (
    <div className="space-y-4">
      <LiveBench revisionId={revisionId} gpio={report.gpio} />
      <Card title={t('bench.cliTitle')}>
        <div className="space-y-3 text-sm">
          <p className="text-slate-600">{t('bench.howto')}</p>
          <div>
            <div className="mb-1 text-xs font-medium text-slate-500">{t('bench.cmdList')}</div>
            <pre className="overflow-x-auto rounded bg-slate-900 p-2 text-xs text-slate-100">make cli{'\n'}./bin/probatio bench -list</pre>
          </div>
          <div>
            <div className="mb-1 text-xs font-medium text-slate-500">{t('bench.cmdRun')}</div>
            <pre className="overflow-x-auto rounded bg-slate-900 p-2 text-xs text-slate-100">{`./bin/probatio bench -flash firmware/bringup/build/rework \\\n    -server ${server} -revision ${revisionId}`}</pre>
          </div>
          <p className="text-xs text-slate-500">{t('bench.note')}</p>
        </div>
      </Card>
      {runs.error && <ErrorBox error={runs.error} />}
      {runs.data && runs.data.length === 0 && <p className="text-sm text-slate-500">{t('bench.none')}</p>}
      {runs.data?.map((b) => <BenchCard key={b.id} b={b} />)}
    </div>
  )
}

function BenchCard({ b }: { b: BenchRun }) {
  const t = useT()
  const fmtTime = useFmtTime()
  const [open, setOpen] = useState(false)
  const full = useQuery({ queryKey: ['benchRun', b.id], queryFn: () => api.benchRun(b.id), enabled: open })
  const dur = Math.max(0, (Date.parse(b.finishedAt) - Date.parse(b.startedAt)) / 1000).toFixed(0)
  return (
    <Card
      title={t('bench.meta', { id: b.id, port: b.port, time: fmtTime(b.startedAt), dur })}
      actions={<span className={cx('rounded-full px-2 py-0.5 text-xs font-semibold', benchTone[b.verdict])}>{t(`bench.verdict.${b.verdict}` as Key)}</span>}
    >
      <div className="space-y-3 text-sm">
        {b.firmware && <p className="font-mono text-xs text-slate-500">{b.firmware}</p>}
        {b.steps.length > 0 && (
          <table className="w-full text-xs">
            <thead className="text-left text-slate-500"><tr><th className="py-1">{t('bench.col.step')}</th><th>{t('bench.col.result')}</th><th>{t('bench.col.detail')}</th></tr></thead>
            <tbody className="divide-y divide-slate-100">
              {b.steps.map((s, i) => (
                <tr key={i}>
                  <td className="py-1 font-mono">{s.name}</td>
                  <td className={cx('font-semibold', stepTone[s.result])}>{s.result}{s.code !== 'ok' && <span className="ml-1 font-mono font-normal text-slate-500">{s.code}</span>}</td>
                  <td>{s.detail}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        <button className="text-xs font-medium text-indigo-700 underline" onClick={() => setOpen((o) => !o)}>{t('bench.showLog')}</button>
        {open && (full.data ? (
          <pre className="max-h-96 overflow-auto whitespace-pre-wrap rounded bg-slate-900 p-3 text-xs text-slate-100">{full.data.log || t('fw.noConsole')}</pre>
        ) : full.error ? <ErrorBox error={full.error} /> : <Spinner label={t('bench.loadingLog')} />)}
      </div>
    </Card>
  )
}

function FabTab({ report }: { report: Report }) {
  const t = useT()
  const b = report.bom
  const g = report.gerber
  return (
    <div className="space-y-4">
      <Card title={t('fab.bom')}>
        {!b ? <p className="text-sm text-slate-500">{t('fab.noBom')}</p> : (
          <div className="space-y-2 text-sm">
            <div className="grid grid-cols-4 gap-2 tabular-nums">
              <div><div className="text-xs text-slate-500">{t('fab.lines')}</div><b>{b.lines}</b></div>
              <div><div className="text-xs text-slate-500">{t('fab.placed')}</div><b>{b.placed}</b></div>
              <div><div className="text-xs text-slate-500">{t('fab.dnp')}</div><b>{b.dnp}</b></div>
              <div><div className="text-xs text-slate-500">{t('fab.noMpn')}</div><b className={cx(b.noMpn > 0 && 'text-amber-600')}>{b.noMpn}</b></div>
            </div>
            {b.missingInBom?.length ? <p><span className="text-rose-600">{t('fab.missingInBom')}</span> <span className="font-mono">{b.missingInBom.join(' ')}</span></p> : null}
            {b.missingOnPcb?.length ? <p><span className="text-rose-600">{t('fab.missingOnPcb')}</span> <span className="font-mono">{b.missingOnPcb.join(' ')}</span></p> : null}
            {b.mismatched?.length ? <p><span className="text-amber-600">{t('fab.mismatch')}</span> <span className="font-mono">{b.mismatched.join(' ')}</span></p> : null}
          </div>
        )}
      </Card>
      <Card title={t('fab.gerber')}>
        {!g ? <p className="text-sm text-slate-500">{t('fab.noGerber')}</p> : (
          <div className="space-y-2">
            <p className="text-sm text-slate-600">{t('fab.summary', { w: g.outlineW.toFixed(2), h: g.outlineH.toFixed(2), cu: g.copperLayers, pth: g.platedHoles, npth: g.npthHoles })}{g.job ? t('fab.job', { name: g.job.projectName, t: g.job.boardThickness }) : ''}</p>
            <table className="w-full text-xs">
              <thead className="text-left text-slate-500"><tr><th className="py-1">{t('fab.col.file')}</th><th>{t('fab.col.layer')}</th><th className="text-right">{t('fab.col.flashes')}</th><th className="text-right">{t('fab.col.draws')}</th><th className="text-right">{t('fab.col.minWidth')}</th><th className="text-right">{t('fab.col.holes')}</th></tr></thead>
              <tbody className="divide-y divide-slate-100 tabular-nums">
                {g.layers.map((l) => (
                  <tr key={l.file}>
                    <td className="py-1 font-mono">{l.file}</td>
                    <td>{l.kind}{l.side ? ` ${l.side}` : ''}{l.plated != null ? (l.plated ? ' PTH' : ' NPTH') : ''}</td>
                    <td className="text-right">{l.flashes || ''}</td>
                    <td className="text-right">{l.draws || ''}</td>
                    <td className="text-right">{l.minDrawWidth ? `${l.minDrawWidth} mm` : ''}</td>
                    <td className="text-right">{l.hits || ''}{l.tools?.length ? ` (${l.tools.map((t) => `${t.diameter}`).join('/')} mm)` : ''}</td>
                  </tr>
                ))}
              </tbody>
            </table>
            {g.skipped?.length ? <p className="text-xs text-slate-400">{t('fab.ignored', { list: g.skipped.join(', ') })}</p> : null}
          </div>
        )}
      </Card>
    </div>
  )
}

function HistoryTab({ run }: { run: Run }) {
  const t = useT()
  const msg = useMsg()
  const fmtTime = useFmtTime()
  const runs = useQuery({ queryKey: ['runs', run.revisionId], queryFn: () => api.runs(run.revisionId) })
  const [other, setOther] = useState<number | null>(null)
  const cmp = useQuery({ queryKey: ['cmp', other, run.id], queryFn: () => api.compare(other!, run.id), enabled: other != null })
  return (
    <div className="space-y-4">
      <Card title={t('history.title')}>
        {runs.isLoading && <Spinner />}
        <ul className="divide-y divide-slate-100 text-sm">
          {runs.data?.map((r) => (
            <li key={r.id} className="flex items-center gap-3 py-2">
              <Link to={`/runs/${r.id}`} className={cx('font-medium', r.id === run.id ? 'text-slate-900' : 'text-indigo-600 hover:underline')}>#{r.id}</Link>
              <span className="w-16">{r.status === 'done' ? <VerdictBadge verdict={r.verdict} /> : t(`status.${r.status}`)}</span>
              <span className="text-xs text-slate-500">{fmtTime(r.createdAt)}</span>
              <span className="ml-auto text-xs tabular-nums text-slate-600">{r.maxTempC != null ? `${r.maxTempC.toFixed(0)} °C` : ''} {r.worstDropPct != null ? `· ${r.worstDropPct.toFixed(1)} %` : ''}</span>
              {r.id !== run.id && r.status === 'done' && <button className="text-xs text-indigo-600 hover:underline" onClick={() => setOther(r.id)}>{t('history.compare')}</button>}
            </li>
          ))}
        </ul>
      </Card>
      {other != null && (
        <Card title={`Run #${other} → #${run.id}`}>
          {cmp.isLoading && <Spinner />}
          {cmp.data && (
            <div className="grid gap-3 text-sm md:grid-cols-3">
              {(['resolved', 'introduced', 'persisting'] as const).map((k) => (
                <div key={k}>
                  <div className={cx('mb-1 text-xs font-semibold uppercase', k === 'resolved' ? 'text-emerald-600' : k === 'introduced' ? 'text-rose-600' : 'text-slate-500')}>{t(`history.${k}`)} ({cmp.data[k].length})</div>
                  <ul className="space-y-1">{cmp.data[k].map((f) => <li key={f.id} className="text-xs">{msg(f, 't', f.title)}</li>)}</ul>
                </div>
              ))}
            </div>
          )}
        </Card>
      )}
    </div>
  )
}
