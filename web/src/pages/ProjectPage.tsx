import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useRef, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { api, ApiError } from '../api'
import { useT, type Key } from '../i18n'
import { Button, Card, Empty, ErrorBox, Field, Spinner, VerdictBadge, cx, fmtBytes, inputCls, useFmtTime } from '../ui'

export default function ProjectPage() {
  const t = useT()
  const fmtTime = useFmtTime()
  const id = Number(useParams().id)
  const qc = useQueryClient()
  const nav = useNavigate()
  const project = useQuery({ queryKey: ['project', id], queryFn: () => api.project(id) })
  const revisions = useQuery({
    queryKey: ['revisions', id],
    queryFn: () => api.revisions(id),
    refetchInterval: (q) => (q.state.data?.some((r) => r.lastStatus === 'queued' || r.lastStatus === 'running') ? 1500 : false),
  })
  const del = useMutation({
    mutationFn: () => api.deleteProject(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['projects'] })
      nav('/')
    },
  })
  const [confirmDel, setConfirmDel] = useState(false)

  if (project.isLoading) return <Spinner label={t('common.loading')} />
  if (project.error) return <ErrorBox error={project.error} />
  const p = project.data!

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <Link to="/" className="text-xs text-slate-500 hover:text-slate-700">{t('project.back')}</Link>
          <h1 className="text-xl font-semibold">{p.name}</h1>
          {p.description && <p className="text-sm text-slate-500">{p.description}</p>}
        </div>
        {confirmDel ? (
          <div className="flex items-center gap-2 text-sm">
            <span className="text-slate-600">{t('project.deleteConfirm')}</span>
            <Button variant="danger" onClick={() => del.mutate()} disabled={del.isPending}>{t('common.delete')}</Button>
            <Button variant="secondary" onClick={() => setConfirmDel(false)}>{t('common.cancel')}</Button>
          </div>
        ) : (
          <Button variant="ghost" onClick={() => setConfirmDel(true)}>{t('project.delete')}</Button>
        )}
      </div>

      <div className="grid gap-6 lg:grid-cols-[1fr_380px]">
        <Card title={t('project.revisions')}>
          {revisions.isLoading && <Spinner />}
          <ErrorBox error={revisions.error} />
          {revisions.data?.length === 0 && <Empty title={t('project.noRevisions')}>{t('project.noRevisionsHint')}</Empty>}
          {!!revisions.data?.length && (
            <ul className="divide-y divide-slate-100">
              {revisions.data.map((r) => (
                <li key={r.id} className="flex flex-wrap items-center gap-x-4 gap-y-1 py-3">
                  <div className="min-w-40 flex-1">
                    <div className="font-medium">{r.label}</div>
                    <div className="text-xs text-slate-500">{fmtTime(r.createdAt)}</div>
                  </div>
                  <div className="w-24">
                    {r.lastStatus === 'done' ? <VerdictBadge verdict={r.lastVerdict} /> : r.lastStatus === 'failed' ? <span className="text-xs font-medium text-rose-600">{t('project.runFailed')}</span> : <Spinner label={r.lastStatus ? t(`status.${r.lastStatus}` as 'status.queued') : ''} />}
                  </div>
                  <div className="grid grid-cols-4 gap-4 text-xs tabular-nums text-slate-600">
                    <span title="errors"><b className={cx((r.lastErrors ?? 0) > 0 && 'text-rose-600')}>{r.lastErrors ?? '—'}</b> {t('project.err')}</span>
                    <span title="warnings"><b className={cx((r.lastWarnings ?? 0) > 0 && 'text-amber-600')}>{r.lastWarnings ?? '—'}</b> {t('project.warn')}</span>
                    <span title="hotspot">{r.lastMaxTempC != null ? `${r.lastMaxTempC.toFixed(0)} °C` : '—'}</span>
                    <span title="worst IR drop">{r.lastWorstDropPct != null ? `${r.lastWorstDropPct.toFixed(1)} %` : '—'}</span>
                  </div>
                  {r.lastRunId && (
                    <Link to={`/runs/${r.lastRunId}`} className="text-sm font-medium text-indigo-600 hover:underline">{t('project.openReport')}</Link>
                  )}
                </li>
              ))}
            </ul>
          )}
        </Card>
        <UploadCard projectId={id} onDone={(runId) => nav(`/runs/${runId}`)} />
      </div>
    </div>
  )
}

function DropZone({ label, accept, multiple, files, onFiles, hint }: { label: string; accept: string; multiple?: boolean; files: File[]; onFiles: (f: File[]) => void; hint: string }) {
  const t = useT()
  const ref = useRef<HTMLInputElement>(null)
  const [over, setOver] = useState(false)
  return (
    <div
      onDragOver={(e) => {
        e.preventDefault()
        setOver(true)
      }}
      onDragLeave={() => setOver(false)}
      onDrop={(e) => {
        e.preventDefault()
        setOver(false)
        const list = Array.from(e.dataTransfer.files)
        onFiles(multiple ? [...files, ...list] : list.slice(0, 1))
      }}
      className={cx('rounded-lg border-2 border-dashed px-3 py-3 transition', over ? 'border-indigo-400 bg-indigo-50' : 'border-slate-200')}
    >
      <div className="flex items-center justify-between gap-2">
        <div>
          <div className="text-sm font-medium text-slate-700">{label}</div>
          <div className="text-xs text-slate-400">{hint}</div>
        </div>
        <Button type="button" variant="secondary" onClick={() => ref.current?.click()}>{t('common.browse')}</Button>
      </div>
      <input
        ref={ref}
        type="file"
        className="hidden"
        accept={accept}
        multiple={multiple}
        onChange={(e) => {
          const list = Array.from(e.target.files ?? [])
          onFiles(multiple ? [...files, ...list] : list.slice(0, 1))
          e.target.value = ''
        }}
      />
      {files.length > 0 && (
        <ul className="mt-2 space-y-1">
          {files.map((f, i) => (
            <li key={i} className="flex items-center justify-between rounded bg-slate-50 px-2 py-1 text-xs">
              <span className="truncate font-mono">{f.name}</span>
              <span className="flex items-center gap-2 text-slate-400">
                {fmtBytes(f.size)}
                <button type="button" className="text-slate-400 hover:text-rose-600" onClick={() => onFiles(files.filter((_, j) => j !== i))} aria-label={`${t('common.remove')} ${f.name}`}>✕</button>
              </span>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

function UploadCard({ projectId, onDone }: { projectId: number; onDone: (runId: number) => void }) {
  const t = useT()
  const caps = useQuery({ queryKey: ['caps'], queryFn: api.capabilities, staleTime: Infinity })
  const qc = useQueryClient()
  const [label, setLabel] = useState('')
  const [pcb, setPcb] = useState<File[]>([])
  const [bom, setBom] = useState<File[]>([])
  const [gerbers, setGerbers] = useState<File[]>([])
  const [firmware, setFirmware] = useState<File[]>([])
  const up = useMutation({
    mutationFn: () => {
      const fd = new FormData()
      fd.set('label', label)
      pcb.forEach((f) => fd.append('pcb', f))
      bom.forEach((f) => fd.append('bom', f))
      gerbers.forEach((f) => fd.append('gerber', f))
      firmware.forEach((f) => fd.append('firmware', f))
      return api.upload(projectId, fd)
    },
    onSuccess: (r) => {
      qc.invalidateQueries({ queryKey: ['revisions', projectId] })
      qc.invalidateQueries({ queryKey: ['projects'] })
      onDone(r.runId)
    },
  })
  return (
    <Card title={t('upload.title')}>
      <form
        className="space-y-3"
        onSubmit={(e) => {
          e.preventDefault()
          up.mutate()
        }}
      >
        <Field label={t('upload.label')}>
          <input className={inputCls} value={label} onChange={(e) => setLabel(e.target.value)} placeholder={t('upload.labelPh')} />
        </Field>
        <DropZone label={t('upload.pcb')} hint={caps.data?.import ? t('upload.pcbHintImport') : t('upload.pcbHint')} accept={caps.data?.import ? '.kicad_pcb,.PcbDoc,.pcbdoc,.json,.epro,.eprj,.zip,.brd' : '.kicad_pcb'} files={pcb} onFiles={setPcb} />
        <DropZone label={t('upload.bom')} hint={t('upload.bomHint')} accept=".csv,.tsv,.txt" files={bom} onFiles={setBom} />
        <DropZone label={t('upload.gerber')} hint={t('upload.gerberHint')} accept=".zip,.gbr,.gtl,.gbl,.gts,.gbs,.gto,.gbo,.gtp,.gbp,.gm1,.gko,.drl,.xln,.gbrjob,.g1,.g2,.g3,.g4" multiple files={gerbers} onFiles={setGerbers} />
        <DropZone label={t('upload.firmware')} hint={t(caps.data?.firmware === false ? 'upload.firmwareHintNoSim' : 'upload.firmwareHint')} accept=".bin,.hex,.ihex,.elf,.axf" files={firmware} onFiles={setFirmware} />
        {firmware.length > 0 && pcb.length === 0 && <p className="rounded-lg bg-amber-50 px-3 py-2 text-xs text-amber-800">{t('upload.firmwareNeedsPcb')}</p>}
        <p className="text-xs text-slate-500">{t('upload.note')}</p>
        {pcb.length === 0 && (bom.length > 0 || gerbers.length > 0) && <p className="rounded-lg bg-sky-50 px-3 py-2 text-xs text-sky-800">{t('upload.fabOnly')}</p>}
        <ErrorBox error={up.error instanceof ApiError && up.error.code ? t(`err.${up.error.code}` as Key, { msg: up.error.message }) : up.error} />
        <Button type="submit" className="w-full" disabled={(pcb.length === 0 && ((bom.length === 0 && gerbers.length === 0) || firmware.length > 0)) || up.isPending}>
          {up.isPending ? t('upload.uploading') : t('upload.submit')}
        </Button>
      </form>
    </Card>
  )
}
