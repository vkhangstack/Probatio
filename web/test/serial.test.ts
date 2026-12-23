// node --test test/  (Node 24 strips the types)
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { BoardLink, BringupParser, kv, type SerialPortLike } from '../src/serial.ts'

/** A port wired to a fake firmware that behaves like firmware/bringup: banner, mode prompt, command loop. */
function fakeBoard(opts: { dropInput?: boolean } = {}) {
  const enc = new TextEncoder()
  const dec = new TextDecoder()
  let toHost!: ReadableStreamDefaultController<Uint8Array>
  const sent: string[] = []
  const signals: { rts?: boolean }[] = []
  let mode: 'boot' | 'cmd' | 'bringup' = 'boot'
  let armed = false
  let duty = 0
  let line = ''
  const say = (s: string) => {
    try {
      toHost.enqueue(enc.encode(s))
    } catch {
      // the host closed the port
    }
  }
  const boot = () => {
    mode = 'boot'
    armed = false
    duty = 0
    setTimeout(() => say('ets Jun  8 2016\r\n\nProbatio board bring-up\nType CMD within 3 s for command mode, Enter to start bring-up> '), 5)
  }
  const answer = (l: string): string => {
    const w = l.toUpperCase().split(' ')
    if (w[0] === 'PING') return `OK PONG armed=${+armed} duty=${duty}`
    if (w[0] === 'ARM') return (armed = true), 'OK ARMED idle_ms=3000'
    if (w[0] === 'OFF') return (armed = false), (duty = 0), 'OK OFF'
    if (w[0] === 'PWM') return armed ? ((duty = +w[1]), `OK PWM ${duty} measured=${duty}`) : 'ERR not_armed send ARM first'
    return 'ERR unknown_command type HELP'
  }
  const port: SerialPortLike = {
    readable: new ReadableStream({ start: (c) => void (toHost = c) }),
    writable: new WritableStream({
      write(chunk) {
        for (const c of dec.decode(chunk)) {
          if (c !== '\r') {
            line += c
            continue
          }
          const l = line
          line = ''
          sent.push(l)
          if (mode === 'boot') {
            if (l === 'CMD') {
              mode = 'cmd'
              say('CMD\nCMD ready, type HELP\ncmd> ')
            } else {
              mode = 'bringup'
              say('\n\nBRINGUP step=boot result=PASS code=ok detail="clean reset"\nMeasure +12V at J1 to GND, in mV (10800-13200): ')
            }
          } else if (mode === 'cmd' && l) {
            if (opts.dropInput) continue
            setTimeout(() => say(`${l}\n${answer(l)}\ncmd> `), 2)
          } else if (mode === 'bringup' && l === '12000') {
            say('12000\n\nBRINGUP step=rails result=FAIL code=timeout detail="no reading for +5V"\nBRINGUP verdict=FAIL\n')
          }
        }
      },
    }),
    open: async () => {},
    close: async () => {},
    setSignals: async (s) => {
      signals.push({ rts: s.requestToSend })
      if (s.requestToSend === false && signals.at(-2)?.rts === true) boot()
    },
    getInfo: () => ({ usbVendorId: 0x10c4, usbProductId: 0xea60 }),
  }
  return { port, sent, signals, state: () => ({ armed, duty, mode }), unplug: () => toHost.error(new Error('device lost')) }
}

test('command mode: start, serialized commands, arm, stop', async () => {
  const b = fakeBoard()
  const link = await BoardLink.open(b.port)
  assert.equal(await link.start('command'), true)
  const [r1, r2, r3] = await Promise.all([link.command('PWM 30'), link.command('ARM'), link.command('PWM 30')])
  assert.deepEqual(r1, { ok: false, code: 'not_armed', text: 'send ARM first' })
  assert.equal(r2.ok, true)
  assert.equal(r3.text, 'PWM 30 measured=30')
  assert.deepEqual(kv((await link.command('PING')).text), { armed: '1', duty: '30' })
  assert.deepEqual(b.sent.slice(-4), ['PWM 30', 'ARM', 'PWM 30', 'PING']) // in order, one at a time
  await link.stop()
  assert.equal(b.state().duty, 0)
  assert.equal(b.state().mode, 'boot') // and it was reset
  await link.close()
  assert.equal(link.closed, true)
})

test('a command with no reply times out instead of hanging', async () => {
  const b = fakeBoard({ dropInput: true })
  const link = await BoardLink.open(b.port)
  assert.equal(await link.start('command'), true)
  const r = await link.command('PING', 200)
  assert.deepEqual(r, { ok: false, text: 'no reply', code: 'timeout' })
})

test('bring-up mode feeds the parser', async () => {
  const b = fakeBoard()
  const link = await BoardLink.open(b.port)
  const p = new BringupParser()
  link.on((e) => e.kind === 'line' && p.line(e.text))
  const measure = link.waitFor((l) => l.startsWith('Measure'), 1000) // the prompt can arrive before start() returns
  assert.equal(await link.start('bringup'), true)
  assert.ok(await measure)
  const verdict = link.waitFor((l) => l.startsWith('BRINGUP verdict'), 1000)
  await link.write('12000\r')
  assert.ok(await verdict)
  assert.equal(p.verdict, 'FAIL')
  assert.deepEqual(p.steps.map((s) => `${s.name}:${s.result}:${s.code}`), ['boot:PASS:ok', 'rails:FAIL:timeout'])
})

test('unplugging closes the link and releases waiters', async () => {
  const b = fakeBoard()
  const link = await BoardLink.open(b.port)
  let closed: string | undefined
  link.on((e) => e.kind === 'closed' && (closed = e.error ?? 'none'))
  const pending = link.waitFor(() => false, 10_000)
  b.unplug()
  assert.equal(await pending, null)
  assert.equal(closed, 'device lost')
  await assert.rejects(link.write('PING\r'))
})

test('parser: banner restarts, lines after the verdict are ignored, bad results skipped', () => {
  const p = new BringupParser()
  p.line('BRINGUP step=boot result=FAIL code=brownout detail="x"')
  p.line('Probatio board bring-up')
  p.line('BRINGUP step=boot result=MAYBE code=x detail="y"')
  p.line('BRINGUP step=boot result=PASS code=ok detail="clean reset"')
  p.line('BRINGUP verdict=INCOMPLETE')
  p.line('BRINGUP step=pins result=FAIL code=late detail=""')
  assert.equal(p.verdict, 'INCOMPLETE')
  assert.deepEqual(p.steps, [{ name: 'boot', result: 'PASS', code: 'ok', detail: 'clean reset' }])
})
