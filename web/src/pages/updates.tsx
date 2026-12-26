// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

import { CheckCheck, Plus, RefreshCw, Trash2 } from "lucide-react"
import { useState } from "react"
import { Field, FormDialog, Page } from "@/components/bits"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { endNote, Toggle } from "@/pages/site"
import { date, daysLeft, langName, useChange, useGet, when } from "@/lib/api"

type Runtime = { id: number; lang: string; version: string; main: boolean; release: string; error: string; checked_at: string | null; sites: number; behind: number; eol: string }
type Software = { versions: Runtime[]; offers: { lang: string; version: string; eol: string }[]; history: { at: string; what: string; detail: string; ok: boolean }[]; auto: boolean; hours: string; last: string; running: boolean; panel: string }
type ServerSoftware = { packages: { name: string; from: string; to: string; security: boolean }[] | null; reboot: boolean; reboot_at: string; running: boolean; failed: boolean }

const End = ({ eol }: { eol: string }) => !eol ? <span className="text-muted-foreground">Not known</span> : daysLeft(eol) < 0 ? <span className="text-destructive">Ended {date(eol)}</span> : <span className={daysLeft(eol) < 90 ? "text-warn" : ""}>{date(eol)}</span>
const clock = (h: number) => `${String(h).padStart(2, "0")}:00`

export function UpdatesPage() {
  const q = useGet<Software>("/software", { refetchInterval: 5000 })
  const check = useChange("Checking for updates"), add = useChange("Downloading. This takes a few minutes."), main = useChange("Saved"), del = useChange("Version removed"), save = useChange("Saved")
  const [own, setOwn] = useState({ lang: "php", version: "" })
  const d = q.data
  if (q.error) return <Page title="Updates"><p className="text-destructive">{q.error.message}</p></Page>
  if (!d) return <Page title="Updates"><Skeleton className="h-96" /></Page>
  const [from, to] = d.hours ? d.hours.split("-") : ["", ""]
  return (
    <Page title="Updates" text="Websites stay on the version they chose and get its security fixes by themselves. If a website does not work after an update, the panel puts the old release back and tells you." actions={<Button disabled={d.running || check.isPending} onClick={() => check.mutate(["POST", "/software/check"])}><RefreshCw className={d.running ? "animate-spin" : ""} />{d.running ? "Updating…" : "Check and update now"}</Button>}>
      <Card><CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3"><div><CardTitle>Versions that websites can use</CardTitle><CardDescription className="mt-1">{d.last ? `Last check: ${when(d.last)}` : "The first check is running."}</CardDescription></div>
        <FormDialog trigger={<Button variant="outline" size="sm"><Plus />Add any version</Button>} title="Add a version" action="Add version" busy={add.isPending} submit={(close) => add.mutate(["POST", "/software", own], { onSuccess: close })}>
          <div className="grid gap-4 sm:grid-cols-2"><Field label="Software"><Select value={own.lang} onValueChange={(lang) => setOwn({ ...own, lang })}><SelectTrigger className="w-full" aria-label="Software"><SelectValue /></SelectTrigger><SelectContent>{Object.entries(langName).map(([k, n]) => <SelectItem key={k} value={k}>{n}</SelectItem>)}</SelectContent></Select></Field>
            <Field label="Version" id="own-v"><Input id="own-v" required placeholder={{ php: "7.4", node: "20", python: "3.12" }[own.lang]} value={own.version} onChange={(e) => setOwn({ ...own, version: e.target.value })} /></Field></div>
          <Alert><AlertTitle>Old versions are a risk</AlertTitle><AlertDescription>Versions such as PHP 7.4 get no security fixes any more. Use them only for a website that cannot move yet.</AlertDescription></Alert>
        </FormDialog></CardHeader>
        <CardContent className="grid gap-5"><div className="overflow-x-auto"><Table><TableHeader><TableRow><TableHead>Version</TableHead><TableHead>Installed release</TableHead><TableHead className="text-right">Websites</TableHead><TableHead>Security fixes until</TableHead><TableHead /></TableRow></TableHeader>
          <TableBody>{d.versions.map((v) => <TableRow key={v.id}><TableCell className="font-medium">{langName[v.lang]} {v.version}{v.main && <Badge variant="secondary" className="ml-2">Standard</Badge>}</TableCell>
            <TableCell className="max-w-xs whitespace-normal">{v.release || (v.error ? "" : <span className="text-muted-foreground">Downloading…</span>)}{v.behind > 0 && <span className="block text-xs text-muted-foreground">{v.behind} {v.behind === 1 ? "website is" : "websites are"} on an older release</span>}{v.error && <span className="line-clamp-2 text-xs text-destructive" title={v.error}>{v.error}</span>}</TableCell>
            <TableCell className="text-right tabular-nums">{v.sites}</TableCell><TableCell><End eol={v.eol} /></TableCell>
            <TableCell className="text-right whitespace-nowrap">{!v.main && <><Button size="sm" variant="ghost" disabled={!v.release || main.isPending} onClick={() => main.mutate(["POST", `/software/${v.id}/main`])}>Make standard</Button><Button size="icon" variant="ghost" className="size-8" aria-label={`Remove ${langName[v.lang]} ${v.version}`} disabled={v.sites > 0 || del.isPending} onClick={() => del.mutate(["DELETE", `/software/${v.id}`])}><Trash2 /></Button></>}</TableCell></TableRow>)}</TableBody></Table></div>
          {d.offers.length > 0 && <div className="grid gap-2 border-t pt-4"><p className="text-sm font-medium">Also available</p><div className="flex flex-wrap gap-2">{d.offers.map((o) => <Button key={o.lang + o.version} size="sm" variant="outline" disabled={add.isPending} title={o.eol ? `Security fixes until ${date(o.eol)}` : undefined} onClick={() => add.mutate(["POST", "/software", { lang: o.lang, version: o.version }])}><Plus />{langName[o.lang]} {o.version}{endNote(o)}</Button>)}</div></div>}
        </CardContent></Card>
      <ServerPart />
      <div className="grid items-start gap-6 lg:grid-cols-2">
        <Card><CardHeader><CardTitle>Automatic updates</CardTitle><CardDescription>Checked every six hours.</CardDescription></CardHeader><CardContent className="grid gap-5">
          <Toggle checked={d.auto} disabled={save.isPending} onChange={(auto) => save.mutate(["POST", "/software/settings", { auto, hours: d.hours }])} label="Move websites to security fixes by itself" hint="A website's owner can turn this off for one website." />
          <div className="grid grid-cols-2 gap-4"><Field label="Only from"><Hour value={from} any="Any time" onChange={(h) => save.mutate(["POST", "/software/settings", { auto: d.auto, hours: h === "" ? "" : `${h}-${to || (Number(h) + 4) % 24}` }])} /></Field>{from !== "" && <Field label="Until"><Hour value={to} onChange={(h) => save.mutate(["POST", "/software/settings", { auto: d.auto, hours: `${from}-${h}` }])} /></Field>}</div>
        </CardContent></Card>
        <Card><CardHeader><CardTitle>History</CardTitle><CardDescription>Panel version {d.panel}</CardDescription></CardHeader><CardContent>{d.history.length ? <ul className="grid max-h-80 gap-3 overflow-y-auto text-sm">{d.history.map((h, i) => <li key={i}><p className="flex justify-between gap-3"><span className="font-medium">{h.what}</span><span className="shrink-0 text-muted-foreground">{when(h.at)}</span></p><p className={h.ok ? "text-muted-foreground" : "text-destructive"}>{h.detail}</p></li>)}</ul> : <p className="text-sm text-muted-foreground">Nothing was updated yet.</p>}</CardContent></Card>
      </div>
    </Page>
  )
}

const Hour = ({ value, onChange, any }: { value: string; onChange: (h: string) => void; any?: string }) => (
  <Select value={value === "" ? "any" : value} onValueChange={(v) => onChange(v === "any" ? "" : v)}><SelectTrigger className="w-full" aria-label="Hour"><SelectValue /></SelectTrigger><SelectContent>{any && <SelectItem value="any">{any}</SelectItem>}{[...Array(24).keys()].map((h) => <SelectItem key={h} value={String(h)}>{clock(h)}</SelectItem>)}</SelectContent></Select>
)

function ServerPart() {
  const q = useGet<ServerSoftware>("/software/server", { refetchInterval: 15_000 })
  const up = useChange("The server's software is being updated"), boot = useChange("Saved")
  const [at, setAt] = useState("03:00")
  const d = q.data, ps = d?.packages ?? [], sec = ps.filter((p) => p.security).length
  return (
    <Card><CardHeader><CardTitle>The server itself</CardTitle><CardDescription>Ubuntu, the web server, the databases and email. Ubuntu installs security fixes every night by itself.</CardDescription></CardHeader>
      <CardContent className="grid gap-4 text-sm">{q.error ? <p className="text-destructive">{q.error.message}</p> : !d ? <Skeleton className="h-16" /> : <>
        {d.running ? <p className="flex items-center gap-2"><RefreshCw className="size-4 animate-spin" />Updating the server's software…</p> : ps.length ? <div className="grid gap-3"><div className="flex flex-wrap items-center justify-between gap-3"><p>{ps.length} {ps.length === 1 ? "package has" : "packages have"} a newer release{sec > 0 && `, ${sec} for security`}.</p><Button size="sm" disabled={up.isPending} onClick={() => up.mutate(["POST", "/software/server/upgrade"])}>Update now</Button></div>
          <details><summary className="w-fit cursor-pointer text-muted-foreground hover:text-foreground">Show packages</summary><div className="mt-2 max-h-64 overflow-auto rounded-md border"><Table><TableBody>{ps.map((p) => <TableRow key={p.name}><TableCell className="font-mono text-xs">{p.name}</TableCell><TableCell className="font-mono text-xs text-muted-foreground">{p.from} to {p.to}</TableCell><TableCell className="text-right">{p.security && <Badge variant="secondary">Security</Badge>}</TableCell></TableRow>)}</TableBody></Table></div></details></div>
          : <p className="flex items-center gap-2"><CheckCheck className="size-4 text-good" />Everything is up to date.</p>}
        {d.failed && !d.running && <p className="text-destructive">The last update stopped with an error. On the server, run: journalctl -u panel-upgrade</p>}
        {(d.reboot || d.reboot_at) && <div className="flex flex-wrap items-center justify-between gap-3 border-t pt-4">{d.reboot_at ? <><p>The server restarts on {when(new Date(Number(d.reboot_at) * 1000).toISOString())}. Websites are offline for about a minute.</p><Button size="sm" variant="outline" onClick={() => boot.mutate(["POST", "/software/server/reboot", { at: "cancel" }])}>Cancel restart</Button></>
          : <><p>A restart is needed to finish an update. Websites are offline for about a minute.</p><form className="flex gap-2" onSubmit={(e) => { e.preventDefault(); boot.mutate(["POST", "/software/server/reboot", { at }]) }}><Input type="time" className="w-32" aria-label="Time of the restart" required value={at} onChange={(e) => setAt(e.target.value)} /><Button size="sm" variant="outline" className="h-9" type="submit">Restart at this time</Button></form></>}</div>}
      </>}</CardContent></Card>
  )
}
