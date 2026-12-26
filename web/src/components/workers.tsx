// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

import { Cog, Plus, Trash2 } from "lucide-react"
import { useState } from "react"
import { Empty, Field, FormDialog } from "@/components/bits"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table"
import { may, useChange, useGet, when, type AccountDetail, type Me } from "@/lib/api"
import { Toggle } from "@/pages/site"

type Worker = { id: number; site_id: number; domain: string; name: string; command: string; enabled: boolean; state: "running" | "crashing" | "off"; restarts: string; since: string | null }
const sample: Record<string, string> = { laravel: "php artisan queue:work --max-time=3600", php: "php worker.php", wordpress: "php worker.php", node: "node worker.js", python: "python worker.py" }

/** Commands that always run beside a website, such as a queue. */
export function Workers({ d, me }: { d: AccountDetail; me: Me }) {
  const q = useGet<Worker[]>(`/accounts/${d.account.id}/workers`, { refetchInterval: 10_000 })
  const sites = d.sites.filter((s) => s.kind in sample)
  const [f, setF] = useState<Pick<Worker, "id" | "site_id" | "name" | "command" | "enabled"> | null>(null)
  const [logs, setLogs] = useState<Worker | null>(null)
  const save = useChange("Worker saved"), again = useChange("The worker starts again"), del = useChange("Worker deleted")
  const change = may(me.user, "jobs", true) && !d.account.off, ws = q.data ?? [], kind = sites.find((s) => s.id === f?.site_id)?.kind ?? ""
  return (
    <section className="grid grid-cols-1 gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3"><div><h2 className="font-medium">Background workers</h2><p className="text-sm text-muted-foreground">Commands that never stop, such as a queue. If one ends, it starts again by itself.</p></div>
        {change && sites.length > 0 && <Button variant="outline" onClick={() => setF({ id: 0, site_id: sites[0].id, name: "", command: sample[sites[0].kind], enabled: true })}><Plus />Add worker</Button>}</div>
      {ws.length ? <div className="overflow-x-auto rounded-lg border"><Table><TableBody>{ws.map((w) => (
        <TableRow key={w.id}><TableCell className="pl-4"><span className="font-medium">{w.name}</span><span className="block text-xs text-muted-foreground">{w.domain}</span></TableCell>
          <TableCell className="max-w-64 truncate font-mono text-xs" title={w.command}>{w.command}</TableCell>
          <TableCell><span className={w.state === "running" ? "text-good" : w.state === "crashing" ? "text-destructive" : "text-muted-foreground"}>{{ running: "Running", crashing: "Keeps stopping", off: "Off" }[w.state]}</span>{w.since && w.state === "running" && <span className="block text-xs text-muted-foreground">Since {when(w.since)}</span>}</TableCell>
          <TableCell className="pr-4 text-right whitespace-nowrap">{change && <>{w.state !== "off" && <Button size="sm" variant="ghost" onClick={() => setLogs(w)}>Logs</Button>}{w.state !== "off" && <Button size="sm" variant="ghost" disabled={again.isPending} onClick={() => again.mutate(["POST", `/workers/${w.id}/restart`])}>Restart</Button>}<Button size="sm" variant="ghost" onClick={() => setF(w)}>Edit</Button><Button size="icon" variant="ghost" className="size-8" aria-label={`Delete ${w.name}`} onClick={() => { if (window.confirm(`Delete the worker "${w.name}"?`)) del.mutate(["DELETE", `/workers/${w.id}`]) }}><Trash2 /></Button></>}</TableCell></TableRow>))}</TableBody></Table></div>
        : !q.isPending && <Empty icon={Cog} title="No background workers" text={sites.length ? "Add one for a Laravel queue, a bot or anything else that should always run." : "Workers run inside a PHP, Node.js or Python website. Add one first."} />}
      <FormDialog open={!!f} setOpen={() => setF(null)} title={f?.id ? "Edit worker" : "New background worker"} text="The website restarts when you save." action="Save worker" busy={save.isPending} submit={(close) => save.mutate(["POST", `/sites/${f!.site_id}/workers`, { id: f!.id, name: f!.name, command: f!.command, enabled: f!.enabled }], { onSuccess: close })}>
        {f && <>
          <Field label="Website"><Select value={String(f.site_id)} disabled={!!f.id} onValueChange={(v) => setF({ ...f, site_id: Number(v), command: sample[sites.find((s) => s.id === Number(v))?.kind ?? ""] ?? f.command })}><SelectTrigger className="w-full" aria-label="Website"><SelectValue /></SelectTrigger><SelectContent>{sites.map((s) => <SelectItem key={s.id} value={String(s.id)}>{s.domain}</SelectItem>)}</SelectContent></Select></Field>
          <Field label="Name" id="worker-name"><Input id="worker-name" required maxLength={60} value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} /></Field>
          <Field label="Command" id="worker-cmd" hint={kind === "laravel" ? "It starts in the folder /site. Turn on the Redis cache for a faster queue." : "It starts in the folder /site."}><Input id="worker-cmd" className="font-mono" required maxLength={2000} value={f.command} onChange={(e) => setF({ ...f, command: e.target.value })} /></Field>
          <Toggle checked={f.enabled} onChange={(enabled) => setF({ ...f, enabled })} label="On" />
        </>}
      </FormDialog>
      <Dialog open={!!logs} onOpenChange={() => setLogs(null)}>{logs && <Logs w={logs} />}</Dialog>
    </section>
  )
}

function Logs({ w }: { w: Worker }) {
  const l = useGet<{ logs: string }>(`/workers/${w.id}/logs`, { refetchInterval: 5000 })
  return <DialogContent className="sm:max-w-4xl"><DialogHeader><DialogTitle>Logs of {w.name}</DialogTitle><DialogDescription>The last 200 lines, newest at the bottom.</DialogDescription></DialogHeader><pre className="max-h-[60vh] min-w-0 overflow-auto rounded-md bg-muted p-3 font-mono text-xs">{l.data ? l.data.logs || "Nothing was printed yet." : "Loading…"}</pre></DialogContent>
}
