// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

import { Database, Download, ExternalLink, Plus, Settings2, Trash2 } from "lucide-react"
import { useState } from "react"
import { ConfirmDelete, CopyLine, Empty, Field, FormDialog } from "@/components/bits"
import { openWindow } from "@/components/tools"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { bytes, may, useChange, useGet, type AccountDetail, type Db, type DbKind, type Me } from "@/lib/api"

export const dbs: Record<DbKind, { name: string; tool: string; text: string }> = {
  mysql: { name: "MySQL", tool: "phpMyAdmin", text: "MariaDB, which speaks MySQL. For WordPress, Laravel and most PHP apps." },
  postgres: { name: "PostgreSQL", tool: "Adminer", text: "For Django, Rails, Node.js apps and anything with complex queries." },
  mongo: { name: "MongoDB", tool: "DbGate", text: "FerretDB, which speaks MongoDB. For Node.js apps that store documents." },
}

type Connection = Record<string, string>
type Info = { version: string; charset: string; bytes: number; tables: { name: string; rows: number; bytes: number }[]; extensions: string[]; available: string[]; connection: Connection }
const names: Record<string, string> = { name: "Database", username: "Username", password: "Password", host: "Host", port: "Port", socket: "Socket", url: "Address" }
const Lines = ({ c }: { c: Connection }) => <div className="grid min-w-0 grid-cols-1 gap-2">{Object.entries(names).map(([k, l]) => c[k] && <CopyLine key={k} label={l} value={c[k]} />)}</div>

export function Databases({ d, me }: { d: AccountDetail; me: Me }) {
  const blank = { name: "", kind: "mysql" as DbKind, site_id: 0 }
  const [f, setF] = useState(blank)
  const [made, setMade] = useState<Connection | null>(null)
  const [show, setShow] = useState<Db | null>(null)
  const add = useChange<Connection>("Database created", setMade), del = useChange("Database deleted")
  const change = may(me.user, "databases", true) && !d.account.off
  const site = (id: number | null) => d.sites.find((s) => s.id === id)?.domain
  return (
    <div className="grid gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3"><p className="text-sm text-muted-foreground">{d.databases.length} of {d.plan?.max_databases} databases used. One website can use several, of any type.</p>
        {change && <FormDialog trigger={<Button><Plus />Add database</Button>} title="New database" action="Create database" busy={add.isPending} submit={(close) => add.mutate(["POST", `/accounts/${d.account.id}/databases`, f], { onSuccess: () => { setF(blank); close() } })}>
          <fieldset className="grid gap-2"><legend className="mb-2 text-sm font-medium">Type</legend>{(Object.keys(dbs) as DbKind[]).map((k) => (
            <label key={k} className="grid cursor-pointer gap-1 rounded-lg border p-3 transition-colors hover:bg-muted/50 has-checked:border-primary has-checked:bg-accent has-focus-visible:ring-[3px] has-focus-visible:ring-ring/50"><input type="radio" name="dbkind" className="sr-only" checked={f.kind === k} onChange={() => setF({ ...f, kind: k })} /><span className="text-sm font-medium">{dbs[k].name}</span><span className="text-sm text-muted-foreground">{dbs[k].text} Managed with {dbs[k].tool}.</span></label>))}</fieldset>
          <Field label="Name" id="db" hint="Letters and numbers only."><div className="flex items-center gap-2"><span className="font-mono text-sm text-muted-foreground">{d.account.username}_</span><Input id="db" required maxLength={24} pattern="[A-Za-z0-9]+" value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} /></div></Field>
          <SitePick d={d} value={f.site_id} onChange={(site_id) => setF({ ...f, site_id })} />
        </FormDialog>}</div>
      {d.databases.length ? <div className="overflow-x-auto rounded-lg border"><Table><TableBody>{d.databases.map((b) => (
        <TableRow key={b.id}><TableCell className="pl-4"><span className="font-mono">{b.name}</span>{site(b.site_id) && <span className="block text-xs text-muted-foreground">Used by {site(b.site_id)}</span>}</TableCell><TableCell><Badge variant="secondary">{dbs[b.kind].name}</Badge></TableCell>
          <TableCell className="pr-4 text-right whitespace-nowrap"><span className="inline-flex gap-1">{change && <Button size="sm" variant="outline" onClick={() => openWindow(`/databases/${b.id}/open`, dbs[b.kind].tool)}><ExternalLink />{dbs[b.kind].tool}</Button>}
            {!d.account.off && <Button size="sm" variant="outline" onClick={() => setShow(b)}><Settings2 />Settings</Button>}
            {change && <ConfirmDelete what="database" name={b.name} text="All of its data is deleted, and any website that uses it stops working." busy={del.isPending} run={() => del.mutate(["DELETE", `/databases/${b.id}?confirm=${b.name}`])} trigger={<Button size="icon" variant="ghost" className="size-8" aria-label={`Delete ${b.name}`}><Trash2 /></Button>} />}</span></TableCell></TableRow>))}</TableBody></Table></div>
        : <Empty icon={Database} title="No databases yet" text="WordPress and Laravel make their own. Add MySQL, PostgreSQL or MongoDB here for your own app." />}
      <Dialog open={!!made} onOpenChange={() => setMade(null)}><DialogContent className="sm:max-w-2xl"><DialogHeader><DialogTitle>Database is ready</DialogTitle><DialogDescription>Save this password now. The panel does not show it again. These settings work inside your websites.</DialogDescription></DialogHeader>{made && <Lines c={made} />}</DialogContent></Dialog>
      <Dialog open={!!show} onOpenChange={() => setShow(null)}>{show && <DbSettings b={show} d={d} change={change} made={(c) => { setShow(null); setMade(c) }} />}</Dialog>
    </div>
  )
}

const SitePick = ({ d, value, onChange }: { d: AccountDetail; value: number; onChange: (id: number) => void }) => (
  <Field label="Used by" hint="A note for yourself. Every website of the account can reach the database with its password."><Select value={String(value)} onValueChange={(v) => onChange(Number(v))}><SelectTrigger className="w-full" aria-label="Used by"><SelectValue /></SelectTrigger><SelectContent><SelectItem value="0">No website</SelectItem>{d.sites.map((s) => <SelectItem key={s.id} value={String(s.id)}>{s.domain}</SelectItem>)}</SelectContent></Select></Field>
)

function DbSettings({ b, d, change, made }: { b: Db; d: AccountDetail; change: boolean; made: (c: Connection) => void }) {
  const q = useGet<Info>(`/databases/${b.id}`)
  const [site, setSite] = useState(b.site_id ?? 0)
  const pass = useChange<Connection>("The new password works now", made), ext = useChange("Saved"), note = useChange("Saved")
  const i = q.data
  return (
    <DialogContent className="max-h-[90vh] grid-cols-1 overflow-y-auto sm:max-w-2xl"><DialogHeader><DialogTitle className="font-mono">{b.name}</DialogTitle><DialogDescription>{i ? `${dbs[b.kind].name}, ${i.version}, ${i.charset}, ${bytes(i.bytes)}` : dbs[b.kind].name}</DialogDescription></DialogHeader>
      {q.error ? <p className="text-sm text-destructive">{q.error.message}</p> : !i ? <Skeleton className="h-48" /> : <div className="grid min-w-0 grid-cols-1 gap-6">
        <section className="grid min-w-0 grid-cols-1 gap-3"><h3 className="text-sm font-medium">Connection from your websites</h3><Lines c={i.connection} />
          {change && <div className="flex flex-wrap gap-2"><Button size="sm" variant="outline" disabled={pass.isPending} onClick={() => { if (window.confirm("Make a new password? Websites that use the old one stop working until you change it there.")) pass.mutate(["POST", `/databases/${b.id}/password`]) }}>Make a new password</Button>
            {b.kind !== "mongo" && <Button size="sm" variant="outline" asChild><a href={`/api/databases/${b.id}/export`}><Download />Export</a></Button>}</div>}</section>
        {change && <SitePick d={d} value={site} onChange={(id) => { setSite(id); note.mutate(["POST", `/databases/${b.id}/site`, { site_id: id }]) }} />}
        {b.kind === "postgres" && <section className="grid gap-3"><h3 className="text-sm font-medium">Extensions</h3><div className="flex flex-wrap gap-2">{[...i.extensions, ...i.available].map((e) => { const on = i.extensions.includes(e); return <Button key={e} size="sm" variant={on ? "secondary" : "outline"} aria-pressed={on} disabled={!change || ext.isPending} onClick={() => ext.mutate(["POST", `/databases/${b.id}/extension`, { extension: e, on: !on }])}>{e}{on && " ✓"}</Button> })}</div></section>}
        <section className="grid gap-3"><h3 className="text-sm font-medium">{b.kind === "mongo" ? "Collections" : "Tables"}</h3>
          {i.tables.length ? <div className="max-h-72 overflow-auto rounded-lg border"><Table><TableHeader><TableRow><TableHead className="pl-4">Name</TableHead><TableHead className="text-right">Rows, about</TableHead><TableHead className="pr-4 text-right">Size</TableHead></TableRow></TableHeader><TableBody>{i.tables.map((t) => <TableRow key={t.name}><TableCell className="pl-4 font-mono text-xs">{t.name}</TableCell><TableCell className="text-right tabular-nums">{t.rows.toLocaleString()}</TableCell><TableCell className="pr-4 text-right tabular-nums">{bytes(t.bytes)}</TableCell></TableRow>)}</TableBody></Table></div> : <p className="text-sm text-muted-foreground">Empty so far.</p>}</section>
      </div>}
    </DialogContent>
  )
}
