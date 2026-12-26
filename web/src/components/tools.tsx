// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

import { FitAddon } from "@xterm/addon-fit"
import { Terminal as Xterm } from "@xterm/xterm"
import "@xterm/xterm/css/xterm.css"
import { Code2, SquareTerminal } from "lucide-react"
import { useEffect, useRef, useState } from "react"
import { Link, useParams, useSearchParams } from "react-router"
import { toast } from "sonner"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table"
import { CopyLine, Field, Page } from "@/components/bits"
import { api, bytes, useGet, when } from "@/lib/api"

/** Opens an address the panel makes on request, such as VS Code at one file. */
export async function openWindow(path: string, name: string) {
  // the window is opened by the click itself, or the browser blocks it
  const w = window.open("about:blank", "_blank")
  if (!w) return void toast.error(`Allow pop-ups for this page to open ${name}.`)
  w.opener = null // it shows customer data, so it gets no way back
  w.document.title = `Starting ${name}…`
  w.document.body.textContent = `Starting ${name}…`
  try {
    w.location.href = (await api<{ url: string }>("POST", path)).url
  } catch (e) {
    w.close()
    toast.error((e as Error).message)
  }
}

export function EditorButton({ site, size = "sm", label = "VS Code" }: { site: number; size?: "sm" | "default"; label?: string }) {
  const [busy, setBusy] = useState(false)
  return <Button variant="outline" size={size} disabled={busy} onClick={async () => { setBusy(true); await openWindow(`/sites/${site}/editor`, "VS Code"); setBusy(false) }}><Code2 />{busy ? "Starting…" : label}</Button>
}

export const TerminalButton = ({ site, domain, size = "sm" }: { site: number; domain: string; size?: "sm" | "default" }) => (
  <Button variant="outline" size={size} asChild><Link to={`/terminal/${site}?name=${encodeURIComponent(domain)}`}><SquareTerminal />Terminal</Link></Button>
)

/** A terminal in the browser. `code` is sent first when the server asks for one. */
function Screen({ path, code, ended }: { path: string; code?: string; ended: (why: string) => void }) {
  const box = useRef<HTMLDivElement>(null)
  const end = useRef(ended)
  end.current = ended
  useEffect(() => {
    if (!box.current) return
    const css = getComputedStyle(document.documentElement)
    const t = new Xterm({ fontFamily: css.getPropertyValue("--font-mono") || "monospace", fontSize: 14, cursorBlink: true, theme: { background: "#10191a", foreground: "#e4eded", cursor: "#5ec9bd", selectionBackground: "#2c5a57" } })
    const fit = new FitAddon()
    t.loadAddon(fit)
    t.open(box.current)
    const ws = new WebSocket(`wss://${location.host}/api${path}`)
    ws.binaryType = "arraybuffer"
    const enc = new TextEncoder()
    const size = () => {
      fit.fit()
      if (ws.readyState === 1) ws.send(JSON.stringify({ rows: t.rows, cols: t.cols }))
    }
    ws.onopen = () => { if (code) ws.send(JSON.stringify({ code })); size(); t.focus() }
    ws.onmessage = (m) => t.write(typeof m.data === "string" ? m.data : new Uint8Array(m.data))
    ws.onclose = (e) => end.current(e.code === 4003 ? e.reason : "")
    t.onData((d) => ws.readyState === 1 && ws.send(enc.encode(d)))
    const o = new ResizeObserver(size)
    o.observe(box.current)
    return () => { o.disconnect(); ws.onclose = null; ws.close(); t.dispose() }
  }, [path, code])
  return <div className="min-h-0 flex-1 rounded-lg border bg-[#10191a] p-3"><div ref={box} className="h-full" /></div>
}

export function TerminalPage() {
  const { site } = useParams()
  const [q] = useSearchParams()
  const [ended, setEnded] = useState(false)
  const [run, setRun] = useState(0)
  return (
    <div className="flex h-[calc(100svh-3.5rem)] flex-col gap-3 p-4 md:p-6">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div><h1 className="text-lg font-semibold">Terminal: {q.get("name") ?? "website"}</h1><p className="text-sm text-muted-foreground">You are inside this website's container. Files are in /site.</p></div>
        <div className="flex gap-2">{ended && <Button size="sm" onClick={() => { setEnded(false); setRun(run + 1) }}>Connect again</Button>}<EditorButton site={Number(site)} /></div>
      </div>
      <Screen key={run} path={`/sites/${Number(site)}/terminal`} ended={() => setEnded(true)} />
    </div>
  )
}

export function ServerTerminalPage() {
  const state = useGet<{ on: boolean; records: { name: string; bytes: number; at: string }[] }>("/server/terminal-state")
  const [code, setCode] = useState("")
  const [open, setOpen] = useState("")
  const [msg, setMsg] = useState("")
  if (open) return (
    <div className="flex h-[calc(100svh-3.5rem)] flex-col gap-3 p-4 md:p-6">
      <div><h1 className="text-lg font-semibold">Server terminal</h1><p className="text-sm text-muted-foreground">You are root on the whole server. Everything shown here is recorded.</p></div>
      <Screen path="/server/terminal" code={open} ended={(why) => { setOpen(""); setCode(""); setMsg(why || "The terminal was closed."); state.refetch() }} />
    </div>
  )
  return (
    <Page title="Server terminal" text="Root access to the whole server. It needs its own 6-digit code, and every session is recorded on the server.">
      {!state.data ? <Skeleton className="h-40" /> : state.data.on ? (
        <Card className="max-w-md"><CardHeader><CardTitle>Open the terminal</CardTitle><CardDescription>Enter the code of the "Server terminal" entry in your authenticator app. It is not the code you sign in with.</CardDescription></CardHeader><CardContent>
          <form className="grid gap-4" onSubmit={(e) => { e.preventDefault(); setMsg(""); setOpen(code.trim()) }}><Field label="Code" id="st-code"><Input id="st-code" inputMode="numeric" autoComplete="one-time-code" autoFocus required pattern="[0-9 ]{6,7}" value={code} onChange={(e) => setCode(e.target.value)} /></Field>
            {msg && <p role="alert" className="text-sm text-muted-foreground first-letter:uppercase">{msg}</p>}<div><Button type="submit">Open</Button></div></form></CardContent></Card>
      ) : (
        <Card className="max-w-2xl"><CardHeader><CardTitle>The server terminal is off</CardTitle><CardDescription>Someone who steals your panel login must not get the whole server with it. So it is turned on once, on the server itself.</CardDescription></CardHeader><CardContent className="grid min-w-0 gap-3 text-sm"><p>Sign in to the server with SSH and run this. It shows a key for your authenticator app.</p><CopyLine label="Command" value="sudo panel terminal on" /></CardContent></Card>
      )}
      {!!state.data?.records.length && <Card><CardHeader><CardTitle>Recorded sessions</CardTitle><CardDescription>Kept in /var/log/panel/terminal on the server.</CardDescription></CardHeader><CardContent><Table><TableBody>{state.data.records.map((r) => <TableRow key={r.name}><TableCell className="font-mono text-xs">{r.name}</TableCell><TableCell>{when(r.at)}</TableCell><TableCell className="text-right tabular-nums">{bytes(r.bytes)}</TableCell></TableRow>)}</TableBody></Table></CardContent></Card>}
    </Page>
  )
}
