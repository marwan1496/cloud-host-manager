// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

import { Archive, Database, Download, Globe, KeyRound, Mail, RotateCcw } from "lucide-react"
import { useState } from "react"
import { Link } from "react-router"
import { CopyLine, Empty, Field, FormDialog, Page } from "@/components/bits"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Checkbox } from "@/components/ui/checkbox"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Skeleton } from "@/components/ui/skeleton"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { bytes, may, useChange, useGet, when, type AccountDetail, type Backup, type Me } from "@/lib/api"

const kinds = { nightly: "Every night", manual: "Made by hand", safety: "Before a change" }
const clock = (h: number) => `${String(h).padStart(2, "0")}:00`
const plural = (n: number, one: string, many = one + "s") => `${n} ${n === 1 ? one : many}`

function State({ b }: { b: Backup }) {
  if (b.running) return <Badge variant="outline" className="font-normal">Being made…</Badge>
  if (b.error) return <Badge variant="outline" className="font-normal text-destructive" title={b.error}>Failed</Badge>
  if (b.failed.length) return <Badge variant="outline" className="font-normal text-warn" title={b.failed.join("\n")}>Not complete</Badge>
  return <Badge variant="outline" className="font-normal text-good">Good</Badge>
}

/* ---- one account ---- */

type What = "website" | "database" | "mailbox"

export function Backups({ d, me }: { d: AccountDetail; me: Me }) {
  const id = d.account.id
  const q = useGet<{ backups: Backup[]; on: boolean; hour: number; keep: number }>(`/accounts/${id}/backups`, { refetchInterval: 5000 })
  const make = useChange("The backup is being made")
  const [open, setOpen] = useState<number | null>(null)
  const change = may(me.user, "backups", true) && !d.account.off
  const bs = q.data?.backups ?? [], b = bs.find((x) => x.id === open)
  return (
    <div className="grid gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="max-w-2xl text-sm text-muted-foreground">{q.data?.on === false ? "Nightly backups are off on this server." : <>Websites, databases and email are saved every night after {clock(q.data?.hour ?? 3)} and kept for {plural(q.data?.keep ?? 14, "day")}.</>}</p>
        {change && <Button disabled={make.isPending || bs[0]?.running} onClick={() => make.mutate(["POST", `/accounts/${id}/backups`])}><Archive />{bs[0]?.running ? "Being made…" : "Back up now"}</Button>}
      </div>
      {q.isPending ? <Skeleton className="h-40" /> : bs.length ? (
        <div className="overflow-x-auto rounded-lg border"><Table><TableHeader><TableRow><TableHead className="pl-4">Made</TableHead><TableHead>What is in it</TableHead><TableHead>Size</TableHead><TableHead>State</TableHead><TableHead /></TableRow></TableHeader><TableBody>{bs.map((x) => (
          <TableRow key={x.id}><TableCell className="pl-4"><span className="font-medium">{when(x.at)}</span><span className="block text-xs text-muted-foreground">{kinds[x.kind]}</span></TableCell>
            <TableCell className="text-sm text-muted-foreground">{[plural(x.has.sites?.length ?? 0, "website"), plural(x.has.databases?.length ?? 0, "database"), plural(x.has.mailboxes?.length ?? 0, "mailbox", "mailboxes")].join(", ")}</TableCell>
            <TableCell>{x.running ? "" : bytes(x.bytes)}</TableCell><TableCell><State b={x} /></TableCell>
            <TableCell className="pr-4 text-right">{!x.running && <Button size="sm" variant="outline" onClick={() => setOpen(x.id)}>Open</Button>}</TableCell></TableRow>))}</TableBody></Table></div>
      ) : <Empty icon={Archive} title="No backups yet" text="The first one is made tonight. You can also make one now." />}
      <Dialog open={!!b} onOpenChange={() => setOpen(null)}>{b && <Content b={b} d={d} me={me} change={change} />}</Dialog>
    </div>
  )
}

function Content({ b, d, me, change }: { b: Backup; d: AccountDetail; me: Me; change: boolean }) {
  const [ask, setAsk] = useState<{ what: What; name: string; kind?: string } | null>(null)
  const go = useChange<{ added: number }>(undefined)
  const [done, setDone] = useState("")
  const run = () => {
    const x = ask!
    setDone("")
    go.mutate(["POST", `/backups/${b.id}/restore`, { what: x.what, name: x.name }], { onSuccess: (r) => setDone(x.what === "mailbox" ? (r.added ? `${plural(r.added, "message")} put back into ${x.name}.` : `${x.name} already has every message of this backup.`) : `${x.name} is back to how it was on ${when(b.at)}.`) })
  }
  const boxes = d.mail.flatMap((m) => m.mailboxes.map((x) => `${x.local}@${m.domain}`))
  const files = may(me.user, "files", true)
  const sites = b.has.sites ?? [], dbs = b.has.databases ?? [], mail = b.has.mailboxes ?? []
  const line = (what: What, name: string, note: string, there: boolean, allowed: boolean, Icon: typeof Globe, kind?: string) => (
    <li key={what + name} className="flex flex-wrap items-center gap-3 py-2.5">
      <Icon className="size-4 shrink-0 text-muted-foreground" aria-hidden />
      <span className="min-w-0 flex-1"><span className="block truncate text-sm font-medium">{name}</span><span className="block text-xs text-muted-foreground">{there ? note : `${note}. Deleted since then: add it again, and then restore it.`}</span></span>
      {what === "website" && files && <Button size="sm" variant="ghost" asChild><a href={`/api/backups/${b.id}/download?website=${encodeURIComponent(name)}`} aria-label={`Download ${name}`}><Download />Zip</a></Button>}
      {change && allowed && <Button size="sm" variant="outline" disabled={!there || go.isPending} aria-label={`Restore ${name}`} onClick={() => setAsk({ what, name, kind })}><RotateCcw />{go.isPending && ask?.name === name ? "Restoring…" : "Restore"}</Button>}
    </li>
  )
  return (
    <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-2xl">
      <DialogHeader><DialogTitle>Backup of {when(b.at)}</DialogTitle><DialogDescription>Choose one thing to put back. Everything else stays as it is.</DialogDescription></DialogHeader>
      {b.error && <Alert variant="destructive"><AlertTitle>This backup failed</AlertTitle><AlertDescription className="break-words">{b.error}</AlertDescription></Alert>}
      {b.failed.length > 0 && <Alert><AlertTitle>Some things could not be saved</AlertTitle><AlertDescription className="break-words">{b.failed.join("; ")}</AlertDescription></Alert>}
      {go.isPending && <p role="status" className="text-sm text-muted-foreground">Restoring. The present state is saved first, so this can take a few minutes. Keep this window open.</p>}
      {done && !go.isPending && <Alert><AlertTitle>Restored</AlertTitle><AlertDescription>{done}</AlertDescription></Alert>}
      {!b.error && <ul className="divide-y">
        {sites.map((s) => line("website", s.domain, "Files of the website", d.sites.some((x) => x.domain === s.domain && x.kind === s.kind), files, Globe))}
        {dbs.map((x) => line("database", x.name, { mysql: "MySQL", postgres: "PostgreSQL", mongo: "MongoDB" }[x.kind] + " database", d.databases.some((y) => y.name === x.name && y.kind === x.kind), may(me.user, "databases", true), Database, x.kind))}
        {mail.map((x) => line("mailbox", x, "Email messages", boxes.includes(x), may(me.user, "email", true), Mail))}
        {!sites.length && !dbs.length && !mail.length && <li className="py-4 text-sm text-muted-foreground">The account was empty then.</li>}
      </ul>}
      <AlertDialog open={!!ask && !go.isPending && !done} onOpenChange={(o) => { if (!o) setAsk(null) }}>
        <AlertDialogContent>
          <AlertDialogHeader><AlertDialogTitle>Restore {ask?.name}?</AlertDialogTitle><AlertDialogDescription>
            {ask?.what === "mailbox" ? "Messages that are not in the mailbox any more are put back. Nothing in the mailbox is changed or deleted."
              : ask?.kind === "mongo" ? `All MongoDB databases of this account go back to ${when(b.at)}, because they are kept together. A backup of the present state is made first.`
              : ask?.what === "website" ? `Its files go back to ${when(b.at)}, and it is offline for a few seconds. Its database is restored apart from it. A backup of the present state is made first.`
              : `All of its tables go back to ${when(b.at)}. A backup of the present state is made first.`}
          </AlertDialogDescription></AlertDialogHeader>
          <AlertDialogFooter><AlertDialogCancel>Cancel</AlertDialogCancel><AlertDialogAction onClick={run}>Restore</AlertDialogAction></AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </DialogContent>
  )
}

/* ---- the whole server ---- */

type Away = { endpoint: string; region: string; bucket: string; folder: string; key: string; secret: string; path_style: boolean }
type Server = { on: boolean; hour: number; keep: number; bytes: number; zone: string; running: boolean; away: Away | null; last: Backup[]; none: { id: number; username: string }[]; copy_at: string; copy_error: string }

export function BackupsPage() {
  const q = useGet<Server>("/server/backups", { refetchInterval: 5000 })
  const run = useChange("All backups are being made")
  const s = q.data
  if (!s) return <Page title="Backups"><Skeleton className="h-64" /></Page>
  const last = [...s.last].sort((a, b) => (a.user_id === 0 ? -1 : b.user_id === 0 ? 1 : a.username.localeCompare(b.username)))
  return (
    <Page title="Backups" text="Websites, databases and email of every account, and the panel itself. They are encrypted, and only changes take new space." actions={<Button disabled={s.running || run.isPending} onClick={() => run.mutate(["POST", "/server/backups/run"])}><Archive />{s.running ? "Being made…" : "Back up everything now"}</Button>}>
      {!s.away && <Alert><AlertTitle>These backups are only on this server</AlertTitle><AlertDescription>If its disk breaks, they are lost with it. Add a second place below before you host customers.</AlertDescription></Alert>}
      {s.copy_error && <Alert variant="destructive"><AlertTitle>The last copy to the other place failed</AlertTitle><AlertDescription className="break-words">{s.copy_error}</AlertDescription></Alert>}
      <div className="grid gap-4 lg:grid-cols-2">
        <Plan s={s} />
        <Place s={s} />
      </div>
      <Card>
        <CardHeader><CardTitle>Last backup of each account</CardTitle><CardDescription>{bytes(s.bytes)} used on this server</CardDescription></CardHeader>
        <CardContent className="overflow-x-auto">
          <Table><TableHeader><TableRow><TableHead>Account</TableHead><TableHead>Made</TableHead><TableHead>Size</TableHead><TableHead>State</TableHead></TableRow></TableHeader><TableBody>
            {last.map((b) => <TableRow key={b.id}><TableCell className="font-medium">{b.user_id ? <Link className="hover:underline" to={`/accounts/${b.user_id}/backups`}>{b.username}</Link> : "The panel itself"}</TableCell><TableCell>{when(b.at)}</TableCell><TableCell>{b.running ? "" : bytes(b.bytes)}</TableCell><TableCell><State b={b} /></TableCell></TableRow>)}
            {s.none.map((u) => <TableRow key={"n" + u.id}><TableCell className="font-medium"><Link className="hover:underline" to={`/accounts/${u.id}/backups`}>{u.username}</Link></TableCell><TableCell className="text-muted-foreground" colSpan={3}>No backup yet</TableCell></TableRow>)}
          </TableBody></Table>
        </CardContent>
      </Card>
    </Page>
  )
}

function Plan({ s }: { s: Server }) {
  const [f, setF] = useState({ on: s.on, hour: s.hour, keep: s.keep })
  const save = useChange("Saved")
  return (
    <Card>
      <CardHeader><CardTitle>Every night</CardTitle><CardDescription>Times are in the server's time zone, {s.zone}.</CardDescription></CardHeader>
      <CardContent>
        <form className="grid gap-4" onSubmit={(e) => { e.preventDefault(); save.mutate(["POST", "/server/backups", f]) }}>
          <div className="flex items-center gap-2"><Checkbox id="b-on" checked={f.on} onCheckedChange={(v) => setF({ ...f, on: v === true })} /><Label htmlFor="b-on">Back up every account by itself</Label></div>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Start at hour" id="b-hour"><Input id="b-hour" type="number" min={0} max={23} required value={f.hour} onChange={(e) => setF({ ...f, hour: Number(e.target.value) })} /></Field>
            <Field label="Keep for days" id="b-keep"><Input id="b-keep" type="number" min={1} max={365} required value={f.keep} onChange={(e) => setF({ ...f, keep: Number(e.target.value) })} /></Field>
          </div>
          <div><Button type="submit" disabled={save.isPending}>Save</Button></div>
        </form>
      </CardContent>
    </Card>
  )
}

function Place({ s }: { s: Server }) {
  const blank: Away = { endpoint: "", region: "", bucket: "", folder: "panel", key: "", secret: "", path_style: false }
  const [f, setF] = useState<Away>(s.away ?? blank)
  const save = useChange("The storage works. Backups are being copied to it"), off = useChange("Copies are off"), look = useChange<{ key: string }>(undefined, (r) => setKey(r.key))
  const [key, setKey] = useState("")
  const input = (k: "endpoint" | "region" | "bucket" | "folder" | "key" | "secret", label: string, placeholder = "", required = true, type = "text") => (
    <Field label={label} id={"a-" + k}><Input id={"a-" + k} type={type} autoComplete="off" autoCapitalize="none" placeholder={placeholder} required={required} value={f[k]} onChange={(e) => setF({ ...f, [k]: e.target.value })} /></Field>
  )
  return (
    <Card>
      <CardHeader><CardTitle>A second place</CardTitle><CardDescription>{s.away ? <>Copied to {s.away.bucket} at {s.away.endpoint.replace(/^https?:\/\//, "")}. {s.copy_at ? `Last copy: ${when(s.copy_at)}.` : "The first copy is on its way."}</> : "Any storage that works like Amazon S3."}</CardDescription></CardHeader>
      <CardContent className="grid gap-4">
        <div className="flex flex-wrap gap-2">
          <FormDialog wide trigger={<Button variant="outline">{s.away ? "Change" : "Add storage"}</Button>} title="Storage for a second copy" text="The provider gives you these. The panel tests them before it saves them." action="Test and save" busy={save.isPending} submit={(close) => save.mutate(["POST", "/server/backups/place", f], { onSuccess: close })}>
            {input("endpoint", "Address", "https://s3.example.com")}
            <div className="grid gap-4 sm:grid-cols-2">{input("bucket", "Bucket")}{input("folder", "Folder")}{input("key", "Access key")}{input("secret", "Secret key", s.away ? "Leave empty to keep it" : "", !s.away, "password")}{input("region", "Region, if they give one", "", false)}</div>
            <div className="flex items-center gap-2"><Checkbox id="a-path" checked={f.path_style} onCheckedChange={(v) => setF({ ...f, path_style: v === true })} /><Label htmlFor="a-path">The bucket is part of the path (MinIO and similar)</Label></div>
          </FormDialog>
          {s.away && <Button variant="ghost" disabled={off.isPending} onClick={() => { if (window.confirm("Stop copying backups to the second place? What is there stays there.")) off.mutate(["POST", "/server/backups/place", blank]) }}>Turn off</Button>}
          <Button variant="ghost" disabled={look.isPending} onClick={() => look.mutate(["POST", "/server/backups/key"])}><KeyRound />Show the key</Button>
        </div>
        <p className="text-sm text-muted-foreground">Without the key nobody can read the backups, not even you on a new server. Keep a copy of it outside this server.</p>
        {key && <CopyLine label="Key" value={key} />}
      </CardContent>
    </Card>
  )
}
