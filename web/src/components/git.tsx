// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

import { CheckCircle2, CircleX, GitBranch, Loader2, Settings2, UploadCloud } from "lucide-react"
import { useState } from "react"
import { CopyLine, Field } from "@/components/bits"
import { Button } from "@/components/ui/button"
import { DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { useChange, useGet, when, type Site } from "@/lib/api"
import { Toggle } from "@/pages/site"

type Git = { url: string; branch: string; folder: string; command: string; node_command: string; auto: boolean; hook: string; checked_at: string | null; error: string }
type Deploy = { id: number; at: string; who: string; commit: string; author: string; message: string; running: boolean; ok: boolean; ms: number; output: string }

const folders: Record<string, string> = { static: "public", wordpress: "public/wp-content" }
const own: Record<string, { label: string; ph: string }> = {
  node: { label: "Command after each update", ph: "npm ci" },
  python: { label: "Command after each update", ph: "python manage.py migrate" },
  laravel: { label: "PHP command after each update", ph: "composer install --no-dev && php artisan migrate --force" },
  php: { label: "PHP command after each update", ph: "composer install --no-dev" },
  wordpress: { label: "PHP command after each update", ph: "composer install --no-dev" },
}

export function GitBox({ s }: { s: Site }) {
  const q = useGet<{ key: string; git: Git | null; deploys: Deploy[] }>(`/sites/${s.id}/git`, { refetchInterval: 3000 })
  const [edit, setEdit] = useState(false)
  const d = q.data
  return (
    <DialogContent className="max-h-[90vh] overflow-y-auto grid-cols-1 sm:max-w-2xl">
      <DialogHeader><DialogTitle>Deploy {s.domain} from Git</DialogTitle><DialogDescription>The website gets its files from a repository on GitHub, GitLab, Bitbucket or your own server.</DialogDescription></DialogHeader>
      {q.error ? <p className="text-sm text-destructive">{q.error.message}</p> : !d ? <Skeleton className="h-40" /> : !d.git || edit ? <Connect s={s} g={d.git} k={d.key} done={() => setEdit(false)} /> : <Connected s={s} g={d.git} deploys={d.deploys} edit={() => setEdit(true)} />}
    </DialogContent>
  )
}

function Connect({ s, g, k, done }: { s: Site; g: Git | null; k: string; done: () => void }) {
  const [f, setF] = useState({ url: g?.url ?? "", branch: g?.branch ?? "main", folder: g?.folder ?? folders[s.kind] ?? "", command: g?.command ?? "", node_command: g?.node_command ?? "", auto: g?.auto ?? true })
  const [err, setErr] = useState("")
  const save = useChange(g ? "Saved" : "The repository is connected"), off = useChange("The repository is disconnected. The files stay.", done)
  const set = (k: keyof typeof f) => (e: React.ChangeEvent<HTMLInputElement>) => setF({ ...f, [k]: e.target.value })
  const cmd = own[s.kind]
  return (
    <form className="grid min-w-0 grid-cols-1 gap-5" onSubmit={(e) => { e.preventDefault(); setErr(""); save.mutate(["POST", `/sites/${s.id}/git`, f], { onSuccess: done, onError: (e) => setErr(e.message) }) }}>
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-[1fr_9rem]">
        <Field label="Repository" id="git-url"><Input id="git-url" required placeholder="https://github.com/name/project.git" value={f.url} onChange={set("url")} /></Field>
        <Field label="Branch" id="git-branch"><Input id="git-branch" required value={f.branch} onChange={set("branch")} /></Field>
      </div>
      <details className="rounded-md border p-3 text-sm"><summary className="cursor-pointer font-medium">The repository is private</summary>
        <div className="mt-3 grid min-w-0 grid-cols-1 gap-2 text-muted-foreground"><p>Add this key to the repository as a read-only deploy key, and use the SSH address above, such as git@github.com:name/project.git.</p><CopyLine label="Key" value={k} /></div></details>
      <Field label="Folder of the website" id="git-folder" hint={s.kind === "static" ? "Visitors see the public folder. Files that Git does not have, such as uploads, stay." : "Empty means the whole website. Files that Git does not have, such as uploads and .env, stay."}><Input id="git-folder" className="font-mono" placeholder="the whole website" value={f.folder} onChange={set("folder")} /></Field>
      {cmd && <Field label={cmd.label} id="git-cmd" hint={s.kind === "node" || s.kind === "python" ? "Optional. Then the website restarts. If the command fails, the files from before come back." : "Optional. If it fails, the files from before come back."}><Input id="git-cmd" className="font-mono" placeholder={cmd.ph} value={f.command} onChange={set("command")} /></Field>}
      {s.kind !== "node" && s.kind !== "python" && <Field label="Node.js command after each update" id="git-node" hint="Optional, to build CSS and JavaScript."><Input id="git-node" className="font-mono" placeholder="npm ci && npm run build" value={f.node_command} onChange={set("node_command")} /></Field>}
      <Toggle checked={f.auto} onChange={(auto) => setF({ ...f, auto })} label="Deploy new commits by itself" hint="The panel looks every 5 minutes. With a webhook it happens at once." />
      {err && <p role="alert" className="text-sm break-words whitespace-pre-wrap text-destructive">{err}</p>}
      <DialogFooter>{g && <><Button type="button" variant="ghost" className="mr-auto text-destructive" disabled={off.isPending} onClick={() => off.mutate(["DELETE", `/sites/${s.id}/git`])}>Disconnect</Button><Button type="button" variant="outline" onClick={done}>Cancel</Button></>}
        <Button type="submit" disabled={save.isPending}>{save.isPending ? "Checking the repository…" : g ? "Save" : "Connect"}</Button></DialogFooter>
    </form>
  )
}

function Connected({ s, g, deploys, edit }: { s: Site; g: Git; deploys: Deploy[]; edit: () => void }) {
  const go = useChange("The deploy has started")
  const [open, setOpen] = useState(0)
  const busy = !!deploys[0]?.running, now = deploys.find((x) => x.ok)
  return (
    <div className="grid min-w-0 grid-cols-1 gap-5">
      <div className="flex flex-wrap items-center justify-between gap-3 text-sm">
        <div className="min-w-0"><p className="truncate font-medium">{g.url}</p><p className="flex items-center gap-1.5 text-muted-foreground"><GitBranch className="size-3.5" />{g.branch}, into {g.folder ? <code className="font-mono text-xs">{g.folder}</code> : "the whole website"}</p></div>
        <div className="flex gap-2"><Button variant="outline" size="sm" onClick={edit}><Settings2 />Settings</Button><Button size="sm" disabled={busy || go.isPending} onClick={() => go.mutate(["POST", `/sites/${s.id}/deploy`, {}])}>{busy ? <Loader2 className="animate-spin" /> : <UploadCloud />}{busy ? "Deploying…" : "Deploy now"}</Button></div>
      </div>
      {g.error && <p role="alert" className="text-sm text-destructive">{g.error}</p>}
      {deploys.length ? <ul className="divide-y rounded-lg border">{deploys.map((x) => (
        <li key={x.id} className="grid min-w-0 grid-cols-1 gap-2 p-3 text-sm"><div className="flex flex-wrap items-start gap-3">
          {x.running ? <Loader2 className="mt-0.5 size-4 shrink-0 animate-spin text-muted-foreground" aria-label="Running" /> : x.ok ? <CheckCircle2 className="mt-0.5 size-4 shrink-0 text-good" aria-label="Worked" /> : <CircleX className="mt-0.5 size-4 shrink-0 text-destructive" aria-label="Failed" />}
          <div className="min-w-0 flex-1 basis-40"><p className="truncate">{x.running ? "Getting the files and running the commands…" : x.message || (x.ok ? "Deployed" : "Did not work")}</p>
            <p className="text-xs text-muted-foreground">{[x.commit && x.commit.slice(0, 7), when(x.at), x.who ? `by ${x.who}` : "by itself", x.id === now?.id && "online now"].filter(Boolean).join(", ")}</p></div>
          {!x.running && <Button size="sm" variant="ghost" onClick={() => setOpen(open === x.id ? 0 : x.id)}>{open === x.id ? "Hide" : "Details"}</Button>}
          {x.ok && x.id !== now?.id && x.commit !== now?.commit && <Button size="sm" variant="outline" disabled={busy || go.isPending} onClick={() => go.mutate(["POST", `/sites/${s.id}/deploy`, { id: x.id }])}>Go back to this</Button>}
        </div>{open === x.id && <pre className="max-h-64 min-w-0 overflow-auto rounded-md bg-muted p-3 font-mono text-xs whitespace-pre-wrap">{x.output || "Nothing was printed."}</pre>}</li>))}</ul>
        : <p className="rounded-lg border border-dashed p-6 text-center text-sm text-muted-foreground">Nothing has been deployed yet. {g.auto ? "The first time happens within a few minutes, or press Deploy now." : "Press Deploy now."}</p>}
      {g.auto && <div className="grid min-w-0 grid-cols-1 gap-2 text-sm"><p className="text-muted-foreground">To deploy at once after a push, add this address as a webhook in the repository (type: application/json). Keep it secret.</p><CopyLine label="Webhook" value={g.hook} /></div>}
    </div>
  )
}
