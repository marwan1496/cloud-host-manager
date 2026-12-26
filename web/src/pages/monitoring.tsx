// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

import { Globe } from "lucide-react"
import { useState } from "react"
import { Link } from "react-router"
import { Empty, Page } from "@/components/bits"
import { Chart, Range, Stat, Stats } from "@/components/chart"
import { Badge } from "@/components/ui/badge"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Skeleton } from "@/components/ui/skeleton"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { bytes, kindName, useGet, when, type ServerStatus } from "@/lib/api"

type Health = { id: number; user_id: number; username: string; domain: string; kind: string; off: boolean; down_since: string | null; uptime: number | null; check_ms: number | null; hits: number; errors: number }
type Point = { at: string; cpu: number; load: number; mem: number; disk: number; net_in: number; net_out: number }
type Data = { sites: Health[]; points?: Point[]; alerts?: { body: string; level: string; link: string; at: string; ended_at: string | null }[]; server?: ServerStatus }

export function MonitoringPage() {
  const [range, setRange] = useState<"hour" | "day" | "week" | "month">("day")
  const q = useGet<Data>(`/monitoring?range=${range}`, { refetchInterval: 30_000 })
  const d = q.data, s = d?.server, p = d?.points
  const at = p?.map((x) => x.at) ?? []
  const label = (x: string) => new Date(x).toLocaleString(undefined, range === "hour" || range === "day" ? { hour: "2-digit", minute: "2-digit" } : range === "week" ? { weekday: "short", hour: "2-digit" } : { day: "numeric", month: "short" })
  const pct = (n: number) => `${Math.round(n)}%`
  const last = p?.[p.length - 1], open = d?.alerts?.filter((a) => !a.ended_at) ?? [], past = d?.alerts?.filter((a) => a.ended_at) ?? []
  const down = d?.sites.filter((x) => x.down_since && !x.off).length ?? 0
  return (
    <Page title="Monitoring" text={p ? "The server is measured and every website is opened once a minute. You get a notice when something goes wrong." : "Every website of your customers is opened once a minute."} actions={p && <Range value={range} onChange={setRange} options={{ hour: "1 hour", day: "24 hours", week: "7 days", month: "30 days" }} />}>
      {q.error ? <p className="text-destructive">{q.error.message}</p> : !d ? <Skeleton className="h-96" /> : <>
        {s && <Stats>
          <Stat label="Processor" value={last ? pct(last.cpu) : "Measuring"} note={`Load ${s.load.toFixed(2)} on ${s.cpus} cores`} />
          <Stat label="Memory" value={pct((s.mem_used / s.mem_total) * 100)} note={`${bytes(s.mem_used)} of ${bytes(s.mem_total)}`} />
          <Stat label="Disk" value={pct((s.disk_used / s.disk_total) * 100)} note={`${bytes(s.disk_total - s.disk_used)} free`} />
          <Stat label="Running for" value={s.uptime_sec > 172800 ? `${Math.floor(s.uptime_sec / 86400)} days` : s.uptime_sec < 7200 ? `${Math.floor(s.uptime_sec / 60)} min` : `${Math.floor(s.uptime_sec / 3600)} hours`} note={down ? `${down} ${down === 1 ? "website is" : "websites are"} down` : "All websites answer"} />
        </Stats>}
        {d.alerts && <Card><CardHeader><CardTitle>{open.length ? "Needs attention" : "No problems now"}</CardTitle>{!open.length && <CardDescription>All services run, and there is room for more.</CardDescription>}</CardHeader>
          {(open.length > 0 || past.length > 0) && <CardContent className="grid gap-4 text-sm">
            {open.length > 0 && <ul className="grid gap-2">{open.map((a, i) => <li key={i} className="flex flex-wrap items-center justify-between gap-2"><span className="flex items-center gap-2"><Badge variant={a.level === "bad" ? "destructive" : "secondary"}>{a.level === "bad" ? "Problem" : "Warning"}</Badge><Link className="hover:underline" to={a.link}>{a.body}</Link></span><span className="text-muted-foreground">since {when(a.at)}</span></li>)}</ul>}
            {past.length > 0 && <details><summary className="w-fit cursor-pointer text-muted-foreground hover:text-foreground">Solved ({past.length})</summary><ul className="mt-3 grid gap-2 text-muted-foreground">{past.map((a, i) => <li key={i} className="flex flex-wrap justify-between gap-2"><span>{a.body}</span><span>{when(a.at)} to {when(a.ended_at!)}</span></li>)}</ul></details>}
          </CardContent>}</Card>}
        {p && <div className="grid items-start gap-6 lg:grid-cols-2">
          <Card><CardContent><Chart title="Processor" at={at} label={label} format={pct} max={100} series={[{ name: "Busy", values: p.map((x) => x.cpu) }]} /></CardContent></Card>
          <Card><CardContent><Chart title="Memory" at={at} label={label} format={pct} max={100} series={[{ name: "Used", values: p.map((x) => x.mem) }]} /></CardContent></Card>
          <Card><CardContent><Chart title="Disk" at={at} label={label} format={pct} max={100} series={[{ name: "Full", values: p.map((x) => x.disk) }]} /></CardContent></Card>
          <Card><CardContent><Chart title="Network, per second" at={at} label={label} format={bytes} series={[{ name: "In", values: p.map((x) => x.net_in) }, { name: "Out", values: p.map((x) => x.net_out) }]} /></CardContent></Card>
        </div>}
        {s && <Card><CardHeader><CardTitle>Services</CardTitle></CardHeader><CardContent><ul className="grid gap-x-8 gap-y-2 text-sm sm:grid-cols-2 lg:grid-cols-3">{s.services.map((x) => <li key={x.name} className="flex justify-between gap-2">{x.name}<span className={x.active ? "text-good" : "text-destructive"}>{x.active ? "Running" : "Stopped"}</span></li>)}</ul></CardContent></Card>}
        <div className="grid gap-3"><h2 className="text-lg font-semibold">Websites in the last 24 hours</h2>
          {d.sites.length ? <div className="overflow-x-auto rounded-lg border"><Table><TableHeader><TableRow><TableHead className="pl-4">Website</TableHead><TableHead>Now</TableHead><TableHead className="text-right">Uptime</TableHead><TableHead className="text-right">Answer time</TableHead><TableHead className="text-right">Requests</TableHead><TableHead className="pr-4 text-right">Server errors</TableHead></TableRow></TableHeader>
            <TableBody>{d.sites.map((x) => <TableRow key={x.id} className="tabular-nums"><TableCell className="pl-4"><Link className="font-medium hover:underline" to={`/sites/${x.id}/stats?name=${encodeURIComponent(x.domain)}&account=${x.user_id}`}>{x.domain}</Link><span className="block text-xs text-muted-foreground">{kindName[x.kind]}, {x.username}</span></TableCell><TableCell>{x.off ? <span className="text-muted-foreground">Off</span> : x.down_since ? <span className="text-destructive">Down since {when(x.down_since)}</span> : <span className="text-good">Works</span>}</TableCell><TableCell className="text-right">{x.uptime == null ? "" : `${x.uptime.toFixed(x.uptime === 100 ? 0 : 2)}%`}</TableCell><TableCell className="text-right">{x.check_ms == null ? "" : `${x.check_ms} ms`}</TableCell><TableCell className="text-right">{x.hits.toLocaleString()}</TableCell><TableCell className="pr-4 text-right">{x.errors.toLocaleString()}</TableCell></TableRow>)}</TableBody></Table></div>
            : <Empty icon={Globe} title="No websites yet" text="They appear here as soon as an account adds one." />}</div>
      </>}
    </Page>
  )
}
