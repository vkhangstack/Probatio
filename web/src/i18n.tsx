import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'
import { en, type Dict } from './locales/en'
import { messagesVi, renderTmpl } from './locales/messages'
import { vi } from './locales/vi'

export type Lang = 'en' | 'vi'
export const LANGS: { code: Lang; label: string; short: string }[] = [
  { code: 'en', label: 'English', short: 'EN' },
  { code: 'vi', label: 'Tiếng Việt', short: 'VI' },
]

const dicts: Record<Lang, Dict> = { en, vi }
const STORAGE_KEY = 'boardcheck.lang'

export type Key = keyof Dict
export type Vars = Record<string, string | number>

/** Replaces {name} placeholders. */
export function format(s: string, vars?: Vars): string {
  if (!vars) return s
  return s.replace(/\{(\w+)\}/g, (m, k) => (k in vars ? String(vars[k]) : m))
}

function initialLang(): Lang {
  const saved = typeof localStorage !== 'undefined' ? localStorage.getItem(STORAGE_KEY) : null
  if (saved === 'en' || saved === 'vi') return saved
  return typeof navigator !== 'undefined' && navigator.language.toLowerCase().startsWith('vi') ? 'vi' : 'en'
}

interface Ctx {
  lang: Lang
  setLang: (l: Lang) => void
  t: (key: Key, vars?: Vars) => string
  /** BCP-47 locale for dates and numbers. */
  locale: string
}

const I18nContext = createContext<Ctx | null>(null)

export function I18nProvider({ children }: { children: ReactNode }) {
  const [lang, setLangState] = useState<Lang>(initialLang)
  const setLang = useCallback((l: Lang) => {
    setLangState(l)
    localStorage.setItem(STORAGE_KEY, l)
  }, [])
  useEffect(() => {
    document.documentElement.lang = lang
  }, [lang])
  const value = useMemo<Ctx>(() => {
    const d = dicts[lang]
    return {
      lang,
      setLang,
      locale: lang === 'vi' ? 'vi-VN' : 'en-US',
      t: (key, vars) => format(d[key] ?? en[key] ?? key, vars),
    }
  }, [lang, setLang])
  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>
}

export function useI18n(): Ctx {
  const c = useContext(I18nContext)
  if (!c) throw new Error('useI18n outside I18nProvider')
  return c
}

export function useT() {
  return useI18n().t
}

export interface Coded {
  code?: string
  args?: Record<string, string> | null
}

/** Text for a coded server message in the current language; falls back to the server's English. */
export function useMsg() {
  const { lang } = useI18n()
  return useCallback(
    (m: Coded | null | undefined, part: 't' | 'd' | 'f', fallback: string): string => {
      if (lang === 'en' || !m?.code) return fallback
      const tm = messagesVi[m.code]
      const s = tm?.[part]
      return s ? renderTmpl(s, m.args ?? {}) : fallback
    },
    [lang],
  )
}

export function LangSwitch() {
  const { lang, setLang, t } = useI18n()
  return (
    <div className="inline-flex rounded-lg bg-slate-100 p-0.5 text-xs" role="group" aria-label={t('lang.label')}>
      {LANGS.map((l) => (
        <button
          key={l.code}
          title={l.label}
          aria-pressed={lang === l.code}
          onClick={() => setLang(l.code)}
          className={lang === l.code ? 'rounded-md bg-white px-2.5 py-1 font-semibold shadow-sm' : 'rounded-md px-2.5 py-1 font-medium text-slate-500 hover:text-slate-700'}
        >
          {l.short}
        </button>
      ))}
    </div>
  )
}
