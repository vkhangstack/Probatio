// Talks to firmware/bringup on a real board through the browser's Web Serial API (Chrome/Edge, localhost or HTTPS).
// No React here, so it also runs under Node in web/test.

// ---------- the parts of Web Serial we use (not in TypeScript's DOM lib) ----------

export interface SerialPortLike {
  /** Device path, for ports opened by the desktop app. */
  name?: string
  readable: ReadableStream<Uint8Array> | null
  writable: WritableStream<Uint8Array> | null
  open(o: { baudRate: number }): Promise<void>
  close(): Promise<void>
  setSignals(s: { dataTerminalReady?: boolean; requestToSend?: boolean }): Promise<void>
  getInfo?(): { usbVendorId?: number; usbProductId?: number }
}
interface SerialLike {
  requestPort(o?: object): Promise<SerialPortLike>
  addEventListener(type: 'disconnect', fn: (e: Event) => void): void
  removeEventListener(type: 'disconnect', fn: (e: Event) => void): void
}

export function webSerial(): SerialLike | null {
  const n = globalThis.navigator as unknown as { serial?: SerialLike } | undefined
  return n?.serial ?? null
}

// USB-UART bridges found on ESP32 DevKits.
const bridges: Record<number, string> = { 0x10c4: 'CP210x', 0x1a86: 'CH340', 0x0403: 'FTDI', 0x303a: 'ESP32 USB' }

export function portLabel(p: SerialPortLike): string {
  if (p.name) return p.name
  const i = p.getInfo?.() ?? {}
  if (i.usbVendorId == null) return 'Web Serial'
  const hex = (v?: number) => (v ?? 0).toString(16).padStart(4, '0')
  return `Web Serial ${bridges[i.usbVendorId] ?? 'USB'} ${hex(i.usbVendorId)}:${hex(i.usbProductId)}`
}

// ---------- BRINGUP lines (same rules as backend/internal/bench) ----------

export type StepResult = 'PASS' | 'FAIL' | 'SKIP' | 'BLOCKED' | 'NOT_RUN'
export interface BenchStep { name: string; result: StepResult; code: string; detail: string }

const stepRe = /^BRINGUP step=(\S+) result=(\S+) code=(\S+) detail="(.*)"$/
const verdictRe = /^BRINGUP verdict=(PASS|FAIL|INCOMPLETE)$/
const results = new Set(['PASS', 'FAIL', 'SKIP', 'BLOCKED', 'NOT_RUN'])

export class BringupParser {
  steps: BenchStep[] = []
  verdict: '' | 'PASS' | 'FAIL' | 'INCOMPLETE' = ''

  line(raw: string) {
    const s = raw.trim()
    if (s === 'Probatio board bring-up') {
      this.steps = []
      this.verdict = ''
      return
    }
    if (this.verdict) return
    const m = stepRe.exec(s)
    if (m && results.has(m[2])) {
      this.steps.push({ name: m[1], result: m[2] as StepResult, code: m[3], detail: m[4] })
      return
    }
    const v = verdictRe.exec(s)
    if (v) this.verdict = v[1] as BringupParser['verdict']
  }
}

// ---------- the link ----------

export interface Reply { ok: boolean; text: string; code?: string }
export type LinkEvent =
  | { kind: 'data'; text: string }
  | { kind: 'line'; text: string }
  | { kind: 'closed'; error?: string }

export const MODE_PROMPT = 'Type CMD within 3 s for command mode'
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))

/**
 * One open serial port. Commands are sent one at a time: the firmware flushes its input each time it
 * waits for a line, so a second command sent before the first reply would be lost.
 */
export class BoardLink {
  readonly port: SerialPortLike
  private reader: ReadableStreamDefaultReader<Uint8Array> | null = null
  private writer: WritableStreamDefaultWriter<Uint8Array> | null = null
  private enc = new TextEncoder()
  private partial = ''
  private listeners = new Set<(e: LinkEvent) => void>()
  private waiters: { test: (line: string) => boolean; resolve: (line: string | null) => void; timer: ReturnType<typeof setTimeout> }[] = []
  private queue: Promise<unknown> = Promise.resolve()
  closed = false

  private constructor(port: SerialPortLike) {
    this.port = port
  }

  /** Opens an already chosen port at 115200 8N1 with EN and GPIO0 released. */
  static async open(port: SerialPortLike): Promise<BoardLink> {
    await port.open({ baudRate: 115200 })
    const l = new BoardLink(port)
    await port.setSignals({ dataTerminalReady: false, requestToSend: false }).catch(() => {})
    l.writer = port.writable!.getWriter()
    void l.readLoop()
    return l
  }

  on(fn: (e: LinkEvent) => void): () => void {
    this.listeners.add(fn)
    return () => this.listeners.delete(fn)
  }

  private emit(e: LinkEvent) {
    for (const fn of this.listeners) fn(e)
  }

  private async readLoop() {
    const dec = new TextDecoder()
    let error: string | undefined
    try {
      this.reader = this.port.readable!.getReader()
      for (;;) {
        const { value, done } = await this.reader.read()
        if (done) break
        const text = dec.decode(value, { stream: true })
        this.emit({ kind: 'data', text })
        this.feed(text)
      }
    } catch (e) {
      error = e instanceof Error ? e.message : String(e)
    } finally {
      this.reader?.releaseLock()
      this.finish(error)
    }
  }

  private feed(text: string) {
    for (const c of text) {
      if (c === '\n' || c === '\r') {
        if (this.partial) this.gotLine(this.partial)
        this.partial = ''
      } else if (this.partial.length < 1024) {
        this.partial += c
      }
    }
    // Prompts end without a newline: "cmd> ", "…bring-up> ", "…in mV (10800-13200): ".
    if (this.partial.endsWith('> ') || this.partial.endsWith(': ')) this.gotLine(this.partial, true)
  }

  private gotLine(line: string, prompt = false) {
    if (!prompt) this.emit({ kind: 'line', text: line })
    const i = this.waiters.findIndex((w) => w.test(line))
    if (i >= 0) {
      const w = this.waiters.splice(i, 1)[0]
      clearTimeout(w.timer)
      w.resolve(line)
    }
  }

  /** Resolves with the first line (or prompt) matching test, or null after ms. */
  waitFor(test: (line: string) => boolean, ms: number): Promise<string | null> {
    return new Promise((resolve) => {
      if (this.closed) return resolve(null)
      const w = {
        test,
        resolve,
        timer: setTimeout(() => {
          const i = this.waiters.indexOf(w)
          if (i >= 0) {
            this.waiters.splice(i, 1)
            resolve(null)
          }
        }, ms),
      }
      this.waiters.push(w)
    })
  }

  async write(text: string) {
    if (this.closed || !this.writer) throw new Error('port closed')
    await this.writer.write(this.enc.encode(text))
  }

  /** Pulses EN low through the DevKit's auto-reset circuit, with GPIO0 high so the app boots. */
  async reset() {
    await this.port.setSignals({ dataTerminalReady: false, requestToSend: true })
    await sleep(120)
    await this.port.setSignals({ dataTerminalReady: false, requestToSend: false })
  }

  /** Resets the board and picks a mode at the firmware's startup prompt. */
  async start(mode: 'bringup' | 'command'): Promise<boolean> {
    const prompt = this.waitFor((l) => l.includes(MODE_PROMPT), 8000)
    await this.reset()
    if (!(await prompt)) return false
    if (mode === 'bringup') {
      await this.write('\r')
      return true
    }
    const ready = this.waitFor((l) => l.startsWith('CMD ready'), 3000)
    await this.write('CMD\r')
    return (await ready) != null
  }

  /** Sends one command and waits for its OK/ERR line. */
  command(line: string, ms = 3000): Promise<Reply> {
    const run = async (): Promise<Reply> => {
      const got = this.waitFor((l) => l.startsWith('OK') || l.startsWith('ERR'), ms)
      await this.write(line + '\r')
      const r = await got
      if (r == null) return { ok: false, text: 'no reply', code: 'timeout' }
      if (r.startsWith('OK')) return { ok: true, text: r.slice(2).trim() }
      const [, code = '', ...rest] = r.split(' ')
      return { ok: false, code, text: rest.join(' ') }
    }
    const p = this.queue.then(run, run)
    this.queue = p.catch(() => {})
    return p
  }

  /**
   * Leaves the motor off whatever the firmware is doing: Enter ends a bring-up prompt, OFF stops command
   * mode, and the reset releases the gate so R2 pulls it low.
   */
  async stop() {
    try {
      await this.write('\rOFF\r')
      await sleep(50)
      await this.reset()
    } catch {
      // the port is gone: the board's own idle timeout and the reset on unplug take over
    }
  }

  async close() {
    if (this.closed) return
    await this.stop()
    try {
      await this.reader?.cancel()
    } catch {
      /* already closed */
    }
    await sleep(0)
    try {
      this.writer?.releaseLock()
      await this.port.close()
    } catch {
      /* already closed */
    }
    this.finish()
  }

  private finish(error?: string) {
    if (this.closed) return
    this.closed = true
    for (const w of this.waiters.splice(0)) {
      clearTimeout(w.timer)
      w.resolve(null)
    }
    this.emit({ kind: 'closed', error })
  }
}

/** Parses "k=v k=v" from a reply such as "PONG armed=1 duty=30". */
export function kv(text: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const w of text.split(/\s+/)) {
    const i = w.indexOf('=')
    if (i > 0) out[w.slice(0, i)] = w.slice(i + 1)
  }
  return out
}
