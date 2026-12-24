// Desktop app only: shows which Probatio server the app talks to and lets the user change it.
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { desktop, desktopInfo, isDesktop } from '../desktop'
import { useT } from '../i18n'
import { Button, ErrorBox, Field, cx, inputCls } from '../ui'

export function useServerStatus() {
  return useQuery({ queryKey: ['desktop', 'server'], queryFn: desktop.server, enabled: isDesktop, refetchInterval: 10_000 })
}

export default function DesktopServer() {
  const t = useT()
  const qc = useQueryClient()
  const nav = useNavigate()
  const status = useServerStatus()
  const dialog = useRef<HTMLDialogElement>(null)
  const [local, setLocal] = useState(true)
  const [address, setAddress] = useState('')
  const [error, setError] = useState<unknown>(null)
  const [busy, setBusy] = useState(false)
  const s = status.data
  const ok = s?.ok

  // Pages that failed while the server was down load again as soon as it answers.
  const wasOk = useRef<boolean | undefined>(undefined)
  useEffect(() => {
    if (ok && wasOk.current === false) void qc.invalidateQueries({ predicate: (q) => q.queryKey[0] !== 'desktop' })
    wasOk.current = ok
  }, [ok, qc])

  const open = () => {
    setLocal(s?.local ?? false)
    setAddress(s && !s.local ? s.url : '')
    setError(null)
    dialog.current?.showModal()
  }

  const save = async () => {
    setBusy(true)
    setError(null)
    try {
      const next = await desktop.setServer(local ? '' : address)
      if (next.url !== s?.url || next.local !== s?.local) {
        nav('/') // ids belong to the previous server
        void qc.resetQueries({ predicate: (q) => q.queryKey[0] !== 'desktop' })
      }
      qc.setQueryData(['desktop', 'server'], next)
      dialog.current?.close()
    } catch (e) {
      setError(e)
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
      <button onClick={open} title={s?.error ?? t('desktop.change')} className="flex max-w-64 items-center gap-1.5 rounded-lg px-2 py-1 text-xs text-slate-600 hover:bg-slate-100">
        <span className={cx('h-2 w-2 shrink-0 rounded-full', ok == null ? 'bg-slate-300' : ok ? 'bg-emerald-500' : 'bg-rose-500')} />
        <span className="truncate">{ok === false ? t('desktop.offline') : s?.local ? t('desktop.local') : (s?.url.replace(/^https?:\/\//, '') ?? '…')}</span>
      </button>
      <dialog ref={dialog} aria-labelledby="server-title" className="m-auto w-full max-w-md rounded-xl p-5 shadow-xl backdrop:bg-slate-900/40">
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault()
            void save()
          }}
        >
          <h2 id="server-title" className="font-semibold">{t('desktop.title')}</h2>
          {ok === false && <ErrorBox error={s!.local ? (s!.error ?? '') : t('desktop.unreachable', { url: s!.url, msg: s!.error ?? '' })} />}
          {s?.localAvailable && (
            <fieldset className="space-y-2 text-sm">
              <label className="flex items-start gap-2">
                <input type="radio" name="server" className="mt-1" checked={local} onChange={() => setLocal(true)} />
                <span>{t('desktop.local')}<span className="block text-xs text-slate-500">{t('desktop.localHint')}</span></span>
              </label>
              <label className="flex items-center gap-2">
                <input type="radio" name="server" checked={!local} onChange={() => setLocal(false)} />
                {t('desktop.other')}
              </label>
            </fieldset>
          )}
          {!local && <Field label={t('desktop.address')} hint={t('desktop.hint')}>
            <input className={inputCls} value={address} onChange={(e) => setAddress(e.target.value)} placeholder="http://localhost:8080" autoCapitalize="off" autoCorrect="off" spellCheck={false} required />
          </Field>}
          <ErrorBox error={error} />
          <div className="flex items-center justify-end gap-2">
            <span className="mr-auto text-xs text-slate-400">Probatio {desktopInfo().version}</span>
            <Button type="button" variant="ghost" onClick={() => dialog.current?.close()}>{t('common.cancel')}</Button>
            <Button type="submit" disabled={busy || (!local && !address.trim())}>{busy ? t('desktop.checking') : t('desktop.connect')}</Button>
          </div>
        </form>
      </dialog>
    </>
  )
}
