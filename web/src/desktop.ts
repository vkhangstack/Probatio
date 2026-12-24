// Bridge to the desktop app (desktop/, Wails). `vite build --mode desktop` turns it on; in the browser
// build isDesktop is false and nothing here runs.
import type { SerialPortLike } from './serial'

export const isDesktop = import.meta.env.MODE === 'desktop'

export interface DesktopInfo { version: string; serial: boolean }
export interface ServerStatus {
  url: string
  /** The app's own server is in use. */
  local: boolean
  localAvailable: boolean
  ok: boolean
  error?: string
}

interface WailsRuntime {
  Browser: { OpenURL(url: string): Promise<void> }
  Call: { ByName(name: string, ...args: unknown[]): Promise<unknown> }
  Events: { On(name: string, fn: (e: { data: unknown }) => void): () => void }
}

let runtime: WailsRuntime | null = null
let info: DesktopInfo = { version: '', serial: false }

/** Loads the Wails runtime served by the app itself. Call once, before rendering. */
export async function initDesktop() {
  const url = '/wails/runtime.js'
  runtime = (await import(/* @vite-ignore */ url)) as WailsRuntime
  info = await call<DesktopInfo>('Init')
}

export const desktopInfo = () => info

async function call<T>(method: string, ...args: unknown[]): Promise<T> {
  if (!runtime) throw new Error('desktop runtime not loaded')
  return (await runtime.Call.ByName(`main.Desktop.${method}`, ...args)) as T
}

export const desktop = {
  server: () => call<ServerStatus>('Server'),
  /** '' means the app's own server. */
  setServer: (address: string) => call<ServerStatus>('SetServer', address),
  /** Asks where to save; resolves with the path, or '' when cancelled. */
  saveRevisionFile: (revisionId: number, fileId: number, name: string) => call<string>('SaveRevisionFile', revisionId, fileId, name),
  serialPorts: () => call<string[]>('SerialPorts'),
}

/** Opens a web page in the user's browser; the app window has no tabs. */
export const openInBrowser = (url: string) => void runtime?.Browser.OpenURL(url)

const toBase64 = (b: Uint8Array) => btoa(String.fromCharCode(...b))
const fromBase64 = (s: string) => Uint8Array.from(atob(s), (c) => c.charCodeAt(0))

/** A native serial port with the same shape as a Web Serial one, so BoardLink drives both. */
export function desktopSerialPort(path: string): SerialPortLike {
  // Go tags every event with the id, so a page never reads an earlier connection's data.
  const id = crypto.randomUUID()
  let unsubscribe = () => {}
  const port: SerialPortLike = {
    name: path,
    readable: null,
    writable: null,
    async open({ baudRate }) {
      port.readable = new ReadableStream<Uint8Array>({
        start(c) {
          const offData = runtime!.Events.On('serial:data', (e) => {
            const d = e.data as { id: string; data: string }
            if (d.id === id) c.enqueue(fromBase64(d.data))
          })
          const offClosed = runtime!.Events.On('serial:closed', (e) => {
            const d = e.data as { id: string; error: string }
            if (d.id !== id) return
            unsubscribe()
            c.error(new Error(d.error))
          })
          unsubscribe = () => {
            offData()
            offClosed()
          }
        },
        cancel: () => unsubscribe(),
      })
      port.writable = new WritableStream<Uint8Array>({ write: (b) => call<void>('SerialWrite', id, toBase64(b)) })
      try {
        await call<void>('SerialOpen', id, path, baudRate)
      } catch (e) {
        unsubscribe()
        throw e
      }
    },
    async close() {
      unsubscribe()
      await call<void>('SerialClose', id)
    },
    setSignals: (s) => call<void>('SerialSignals', id, s.dataTerminalReady ?? false, s.requestToSend ?? false),
  }
  return port
}
