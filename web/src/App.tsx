import { Link, Route, Routes } from 'react-router-dom'
import DesktopServer from './components/DesktopServer'
import { isDesktop } from './desktop'
import { LangSwitch, useT } from './i18n'
import Logo from './Logo'
import ProjectPage from './pages/ProjectPage'
import ProjectsPage from './pages/ProjectsPage'
import GuidePage from './pages/GuidePage'
import RunPage from './pages/RunPage'

export default function App() {
  const t = useT()
  return (
    <div className="flex min-h-full flex-col">
      <header className="border-b border-slate-200 bg-white">
        <div className="mx-auto flex h-14 max-w-7xl items-center gap-3 px-4">
          <Link to="/" className="flex items-center gap-2 font-semibold text-slate-900">
            <Logo />
            <span className="font-serif text-lg tracking-[0.18em] text-slate-900">PROBATIO</span>
          </Link>
          <span className="hidden text-sm text-slate-500 sm:inline">{t('app.tagline')}</span>
          <nav className="ml-auto flex items-center gap-3">
            {isDesktop && <DesktopServer />}
            <Link to="/guide" className="text-sm font-medium text-slate-600 hover:text-slate-900">{t('nav.guide')}</Link>
            <LangSwitch />
          </nav>
        </div>
      </header>
      <main className="mx-auto w-full max-w-7xl flex-1 px-4 py-6">
        <Routes>
          <Route path="/" element={<ProjectsPage />} />
          <Route path="/projects/:id" element={<ProjectPage />} />
          <Route path="/runs/:id" element={<RunPage />} />
          <Route path="/guide" element={<GuidePage />} />
          <Route path="*" element={<div className="text-sm text-slate-500">{t('app.notFound')} <Link className="text-indigo-600" to="/">{t('app.backToProjects')}</Link></div>} />
        </Routes>
      </main>
      <footer className="border-t border-slate-200 bg-white py-3 text-center text-xs text-slate-400">
        Probatio · <i>{t('app.motto')}</i>
      </footer>
    </div>
  )
}
