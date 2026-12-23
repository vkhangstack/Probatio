// Shared heat-map colour ramp (blue → cyan → green → yellow → red).
export const RAMP: [number, [number, number, number]][] = [
  [0, [37, 99, 235]],
  [0.25, [6, 182, 212]],
  [0.5, [34, 197, 94]],
  [0.75, [250, 204, 21]],
  [1, [220, 38, 38]],
]

export function heatColor(t: number): [number, number, number] {
  const x = Math.max(0, Math.min(1, t))
  for (let i = 1; i < RAMP.length; i++) {
    const [p1, c1] = RAMP[i]
    const [p0, c0] = RAMP[i - 1]
    if (x <= p1) {
      const f = (x - p0) / (p1 - p0)
      return [0, 1, 2].map((k) => Math.round(c0[k] + (c1[k] - c0[k]) * f)) as [number, number, number]
    }
  }
  return RAMP[RAMP.length - 1][1]
}

export const rampCss = `linear-gradient(to right, ${RAMP.map(([p, c]) => `rgb(${c.join(',')}) ${p * 100}%`).join(',')})`

/** Renders a temperature grid into a canvas (one pixel per cell, transparent outside the board). */
export function heatCanvas(temps: (number | null)[][], lo: number, hi: number, alpha = 200): HTMLCanvasElement {
  const rows = temps.length
  const cols = rows ? temps[0].length : 0
  const c = document.createElement('canvas')
  c.width = Math.max(1, cols)
  c.height = Math.max(1, rows)
  const ctx = c.getContext('2d')!
  const img = ctx.createImageData(c.width, c.height)
  for (let j = 0; j < rows; j++) {
    for (let i = 0; i < cols; i++) {
      const v = temps[j][i]
      const o = (j * cols + i) * 4
      if (v == null) continue
      const [r, g, b] = heatColor(hi > lo ? (v - lo) / (hi - lo) : 0)
      img.data[o] = r
      img.data[o + 1] = g
      img.data[o + 2] = b
      img.data[o + 3] = alpha
    }
  }
  ctx.putImageData(img, 0, 0)
  return c
}
