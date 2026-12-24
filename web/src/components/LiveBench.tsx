// Live control of the real board from the browser: Web Serial to firmware/bringup, in bring-up or command mode.
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useRef, useState } from 'react'
import { api, type GPIOMap, type GPIOPin } from '../api'
import { desktop, desktopInfo, desktopSerialPort, isDesktop } from '../desktop'
import { useT } from '../i18n'
import { BoardLink, BringupParser, kv, portLabel, webSerial, type BenchStep, type Reply } from '../serial'
import { Card, cx } from '../ui'

type Mode = 'idle' | 'starting' | 'bringup' | 'command'
const MAX_CONSOLE = 64 << 10

interface PinState { text: string; ok: boolean; warn?: boolean }

export default function LiveBench({ revisionId, gpio }: { revisionId: number; gpio?: GPIOMap }) {
  const t = useT()
  const qc = useQueryClient()
  const serial = webSerial()
  const [link, setLink] = useState<BoardLink | null>(null)
  const [label, setLabel] = useState('')
  const [mode, setMode] = useState<Mode>('idle')
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [consoleText, setConsole] = useState('')
  const [input, setInput] = useState('')
  const [steps, setSteps] = useState<BenchStep[]>([])
  const [verdict, setVerdict] = useState('')
  const [saved, setSaved] = useState<number | null>(null)
  const [info, setInfo] = useState<Record<string, string>>({})
  const [armed, setArmed] = useState(false)
  const [duty, setDuty] = useState(0)
  const [target, setTarget] = useState(10)
  const [pins, setPins] = useState<Record<number, PinState>>({})
  const [manual, setManual] = useState('')
  const [i2c, setI2c] = useState('')
  const [showAll, setShowAll] = useState(false)
  const [portPath, setPortPath] = useState('')
  const ports = useQuery({ queryKey: ['desktop', 'serialPorts'], queryFn: desktop.serialPorts, enabled: isDesktop && desktopInfo().serial && !link, refetchInterval: 2000 })
  const chosenPort = ports.data?.includes(portPath) ? portPath : (ports.data?.[0] ?? '')
  const linkRef = useRef<BoardLink | null>(null)
  const session = useRef({ parser: new BringupParser(), started: 0, log: '', uploading: false })
  const consoleEl = useRef<HTMLPreElement>(null)

  const resetSession = () => {
    session.current = { parser: new BringupParser(), started: Date.now(), log: '', uploading: false }
    setSteps([])
    setVerdict('')
    setSaved(null)
  }

  const upload = useCallback(
    async (l: BoardLink) => {
      const s = session.current
      if (s.uploading) return
      s.uploading = true
      try {
        const r = await api.createBench(revisionId, {
          port: portLabel(l.port),
          firmware: '',
          verdict: (s.parser.verdict || 'ABORTED') as 'PASS',
          steps: s.parser.steps,
          startedAt: new Date(s.started || Date.now()).toISOString(),
          finishedAt: new Date().toISOString(),
          log: s.log.slice(-(256 << 10)),
        })
        setSaved(r.id)
        qc.invalidateQueries({ queryKey: ['bench', revisionId] })
      } catch (e) {
        setError(t('live.saveFailed', { msg: e instanceof Error ? e.message : String(e) }))
      }
    },
    [revisionId, qc, t],
  )

  // Close the port when leaving the page; the reset in close() leaves the motor off.
  useEffect(() => () => void linkRef.current?.close(), [])
  useEffect(() => {
    const off = () => void linkRef.current?.stop()
    window.addEventListener('pagehide', off)
    return () => window.removeEventListener('pagehide', off)
  }, [])
  useEffect(() => {
    const el = consoleEl.current
    if (el) el.scrollTop = el.scrollHeight
  }, [consoleText])

  // Command mode keeps ARM alive with PING; the board turns the motor off by itself 3 s after the last one.
  useEffect(() => {
    if (mode !== 'command' || !link) return
    const id = setInterval(async () => {
      const r = await link.command('PING', 1500)
      if (r.ok) {
        const v = kv(r.text)
        setArmed(v.armed === '1')
        setDuty(Number(v.duty ?? 0))
      }
    }, 1000)
    return () => clearInterval(id)
  }, [mode, link])

  const connect = async () => {
    setError('')
    setNotice('')
    try {
      const port = isDesktop ? desktopSerialPort(chosenPort) : await serial!.requestPort()
      const l = await BoardLink.open(port)
      linkRef.current = l
      setLabel(portLabel(port))
      setConsole('')
      l.on((e) => {
        if (e.kind === 'data') {
          session.current.log += e.text
          setConsole((c) => (c + e.text).slice(-MAX_CONSOLE))
        } else if (e.kind === 'line') {
          const p = session.current.parser
          const before = p.verdict
          p.line(e.text)
          if (e.text.trim() === 'Probatio board bring-up') {
            session.current.log = e.text + '\n'
            session.current.started = Date.now()
          }
          setSteps([...p.steps])
          if (!before && p.verdict) {
            setVerdict(p.verdict)
            void upload(l)
          }
          if (e.text.startsWith('EVENT off')) {
            setArmed(false)
            setDuty(0)
            setNotice(t('live.idleOff'))
          }
        } else {
          linkRef.current = null
          setLink(null)
          setMode('idle')
          setArmed(false)
          setDuty(0)
          if (e.error) setError(t('live.lost', { msg: e.error }))
        }
      })
      setLink(l)
    } catch (e) {
      if (e instanceof Error && e.name === 'NotFoundError') return // the user closed the port picker
      setError(e instanceof Error ? e.message : String(e))
    }
  }

  const start = async (m: 'bringup' | 'command') => {
    if (!link) return
    setError('')
    setNotice('')
    setMode('starting')
    resetSession()
    setPins({})
    setI2c('')
    const ok = await link.start(m)
    if (!ok) {
      setMode('idle')
      setError(t('live.noFirmware'))
      return
    }
    if (m === 'command') {
      const r = await link.command('INFO')
      setInfo(r.ok ? kv(r.text) : {})
    }
    setMode(m)
  }

  const stop = async () => {
    if (!link) return
    await link.stop()
    setArmed(false)
    setDuty(0)
    setMode('idle')
    setNotice(t('live.stopped'))
  }

  const disconnect = async () => {
    await link?.close()
  }

  const sendLine = async () => {
    if (!link) return
    await link.write(input + '\r')
    setInput('')
  }

  const motor = info.pwm != null ? Number(info.pwm) : -1
  const maxDuty = Number(info.max_duty ?? 0)

  const pinCmd = async (g: number, cmd: string) => {
    if (!link) return
    const r: Reply = await link.command(cmd)
    let warn = false
    if (r.ok) {
      const m = /OUT (\d) read=(\d)/.exec(r.text)
      warn = !!m && m[1] !== m[2]
    }
    setPins((p) => ({ ...p, [g]: { ok: r.ok, warn, text: r.ok ? r.text : `${r.code}: ${r.text}` } }))
  }

  const motorCmd = async (cmd: string) => {
    if (!link) return
    const r = await link.command(cmd)
    if (!r.ok) setNotice(`${r.code}: ${r.text}`)
    const p = await link.command('PING')
    if (p.ok) {
      const v = kv(p.text)
      setArmed(v.armed === '1')
      setDuty(Number(v.duty ?? 0))
    }
    if (r.ok && cmd.startsWith('PWM')) setPins((s) => ({ ...s, [motor]: { ok: true, text: r.text } }))
  }

  if (isDesktop ? !desktopInfo().serial : !serial) {
    return (
      <Card title={t('live.title')}>
        <p className="text-sm text-slate-600">{t(isDesktop ? 'live.unsupportedDesktop' : 'live.unsupported')}</p>
      </Card>
    )
  }

  const rows: GPIOPin[] = (gpio?.pins ?? []).filter((p) => showAll || p.net || p.gpio === motor)

  return (
    <Card
      title={t('live.title')}
      actions={link && <span className="rounded bg-emerald-100 px-2 py-0.5 text-xs font-medium text-emerald-800">{label}</span>}
    >
      <div className="space-y-3 text-sm">
        {!link ? (
          <div className="space-y-2">
            <p className="text-slate-600">{t('live.intro')}</p>
            <div className="flex flex-wrap items-center gap-2">
              {isDesktop && ports.data && ports.data.length > 0 && (
                <select aria-label={t('live.port')} value={chosenPort} onChange={(e) => setPortPath(e.target.value)} className="rounded-lg border border-slate-300 px-2 py-1.5 font-mono text-xs">
                  {ports.data.map((p) => <option key={p}>{p}</option>)}
                </select>
              )}
              <button disabled={isDesktop && !chosenPort} onClick={connect} className="rounded-lg bg-indigo-600 px-3 py-1.5 font-medium text-white hover:bg-indigo-700 disabled:opacity-50">{t('live.connect')}</button>
              {isDesktop && ports.data?.length === 0 && <span className="text-xs text-slate-500">{t('live.noPorts')}</span>}
            </div>
          </div>
        ) : (
          <div className="flex flex-wrap items-center gap-2">
            <button disabled={mode === 'starting'} onClick={() => start('bringup')} className="rounded-lg bg-indigo-600 px-3 py-1.5 font-medium text-white hover:bg-indigo-700 disabled:opacity-50">{t('live.runBringup')}</button>
            <button disabled={mode === 'starting'} onClick={() => start('command')} className="rounded-lg border border-indigo-300 px-3 py-1.5 font-medium text-indigo-700 hover:bg-indigo-50 disabled:opacity-50">{t('live.commandMode')}</button>
            <button onClick={disconnect} className="rounded-lg px-3 py-1.5 text-slate-600 hover:bg-slate-100">{t('live.disconnect')}</button>
            <button onClick={stop} className="ml-auto rounded-lg bg-rose-600 px-4 py-1.5 font-bold tracking-wide text-white shadow hover:bg-rose-700">{t('live.stop')}</button>
          </div>
        )}
        {error && <p className="rounded bg-rose-50 px-2 py-1 text-rose-700">{error}</p>}
        {notice && <p className="rounded bg-amber-50 px-2 py-1 text-amber-800">{notice}</p>}
        {mode === 'starting' && <p className="text-slate-500">{t('live.starting')}</p>}

        {(mode === 'bringup' || steps.length > 0) && (
          <div>
            <div className="mb-1 flex items-center gap-2 text-xs text-slate-500">
              <span>{t('live.steps')}</span>
              {verdict && <b className={cx(verdict === 'PASS' ? 'text-emerald-700' : verdict === 'FAIL' ? 'text-rose-700' : 'text-amber-700')}>{verdict}</b>}
              {saved != null && <span>{t('live.saved', { id: saved })}</span>}
            </div>
            <div className="flex flex-wrap gap-1">
              {steps.map((s, i) => (
                <span key={i} title={s.detail} className={cx('rounded px-2 py-0.5 font-mono text-xs', s.result === 'PASS' ? 'bg-emerald-100 text-emerald-800' : s.result === 'FAIL' ? 'bg-rose-100 text-rose-800' : s.result === 'SKIP' ? 'bg-amber-100 text-amber-800' : 'bg-slate-100 text-slate-600')}>
                  {s.name} {s.result}
                </span>
              ))}
            </div>
          </div>
        )}

        {mode === 'command' && (
          <div className="space-y-3">
            {motor >= 0 && (
              <div className={cx('rounded-lg border p-3', armed ? 'border-rose-300 bg-rose-50' : 'border-slate-200')}>
                <div className="mb-2 flex flex-wrap items-center gap-2">
                  <b>{t('live.motor', { gpio: motor })}</b>
                  <span className={cx('rounded px-1.5 text-xs font-semibold', armed ? 'bg-rose-600 text-white' : 'bg-slate-200 text-slate-700')}>{armed ? t('live.armed') : t('live.disarmed')}</span>
                  <span className="text-xs text-slate-600">{t('live.duty', { d: duty })}</span>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  {armed ? (
                    <button onClick={() => motorCmd('OFF')} className="rounded border border-slate-300 px-2 py-1 text-xs">{t('live.disarm')}</button>
                  ) : (
                    <button onClick={() => motorCmd('ARM')} className="rounded bg-rose-600 px-2 py-1 text-xs font-semibold text-white">ARM</button>
                  )}
                  <input type="range" min={0} max={maxDuty} value={Math.min(target, maxDuty)} onChange={(e) => setTarget(Number(e.target.value))} className="w-40" />
                  <span className="w-10 text-xs tabular-nums">{Math.min(target, maxDuty)} %</span>
                  <button disabled={!armed} onClick={() => motorCmd(`PWM ${Math.min(target, maxDuty)}`)} className="rounded bg-indigo-600 px-2 py-1 text-xs text-white disabled:opacity-40">{t('live.setPwm')}</button>
                  <button onClick={() => motorCmd('PWM 0')} className="rounded border border-slate-300 px-2 py-1 text-xs">PWM 0</button>
                </div>
                <p className="mt-2 text-xs text-slate-600">{t('live.motorNote', { max: maxDuty })}</p>
              </div>
            )}

            {gpio ? (
              <div>
                <div className="mb-1 flex items-center justify-between text-xs text-slate-500">
                  <span>{t('live.pinsFrom', { src: gpio.source })}</span>
                  <label className="flex items-center gap-1"><input type="checkbox" checked={showAll} onChange={(e) => setShowAll(e.target.checked)} />{t('live.showAll')}</label>
                </div>
                <div className="overflow-x-auto">
                  <table className="w-full text-xs">
                    <thead className="text-left text-slate-500">
                      <tr><th className="py-1">GPIO</th><th>{t('fw.col.pin')}</th><th>{t('fw.col.net')}</th><th>{t('live.actions')}</th><th>{t('live.reading')}</th></tr>
                    </thead>
                    <tbody className="divide-y divide-slate-100">
                      {rows.map((p) => (
                        <PinRow key={p.gpio} p={p} motor={p.gpio === motor} armed={armed} state={pins[p.gpio]} run={pinCmd} />
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>
            ) : (
              <p className="text-xs text-slate-500">{t('live.noMap')}</p>
            )}

            <div className="flex flex-wrap items-center gap-2 text-xs">
              <input value={manual} onChange={(e) => setManual(e.target.value.replace(/\D/g, '').slice(0, 2))} placeholder="GPIO" className="w-16 rounded border border-slate-300 px-2 py-1" />
              {manual !== '' && (
                <>
                  <button onClick={() => pinCmd(Number(manual), `GPIO ${manual} IN`)} className="rounded border px-2 py-1">{t('live.read')}</button>
                  <button onClick={() => pinCmd(Number(manual), `GPIO ${manual} OUT 0`)} className="rounded border px-2 py-1">OUT 0</button>
                  <button onClick={() => pinCmd(Number(manual), `GPIO ${manual} OUT 1`)} className="rounded border px-2 py-1">OUT 1</button>
                  <button onClick={() => pinCmd(Number(manual), `ADC ${manual}`)} className="rounded border px-2 py-1">ADC</button>
                  {pins[Number(manual)] && <span className={cx('font-mono', pins[Number(manual)].ok ? 'text-slate-700' : 'text-rose-700')}>{pins[Number(manual)].text}</span>}
                </>
              )}
              <button
                onClick={async () => {
                  const r = await link!.command('I2C SCAN', 8000)
                  setI2c(r.ok ? r.text : `${r.code}: ${r.text}`)
                }}
                className="ml-auto rounded border px-2 py-1"
              >
                I2C SCAN
              </button>
              {i2c && <span className="font-mono">{i2c}</span>}
            </div>
          </div>
        )}

        {link && (
          <>
            <pre ref={consoleEl} className="h-56 overflow-auto whitespace-pre-wrap rounded bg-slate-900 p-2 text-xs text-slate-100">{consoleText || t('live.waiting')}</pre>
            <form
              className="flex gap-2"
              onSubmit={(e) => {
                e.preventDefault()
                void sendLine()
              }}
            >
              <input value={input} onChange={(e) => setInput(e.target.value)} placeholder={t('live.inputHint')} className="min-w-0 flex-1 rounded border border-slate-300 px-2 py-1 font-mono text-xs" />
              <button className="rounded bg-slate-800 px-3 py-1 text-xs text-white">{t('live.send')}</button>
            </form>
          </>
        )}
      </div>
    </Card>
  )
}

function PinRow({ p, motor, armed, state, run }: { p: GPIOPin; motor: boolean; armed: boolean; state?: PinState; run: (g: number, cmd: string) => void }) {
  const t = useT()
  const g = p.gpio
  const btn = 'rounded border border-slate-300 px-1.5 py-0.5 hover:bg-slate-50 disabled:opacity-30'
  const adc = g >= 32 && g <= 39 && !motor
  return (
    <tr className={cx(motor && 'bg-rose-50/60')}>
      <td className="py-1 tabular-nums">{g}</td>
      <td className="font-mono">{p.pin}</td>
      <td className="font-mono">
        {p.net ?? '—'}
        {p.drives && <span className="ml-1 text-slate-500">→ {p.drives}</span>}
        {motor && <span className="ml-1 rounded bg-rose-100 px-1 text-rose-700">{t('live.motorTag')}</span>}
      </td>
      <td className="space-x-1 whitespace-nowrap">
        {p.reserved ? (
          <span className="text-slate-400">{t(p.reserved === 'flash' ? 'live.reservedFlash' : 'live.reservedConsole')}</span>
        ) : (
          <>
            <button className={btn} onClick={() => run(g, `GPIO ${g} IN`)}>{t('live.read')}</button>
            {!p.inputOnly && !motor && <button className={btn} onClick={() => run(g, `GPIO ${g} IN UP`)}>{t('live.readPullup')}</button>}
            {!p.inputOnly && <button className={btn} onClick={() => run(g, `GPIO ${g} OUT 0`)}>0</button>}
            {!p.inputOnly && <button className={btn} disabled={motor && !armed} title={motor && !armed ? t('live.needArm') : undefined} onClick={() => run(g, `GPIO ${g} OUT 1`)}>1</button>}
            {adc && <button className={btn} onClick={() => run(g, `ADC ${g}`)}>ADC</button>}
          </>
        )}
      </td>
      <td className={cx('font-mono', !state ? 'text-slate-400' : !state.ok ? 'text-rose-700' : state.warn ? 'text-amber-700' : 'text-slate-800')}>
        {state ? state.text : '—'}
        {state?.warn && <span className="ml-1">{t('live.mismatch')}</span>}
      </td>
    </tr>
  )
}
