import { useMutation, useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { api, type Load, type PartThermal, type Rail, type Regulator, type Scenario } from '../api'
import { useT } from '../i18n'
import { Button, ErrorBox, Field, inputCls } from '../ui'

const small = inputCls + ' py-1 text-xs'

function num(v: string): number {
  const n = parseFloat(v)
  return Number.isFinite(n) ? n : 0
}

function editable(s: Scenario): Scenario {
  return {
    ...s,
    rails: (s.rails ?? []).map((r) => ({ ...r, assumed: false })),
    loads: (s.loads ?? []).map((l) => ({ ...l, assumed: false })),
    regulators: s.regulators ?? [],
    parts: s.parts ?? [],
  }
}

const isDiode = (g: Regulator) => g.type === 'switch' && g.dropV !== undefined

// ScenarioEditor lets the user describe how the board is actually used.
export default function ScenarioEditor({ revisionId, initial, onRun }: { revisionId: number; initial: Scenario; onRun: (runId: number) => void }) {
  const t = useT()
  const meta = useQuery({ queryKey: ['scenario', revisionId], queryFn: () => api.suggestScenario(revisionId) })
  const profiles = useQuery({ queryKey: ['fab'], queryFn: api.fabProfiles })
  const [sc, setSc] = useState<Scenario>(() => editable(initial))
  const run = useMutation({ mutationFn: () => api.createRun(revisionId, { ...sc, assumed: undefined, assumedMsgs: undefined }), onSuccess: (r) => onRun(r.id) })

  const nets = meta.data?.nets ?? []
  const refs = meta.data?.parts.map((p) => p.ref).sort((a, b) => a.localeCompare(b, undefined, { numeric: true })) ?? []
  const set = <K extends keyof Scenario>(k: K, v: Scenario[K]) => setSc((s) => ({ ...s, [k]: v }))
  const upd = <T,>(list: T[] | null, i: number, patch: Partial<T>) => (list ?? []).map((x, j) => (j === i ? { ...x, ...patch } : x))

  return (
    <div className="space-y-5 text-sm">
      <datalist id="nets">{nets.map((n) => <option key={n} value={n} />)}</datalist>
      <datalist id="refs">{refs.map((r) => <option key={r} value={r} />)}</datalist>

      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <Field label={t('sc.ambient')}><input type="number" className={inputCls} value={sc.ambientC} onChange={(e) => set('ambientC', num(e.target.value))} /></Field>
        <Field label={t('sc.airflow')} hint={t('sc.airflowHint')}><input type="number" step="0.1" min="0" className={inputCls} value={sc.airflowMs} onChange={(e) => set('airflowMs', num(e.target.value))} /></Field>
        <Field label={t('sc.plating')}><input type="number" className={inputCls} value={sc.platingUm} onChange={(e) => set('platingUm', num(e.target.value))} /></Field>
        <Field label={t('sc.fab')}>
          <select className={inputCls} value={sc.fabProfile} onChange={(e) => set('fabProfile', e.target.value)}>
            {Object.entries(profiles.data ?? { [sc.fabProfile]: { name: sc.fabProfile } }).map(([k, v]) => <option key={k} value={k}>{v.name}</option>)}
          </select>
        </Field>
      </div>

      <Section title={t('sc.rails')} hint={t('sc.railsHint')} onAdd={() => set('rails', [...(sc.rails ?? []), { net: '', voltage: 0, source: [], maxDropPct: 5 }])}>
        {(sc.rails ?? []).map((r, i) => (
          <Row key={i} onRemove={() => set('rails', (sc.rails ?? []).filter((_, j) => j !== i))}>
            <input list="nets" className={small} placeholder={t('sc.ph.net')} value={r.net} onChange={(e) => set('rails', upd<Rail>(sc.rails, i, { net: e.target.value }))} />
            <input type="number" step="0.01" className={small} placeholder="V" value={r.voltage} onChange={(e) => set('rails', upd<Rail>(sc.rails, i, { voltage: num(e.target.value) }))} />
            <input className={small} placeholder={t('sc.ph.source')} value={r.source.join(',')} onChange={(e) => set('rails', upd<Rail>(sc.rails, i, { source: e.target.value.split(',').map((s) => s.trim()).filter(Boolean) }))} />
            <input type="number" step="0.5" className={small} placeholder={t('sc.ph.maxDrop')} value={r.maxDropPct} onChange={(e) => set('rails', upd<Rail>(sc.rails, i, { maxDropPct: num(e.target.value) }))} />
            <input type="number" step="0.1" className={small} placeholder={t('sc.ph.srcMax')} value={r.maxCurrentA ?? ''} onChange={(e) => set('rails', upd<Rail>(sc.rails, i, { maxCurrentA: num(e.target.value) }))} />
          </Row>
        ))}
        <Legend cols={[t('sc.col.net'), t('sc.col.volts'), t('sc.col.source'), t('sc.col.maxDrop'), t('sc.col.srcLimit')]} />
      </Section>

      <Section title={t('sc.loads')} hint={t('sc.loadsHint')} onAdd={() => set('loads', [...(sc.loads ?? []), { ref: '', net: '', returnNet: '', currentA: 0.1 }])}>
        {(sc.loads ?? []).map((l, i) => (
          <Row key={i} onRemove={() => set('loads', (sc.loads ?? []).filter((_, j) => j !== i))}>
            <input list="refs" className={small} placeholder="ref" value={l.ref} onChange={(e) => set('loads', upd<Load>(sc.loads, i, { ref: e.target.value }))} />
            <input list="nets" className={small} placeholder={t('sc.ph.supply')} value={l.net} onChange={(e) => set('loads', upd<Load>(sc.loads, i, { net: e.target.value }))} />
            <input list="nets" className={small} placeholder={t('sc.ph.return')} value={l.returnNet} onChange={(e) => set('loads', upd<Load>(sc.loads, i, { returnNet: e.target.value }))} />
            <input type="number" step="0.01" className={small} placeholder="A" value={l.currentA} onChange={(e) => set('loads', upd<Load>(sc.loads, i, { currentA: num(e.target.value) }))} />
          </Row>
        ))}
        <Legend cols={[t('sc.col.part'), t('sc.col.supply'), t('sc.col.return'), t('sc.col.amps')]} />
      </Section>

      <Section title={t('sc.regs')} hint={t('sc.regsHint')} onAdd={() => set('regulators', [...(sc.regulators ?? []), { ref: '', inNet: '', outNet: '', returnNet: '', type: 'linear' }])}>
        {(sc.regulators ?? []).map((g, i) => (
          <Row key={i} onRemove={() => set('regulators', (sc.regulators ?? []).filter((_, j) => j !== i))}>
            <input list="refs" className={small} placeholder="ref" value={g.ref} onChange={(e) => set('regulators', upd<Regulator>(sc.regulators, i, { ref: e.target.value }))} />
            <input list="nets" className={small} placeholder={t('sc.ph.in')} value={g.inNet} onChange={(e) => set('regulators', upd<Regulator>(sc.regulators, i, { inNet: e.target.value }))} />
            <input list="nets" className={small} placeholder={t('sc.ph.out')} value={g.outNet} onChange={(e) => set('regulators', upd<Regulator>(sc.regulators, i, { outNet: e.target.value }))} />
            <select className={small} value={g.type} onChange={(e) => set('regulators', upd<Regulator>(sc.regulators, i, { type: e.target.value as Regulator['type'] }))}>
              <option value="linear">{t('sc.type.linear')}</option>
              <option value="switching">{t('sc.type.switching')}</option>
              <option value="switch">{t('sc.type.switch')}</option>
            </select>
            <input
              type="number"
              step="0.01"
              className={small}
              placeholder={isDiode(g) ? t('sc.ph.vf') : g.type === 'switch' ? t('sc.ph.ron') : g.type === 'switching' ? t('sc.ph.eff') : t('sc.ph.iq')}
              value={(isDiode(g) ? g.dropV : g.type === 'switch' ? g.ronOhm : g.type === 'switching' ? g.efficiency : g.quiescentA) ?? ''}
              onChange={(e) => set('regulators', upd<Regulator>(sc.regulators, i, isDiode(g) ? { dropV: num(e.target.value) } : g.type === 'switch' ? { ronOhm: num(e.target.value) } : g.type === 'switching' ? { efficiency: num(e.target.value) } : { quiescentA: num(e.target.value) }))}
            />
          </Row>
        ))}
        <Legend cols={[t('sc.col.part'), t('sc.col.in'), t('sc.col.out'), t('sc.col.type'), t('sc.col.param')]} />
      </Section>

      <Section title={t('sc.parts')} hint={t('sc.partsHint')} onAdd={() => set('parts', [...(sc.parts ?? []), { ref: '' }])}>
        {(sc.parts ?? []).map((p, i) => (
          <Row key={i} onRemove={() => set('parts', (sc.parts ?? []).filter((_, j) => j !== i))}>
            <input list="refs" className={small} placeholder="ref" value={p.ref} onChange={(e) => set('parts', upd<PartThermal>(sc.parts, i, { ref: e.target.value }))} />
            <input type="number" step="0.01" className={small} placeholder={t('sc.ph.power')} value={p.powerW ?? ''} onChange={(e) => set('parts', upd<PartThermal>(sc.parts, i, { powerW: e.target.value === '' ? undefined : num(e.target.value) }))} />
            <input type="number" className={small} placeholder={t('sc.ph.theta')} value={p.thetaJB ?? ''} onChange={(e) => set('parts', upd<PartThermal>(sc.parts, i, { thetaJB: num(e.target.value) }))} />
            <input type="number" className={small} placeholder={t('sc.ph.max')} value={p.maxTempC ?? ''} onChange={(e) => set('parts', upd<PartThermal>(sc.parts, i, { maxTempC: num(e.target.value) }))} />
          </Row>
        ))}
        <Legend cols={[t('sc.col.part'), t('sc.col.power'), t('sc.col.theta'), t('sc.col.max')]} />
      </Section>

      <ErrorBox error={run.error} />
      <div className="flex items-center gap-3">
        <Button onClick={() => run.mutate()} disabled={run.isPending}>{run.isPending ? t('sc.queuing') : t('sc.run')}</Button>
        <Button variant="secondary" type="button" disabled={!meta.data} onClick={() => meta.data && setSc(editable(meta.data.scenario))}>{t('sc.reguess')}</Button>
        <span className="text-xs text-slate-500">{t('sc.runNote')}</span>
      </div>
    </div>
  )
}

function Section({ title, hint, onAdd, children }: { title: string; hint: string; onAdd: () => void; children: React.ReactNode }) {
  const t = useT()
  return (
    <div>
      <div className="mb-1.5 flex items-center justify-between">
        <div>
          <div className="text-xs font-semibold uppercase tracking-wide text-slate-600">{title}</div>
          <div className="text-xs text-slate-400">{hint}</div>
        </div>
        <Button variant="secondary" onClick={onAdd} type="button">{t('common.add')}</Button>
      </div>
      <div className="space-y-1.5">{children}</div>
    </div>
  )
}

function Row({ children, onRemove }: { children: React.ReactNode; onRemove: () => void }) {
  const t = useT()
  return (
    <div className="flex items-center gap-1.5">
      <div className="grid flex-1 grid-cols-5 gap-1.5">{children}</div>
      <button type="button" onClick={onRemove} className="px-1 text-slate-400 hover:text-rose-600" aria-label={t('common.remove')}>✕</button>
    </div>
  )
}

function Legend({ cols }: { cols: string[] }) {
  return (
    <div className="grid grid-cols-5 gap-1.5 pr-6 text-[10px] uppercase tracking-wide text-slate-400">
      {cols.map((c) => <span key={c}>{c}</span>)}
    </div>
  )
}
