import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { api } from '../api'
import { useT } from '../i18n'
import { Button, Card, Empty, ErrorBox, Field, Spinner, VerdictBadge, inputCls, useFmtTime } from '../ui'

export default function ProjectsPage() {
  const t = useT()
  const fmtTime = useFmtTime()
  const qc = useQueryClient()
  const nav = useNavigate()
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects })
  const [name, setName] = useState('')
  const [desc, setDesc] = useState('')
  const create = useMutation({
    mutationFn: () => api.createProject(name, desc),
    onSuccess: (p) => {
      qc.invalidateQueries({ queryKey: ['projects'] })
      nav(`/projects/${p.id}`)
    },
  })

  return (
    <div className="grid gap-6 lg:grid-cols-[1fr_320px]">
      <div>
        <h1 className="mb-1 text-xl font-semibold">{t('projects.title')}</h1>
        <p className="mb-1 text-sm text-slate-500">{t('projects.intro')}</p>
        <Link to="/guide" className="mb-4 inline-block text-sm font-medium text-indigo-600 hover:underline">{t('projects.guideHint')}</Link>
        {projects.isLoading && <Spinner label={t('projects.loading')} />}
        <ErrorBox error={projects.error} />
        {projects.data && projects.data.length === 0 && <Empty title={t('projects.empty')}>{t('projects.emptyHint')}</Empty>}
        {projects.data && projects.data.length > 0 && (
          <div className="overflow-hidden rounded-xl border border-slate-200 bg-white shadow-sm">
            <table className="min-w-full divide-y divide-slate-100 text-sm">
              <thead className="bg-slate-50 text-left text-xs font-medium text-slate-500">
                <tr>
                  <th className="px-4 py-2">{t('projects.col.project')}</th>
                  <th className="px-4 py-2">{t('projects.col.revisions')}</th>
                  <th className="px-4 py-2">{t('projects.col.verdict')}</th>
                  <th className="px-4 py-2">{t('projects.col.score')}</th>
                  <th className="px-4 py-2">{t('projects.col.lastRun')}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100">
                {projects.data.map((p) => (
                  <tr key={p.id} className="hover:bg-slate-50">
                    <td className="px-4 py-2.5">
                      <Link to={`/projects/${p.id}`} className="font-medium text-indigo-700 hover:underline">{p.name}</Link>
                      {p.description && <div className="truncate text-xs text-slate-500">{p.description}</div>}
                    </td>
                    <td className="px-4 py-2.5 tabular-nums">{p.revisionCount ?? 0}</td>
                    <td className="px-4 py-2.5"><VerdictBadge verdict={p.lastVerdict} /></td>
                    <td className="px-4 py-2.5 tabular-nums">{p.lastScore ?? '—'}</td>
                    <td className="px-4 py-2.5 text-slate-500">{fmtTime(p.lastRunAt)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
      <Card title={t('projects.new')}>
        <form
          className="space-y-3"
          onSubmit={(e) => {
            e.preventDefault()
            if (name.trim()) create.mutate()
          }}
        >
          <Field label={t('projects.name')}>
            <input className={inputCls} value={name} onChange={(e) => setName(e.target.value)} placeholder={t('projects.namePh')} required maxLength={200} />
          </Field>
          <Field label={t('projects.desc')}>
            <textarea className={inputCls} rows={3} value={desc} onChange={(e) => setDesc(e.target.value)} placeholder={t('projects.descPh')} />
          </Field>
          <ErrorBox error={create.error} />
          <Button type="submit" disabled={!name.trim() || create.isPending} className="w-full">
            {create.isPending ? t('projects.creating') : t('projects.create')}
          </Button>
        </form>
      </Card>
    </div>
  )
}
