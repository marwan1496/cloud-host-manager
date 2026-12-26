// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

import { useEffect, useRef, useState } from "react"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"

export type Series = { name: string; values: (number | null)[] }
const colors = ["var(--series-1)", "var(--series-2)"]

/** Round steps for the axis: 1, 2 or 5 times a power of ten. */
function ticks(max: number) {
  if (max <= 0) return [0, 1]
  const raw = max / 4, p = 10 ** Math.floor(Math.log10(raw))
  const step = [1, 2, 5, 10].map((n) => n * p).find((n) => n >= raw)!
  const out = [0]
  while (out[out.length - 1] < max) out.push(+(out[out.length - 1] + step).toPrecision(12))
  return out
}

/** One measure over time, as a line or as bars, with a tooltip and the same numbers as a table. */
export function Chart({ title, at, series, format, label, kind = "line", max }: {
  title: string; at: string[]; series: Series[]; format: (n: number) => string; label: (at: string) => string; kind?: "line" | "bar"; max?: number
}) {
  const box = useRef<HTMLDivElement>(null)
  const [w, setW] = useState(0)
  const [hover, setHover] = useState<number | null>(null)
  useEffect(() => {
    if (!box.current) return
    const o = new ResizeObserver(([e]) => setW(e.contentRect.width))
    o.observe(box.current)
    return () => o.disconnect()
  }, [])
  const h = 190, top = 10, bottom = 26, n = at.length
  const ys = max ? [0, max / 2, max] : ticks(Math.max(0, ...series.flatMap((s) => s.values.map((v) => v ?? 0))))
  const left = Math.max(...ys.map((t) => format(t).length)) * 6.6 + 14
  const pw = Math.max(1, w - left - 8), ph = h - top - bottom, hi = ys[ys.length - 1]
  const slot = pw / Math.max(1, n)
  const x = (i: number) => left + (kind === "bar" || n < 2 ? slot * (i + 0.5) : (pw * i) / (n - 1))
  const y = (v: number) => top + ph - (v / hi) * ph
  const every = Math.max(1, Math.ceil(n / Math.max(2, Math.floor(pw / 76))))
  const line = (vs: (number | null)[]) => {
    let d = "", pen = false
    vs.forEach((v, i) => { if (v == null) pen = false; else { d += `${pen ? "L" : "M"}${x(i).toFixed(1)},${y(v).toFixed(1)}`; pen = true } })
    return d
  }
  const bw = Math.min(24, Math.max(1, slot - 2))
  const move = (cx: number) => {
    const r = box.current!.getBoundingClientRect(), p = cx - r.left - left
    setHover(n ? Math.max(0, Math.min(n - 1, kind === "bar" || n < 2 ? Math.floor(p / slot) : Math.round((p / pw) * (n - 1)))) : null)
  }
  return (
    <figure className="grid min-w-0 gap-2">
      <figcaption className="flex flex-wrap items-center justify-between gap-2 text-sm font-medium">{title}
        {series.length > 1 && <span className="flex gap-3 text-xs font-normal text-muted-foreground">{series.map((s, i) => <span key={s.name} className="flex items-center gap-1.5"><span className="h-0.5 w-3 rounded" style={{ background: colors[i] }} />{s.name}</span>)}</span>}
      </figcaption>
      <div ref={box} className="relative" onPointerMove={(e) => move(e.clientX)} onPointerLeave={() => setHover(null)}>
        {!n ? <p className="grid h-[190px] place-items-center text-sm text-muted-foreground">No measurements yet. They appear within a few minutes.</p> : w > 0 && (
          <svg width={w} height={h} role="img" aria-label={`${title}. The numbers are in the table below the chart.`} className="block text-muted-foreground">
            {ys.map((t) => <g key={t}><line x1={left} x2={w - 8} y1={y(t)} y2={y(t)} stroke="var(--border)" /><text x={left - 8} y={y(t) + 4} textAnchor="end" fontSize="11" fill="currentColor">{format(t)}</text></g>)}
            {at.map((a, i) => i % every === 0 && <text key={a} x={x(i)} y={h - 6} textAnchor={i === 0 && kind === "line" ? "start" : "middle"} fontSize="11" fill="currentColor">{label(a)}</text>)}
            {kind === "bar" ? series[0].values.map((v, i) => !!v && <path key={i} fill={colors[0]} opacity={hover == null || hover === i ? 1 : 0.55} d={bar(x(i) - bw / 2, y(v), bw, top + ph)} />)
              : <>{series.length === 1 && <path d={area(series[0].values, x, y, top + ph)} fill={colors[0]} opacity="0.1" />}{series.map((s, i) => <path key={s.name} d={line(s.values)} fill="none" stroke={colors[i]} strokeWidth="2" strokeLinejoin="round" strokeLinecap="round" />)}{series.map((s, i) => s.values.map((v, j) => v != null && s.values[j - 1] == null && s.values[j + 1] == null && <circle key={s.name + j} cx={x(j)} cy={y(v)} r="4" fill={colors[i]} />))}</>}
            {hover != null && kind === "line" && <><line x1={x(hover)} x2={x(hover)} y1={top} y2={top + ph} stroke="currentColor" opacity="0.4" />{series.map((s, i) => s.values[hover] != null && <circle key={s.name} cx={x(hover)} cy={y(s.values[hover]!)} r="4" fill={colors[i]} stroke="var(--card)" strokeWidth="2" />)}</>}
          </svg>
        )}
        {hover != null && w > 0 && n > 0 && (
          <div className="pointer-events-none absolute top-0 z-10 rounded-md border bg-popover px-2.5 py-1.5 text-xs whitespace-nowrap shadow-md" style={x(hover) > w / 2 ? { right: w - x(hover) + 10 } : { left: x(hover) + 10 }}>
            <p className="text-muted-foreground">{label(at[hover])}</p>
            {series.map((s, i) => <p key={s.name} className="flex items-center gap-1.5 tabular-nums"><span className="h-0.5 w-2.5 rounded" style={{ background: colors[i] }} />{s.values[hover] == null ? "No data" : <><b className="font-medium">{format(s.values[hover]!)}</b> {s.name.toLowerCase()}</>}</p>)}
          </div>
        )}
      </div>
      {n > 0 && <details className="text-xs text-muted-foreground"><summary className="w-fit cursor-pointer hover:text-foreground">Show as a table</summary>
        <div className="mt-2 max-h-60 overflow-auto rounded-md border"><Table><TableHeader><TableRow><TableHead>Time</TableHead>{series.map((s) => <TableHead key={s.name} className="text-right">{s.name}</TableHead>)}</TableRow></TableHeader>
          <TableBody>{at.map((a, i) => <TableRow key={a}><TableCell>{label(a)}</TableCell>{series.map((s) => <TableCell key={s.name} className="text-right tabular-nums">{s.values[i] == null ? "" : format(s.values[i]!)}</TableCell>)}</TableRow>)}</TableBody></Table></div></details>}
    </figure>
  )
}

const bar = (x: number, y: number, w: number, base: number) => {
  const r = Math.min(4, w / 2, base - y)
  return `M${x},${base}V${y + r}Q${x},${y} ${x + r},${y}H${x + w - r}Q${x + w},${y} ${x + w},${y + r}V${base}Z`
}

function area(vs: (number | null)[], x: (i: number) => number, y: (v: number) => number, base: number) {
  let d = "", from = -1
  for (let i = 0; i <= vs.length; i++) {
    const v = vs[i]
    if (v != null) { d += from < 0 ? `M${x(i)},${base}L${x(i)},${y(v)}` : `L${x(i)},${y(v)}`; if (from < 0) from = i }
    else if (from >= 0) { d += `L${x(i - 1)},${base}Z`; from = -1 }
  }
  return d
}

export const Stat = ({ label, value, note }: { label: string; value: string; note?: string }) => (
  <div className="bg-card p-4"><p className="text-sm text-muted-foreground">{label}</p><p className="mt-1 text-2xl font-semibold">{value}</p>{note && <p className="mt-0.5 text-xs text-muted-foreground">{note}</p>}</div>
)
export const Stats = ({ children }: { children: React.ReactNode }) => <div className="grid grid-cols-2 gap-px overflow-hidden rounded-lg border bg-border lg:grid-cols-4">{children}</div>

/** One row of filters above the charts. */
export function Range<T extends string>({ value, onChange, options }: { value: T; onChange: (v: T) => void; options: Record<T, string> }) {
  return (
    <div role="group" aria-label="Period" className="inline-flex rounded-lg bg-muted p-1">
      {(Object.keys(options) as T[]).map((k) => <button key={k} type="button" aria-pressed={k === value} onClick={() => onChange(k)} className="rounded-md px-3 py-1 text-sm text-muted-foreground transition-colors focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none aria-pressed:bg-background aria-pressed:text-foreground aria-pressed:shadow-sm">{options[k]}</button>)}
    </div>
  )
}
