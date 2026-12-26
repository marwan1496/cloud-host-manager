// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

import { CheckCircle2, CircleX, FileArchive, Loader2, Upload } from "lucide-react"
import { useState, type ReactNode } from "react"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from "@/components/ui/dialog"
import { Skeleton } from "@/components/ui/skeleton"
import { useQueryClient } from "@tanstack/react-query"
import { bytes, useChange, useGet, type AccountDetail } from "@/lib/api"

type Found = {
  username: string; bytes: number; notes: { title: string; lines: string[] }[]
  sites: { domain: string; root: string; kind: string; php: string; bytes: number }[]
  dbs: { name: string; bytes: number }[]
  boxes: { address: string; bytes: number; messages: number; hash?: string }[]
}
type Import = { id: number; file: string; state: "reading" | "ready" | "running" | "done" | "failed"; step: string; found: Found; error: string; report: { what: string; name: string; ok: boolean; text: string }[] }
type Data = { import: Import | null; server?: { folder: string; files: { name: string; bytes: number }[] } }

export function ImportButton({ d }: { d: AccountDetail }) {
  const [open, setOpen] = useState(false)
  return (
    <Dialog open={open} onOpenChange={setOpen}><DialogTrigger asChild><Button variant="outline"><FileArchive />Import from cPanel</Button></DialogTrigger>
      {open && <Box d={d} />}</Dialog>
  )
}

function Box({ d }: { d: AccountDetail }) {
  const url = `/accounts/${d.account.id}/import`
  const q = useGet<Data>(url, { refetchInterval: 2000 }), i = q.data?.import
  const [again, setAgain] = useState(0)
  const start = !i || again === i.id || i.state === "failed"
  return (
    <DialogContent className="max-h-[90vh] grid-cols-1 overflow-y-auto sm:max-w-2xl">
      <DialogHeader><DialogTitle>Import from cPanel into {d.account.username}</DialogTitle><DialogDescription>Websites, MySQL databases and mailboxes from a full account backup. The old server is not changed.</DialogDescription></DialogHeader>
      {q.error ? <p className="text-sm text-destructive">{q.error.message}</p> : !q.data ? <Skeleton className="h-40" />
        : start ? <Choose url={url} server={q.data.server} error={i?.state === "failed" && again !== i.id ? i.error : ""} />
        : i.state === "reading" ? <Busy>{i.step || "Reading the file"}…</Busy>
        : i.state === "ready" ? <Pick key={i.id} url={url} f={i.found} other={() => setAgain(i.id)} />
        : <Report i={i} other={() => setAgain(i.id)} />}
    </DialogContent>
  )
}

const Busy = ({ children }: { children: ReactNode }) => <p className="flex items-center gap-2 text-sm" role="status"><Loader2 className="size-4 animate-spin" />{children}</p>

function Choose({ url, server, error }: { url: string; server?: Data["server"]; error: string }) {
  const qc = useQueryClient()
  const [pct, setPct] = useState<number | null>(null), [err, setErr] = useState("")
  const use = useChange("The file is being read")
  const upload = (f: File) => {
    const x = new XMLHttpRequest()
    setErr(""); setPct(0)
    x.open("PUT", "/api" + url); x.setRequestHeader("X-Panel", "1"); x.setRequestHeader("Content-Type", "application/octet-stream")
    x.upload.onprogress = (e) => setPct(Math.floor((e.loaded / e.total) * 100))
    x.onerror = () => { setPct(null); setErr("The upload was interrupted. For a very large file, put it on the server instead.") }
    x.onload = () => { setPct(null); if (x.status !== 200) { try { setErr(JSON.parse(x.responseText).error) } catch { setErr("The upload did not work") } } qc.invalidateQueries() }
    x.send(f)
  }
  return (
    <div className="grid grid-cols-1 gap-5 text-sm">
      <p className="text-muted-foreground">In the old cPanel, open Backup and choose Download a Full Account Backup. In WHM you can also use the file that starts with cpmove.</p>
      {(err || error) && <p role="alert" className="break-words text-destructive">{err || error}</p>}
      {pct !== null ? <div className="grid gap-2"><Busy>Uploading… {pct}%</Busy><div className="h-2 overflow-hidden rounded-full bg-muted" role="progressbar" aria-valuenow={pct} aria-valuemin={0} aria-valuemax={100}><div className="h-full bg-primary transition-[width]" style={{ width: `${pct}%` }} /></div><p className="text-xs text-muted-foreground">Keep this page open until the upload has finished.</p></div>
        : <div><Button asChild><label className="cursor-pointer has-focus-visible:ring-[3px]"><Upload />Choose the file<input type="file" className="sr-only" accept=".gz,.tar,.tgz" onChange={(e) => e.target.files?.[0] && upload(e.target.files[0])} /></label></Button></div>}
      {server && pct === null && <div className="grid grid-cols-1 gap-2 border-t pt-4"><p className="text-muted-foreground">Very large files are better copied to this folder of the server: <code className="font-mono text-xs">{server.folder}</code></p>
        {server.files.map((f) => <div key={f.name} className="flex items-center justify-between gap-3"><span className="min-w-0 truncate font-mono text-xs">{f.name} <span className="text-muted-foreground">({bytes(f.bytes)})</span></span><Button size="sm" variant="outline" disabled={use.isPending} onClick={() => use.mutate(["PUT", `${url}?file=${encodeURIComponent(f.name)}`])}>Use this file</Button></div>)}</div>}
    </div>
  )
}

function Pick({ url, f, other }: { url: string; f: Found; other: () => void }) {
  const [off, setOff] = useState<string[]>([])
  const go = useChange("The import has started")
  const flip = (k: string) => setOff(off.includes(k) ? off.filter((x) => x !== k) : [...off, k])
  const on = (k: string) => !off.includes(k)
  const list = (title: string, rows: [string, string, string][]) => rows.length > 0 && (
    <fieldset className="grid grid-cols-1 gap-2"><legend className="mb-2 text-sm font-medium">{title}</legend>{rows.map(([key, name, info]) => (
      <label key={key} className="flex items-start gap-3 text-sm"><Checkbox className="mt-0.5" checked={on(key)} onCheckedChange={() => flip(key)} /><span className="min-w-0"><span className="block truncate">{name}</span><span className="block text-xs text-muted-foreground">{info}</span></span></label>))}</fieldset>
  )
  return (
    <div className="grid grid-cols-1 gap-6">
      {list("Websites", f.sites.map((s) => ["s" + s.domain, s.domain, `${s.kind === "wordpress" ? "WordPress, " : ""}PHP${s.php ? ` ${s.php}` : ""}, ${bytes(s.bytes)}, from ${s.root}`]))}
      {list("Databases", f.dbs.map((x) => ["d" + x.name, x.name, bytes(x.bytes)]))}
      {list("Mailboxes", f.boxes.map((b) => ["b" + b.address, b.address, `${b.messages} messages, ${bytes(b.bytes)}${b.hash ? ", keeps its password" : ", needs a new password"}`]))}
      {f.notes.length > 0 && <Notes f={f} />}
      <DialogFooter><Button variant="outline" onClick={other}>Another file</Button><Button disabled={go.isPending || f.sites.length + f.dbs.length + f.boxes.length === off.length} onClick={() => go.mutate(["POST", url, { sites: f.sites.map((s) => s.domain).filter((x) => on("s" + x)), dbs: f.dbs.map((x) => x.name).filter((x) => on("d" + x)), boxes: f.boxes.map((b) => b.address).filter((x) => on("b" + x)) }])}>Import</Button></DialogFooter>
    </div>
  )
}

const Notes = ({ f }: { f: Found }) => (
  <div className="grid grid-cols-1 gap-2 rounded-md border p-3 text-sm"><p className="font-medium">In the backup, but not brought over</p>{f.notes.map((n) => (
    <details key={n.title}><summary className="cursor-pointer text-muted-foreground">{n.title} ({n.lines.length})</summary><ul className="mt-2 max-h-48 overflow-auto rounded-md bg-muted p-3 font-mono text-xs">{n.lines.map((l) => <li key={l} className="break-all">{l}</li>)}</ul></details>))}</div>
)

function Report({ i, other }: { i: Import; other: () => void }) {
  const bad = i.report.filter((x) => !x.ok).length
  return (
    <div className="grid grid-cols-1 gap-5">
      {i.state === "running" ? <Busy>{i.step}… You can close this window.</Busy> : <p className="text-sm font-medium">{bad ? `Finished. ${bad} of ${i.report.length} did not work.` : "Finished. Everything was brought over."}</p>}
      <ul className="divide-y rounded-lg border empty:hidden">{i.report.map((x) => <li key={x.what + x.name} className="flex items-start gap-3 p-3 text-sm">{x.ok ? <CheckCircle2 className="mt-0.5 size-4 shrink-0 text-good" aria-label="Worked" /> : <CircleX className="mt-0.5 size-4 shrink-0 text-destructive" aria-label="Did not work" />}<span className="min-w-0"><span className="block break-words">{x.name}</span><span className="block text-xs break-words text-muted-foreground">{x.text || (x.what === "website" ? "Website" : x.what)}</span></span></li>)}</ul>
      {i.state === "done" && <>
        <div className={bad === i.report.length ? "hidden" : "text-sm text-muted-foreground"}><p className="font-medium text-foreground">Next</p><ol className="mt-1 list-decimal pl-5"><li>Point the domains to this server.</li><li>Press Turn on HTTPS on each website. Until then, a website that always uses https does not open here.</li>{i.found.boxes?.length > 0 && <li>Verify the domains under Email, so that mail arrives here.</li>}</ol></div>
        {i.found.notes?.length > 0 && <Notes f={i.found} />}
        <DialogFooter><Button variant="outline" onClick={other}>Import another file</Button></DialogFooter></>}
    </div>
  )
}
