// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

import { AlertTriangle, BarChart3, Copy, FileCode, FileCog, FileText, GitBranch, Hexagon, KeyRound, Layers, Lock, MoreHorizontal, Newspaper, Plus, Rocket, RotateCw, ScrollText, Terminal, Trash2, Workflow, Zap, type LucideIcon } from "lucide-react"
import { useState } from "react"
import { Link, useParams } from "react-router"
import { ConfirmDelete, CopyLine, Empty, Field, FormDialog, Page, Status } from "@/components/bits"
import { Chart, Range, Stat, Stats } from "@/components/chart"
import { GitBox } from "@/components/git"
import { EditorButton, openWindow, TerminalButton } from "@/components/tools"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table"
import { Textarea } from "@/components/ui/textarea"
import { bytes, daysLeft, isStaff, kindName, langName, langOf, may, useChange, useGet, when, wholeServer, type AccountDetail, type Me, type Site, type Version } from "@/lib/api"

const siteTypes: { kind: string; icon: LucideIcon; text: string; note: (web: string) => string }[] = [
  { kind: "wordpress", icon: Newspaper, text: "Installed for you, with a database and an admin login", note: (w) => (w === "Apache" ? ".htaccess and permalinks" : "Permalinks, no PHP in uploads") },
  { kind: "laravel", icon: Layers, text: "Installed for you, with a database, .env and Composer", note: () => "Served from the public folder" },
  { kind: "php", icon: FileCode, text: "An empty PHP website for your own files", note: (w) => (w === "Apache" ? "With .htaccess" : "Unknown paths go to index.php") },
  { kind: "node", icon: Hexagon, text: "Express, Next.js or any app that starts with npm start", note: () => "WebSockets on" },
  { kind: "python", icon: Terminal, text: "Flask, Django, FastAPI or your own script", note: () => "WebSockets on" },
  { kind: "static", icon: FileText, text: "HTML, CSS and JavaScript files only", note: () => "PHP is off" },
  { kind: "n8n", icon: Workflow, text: "Workflow automation, installed for you", note: () => "You make the owner login on first visit" },
]

/** An end date only matters to a person when it is near or past. */
export const endNote = (v: { eol: string }) => (!v.eol ? "" : daysLeft(v.eol) < 0 ? ", no more security fixes" : daysLeft(v.eol) < 90 ? ", security fixes end soon" : "")

function VersionSelect({ lang, value, onChange, disabled }: { lang: string; value: string; onChange: (v: string) => void; disabled?: boolean }) {
  const all = useGet<Version[]>("/versions")
  const vs = (all.data ?? []).filter((v) => v.lang === lang)
  return (
    <Select value={value || vs.find((v) => v.main)?.version || ""} onValueChange={onChange} disabled={disabled}>
      <SelectTrigger className="w-full" aria-label={`${langName[lang]} version`}><SelectValue placeholder="Version" /></SelectTrigger>
      <SelectContent>{value && !vs.some((v) => v.version === value) && <SelectItem value={value}>{langName[lang]} {value}</SelectItem>}{vs.map((v) => <SelectItem key={v.version} value={v.version}>{langName[lang]} {v.version}{v.main && " (standard)"}{endNote(v)}</SelectItem>)}</SelectContent>
    </Select>
  )
}

export function NewSite({ id, me }: { id: number; me: Me }) {
  const blank = { domain: "", kind: "wordpress", title: "", version: "" }
  const [f, setF] = useState(blank)
  const [open, setOpen] = useState(false)
  const [wp, setWp] = useState<{ url: string; username: string; password: string } | null>(null)
  const server = me.web_server === "apache" ? "Apache" : "Nginx"
  const c = useChange<{ wordpress?: { url: string; username: string; password: string }; warning?: string }>("Website is ready", (r) => { setOpen(false); setF(blank); if (r.wordpress) setWp(r.wordpress) })
  const ready = f.kind === "wordpress" || f.kind === "laravel" || f.kind === "n8n"
  const types = siteTypes.filter((t) => t.kind !== "n8n" || me.n8n || wholeServer(me.user.role))
  const lang = langOf(f.kind)
  return (
    <>
      <FormDialog wide open={open} setOpen={setOpen} trigger={<Button><Plus />Add website</Button>} title="Add a website" text={`Choose the type. The panel writes the ${server} settings for it.`} action={ready ? `Install ${kindName[f.kind]}` : "Create website"} busy={c.isPending} submit={() => c.mutate(["POST", `/accounts/${id}/sites`, f])}>
        <fieldset className="grid gap-2 sm:grid-cols-2">
          <legend className="mb-2 text-sm font-medium">Website type</legend>
          {types.map((t) => (
            <label key={t.kind} className="flex cursor-pointer gap-3 rounded-lg border p-3 transition-colors hover:bg-muted/50 has-checked:border-primary has-checked:bg-accent has-focus-visible:ring-[3px] has-focus-visible:ring-ring/50">
              <input type="radio" name="kind" value={t.kind} checked={f.kind === t.kind} onChange={() => setF({ ...f, kind: t.kind, version: "" })} className="sr-only" />
              <t.icon className="mt-0.5 size-5 shrink-0 text-primary" aria-hidden />
              <span className="grid content-start gap-1"><span className="text-sm font-medium">{kindName[t.kind]}</span><span className="text-sm text-muted-foreground">{t.text}</span><span className="text-xs text-muted-foreground">{t.note(server)}</span></span>
            </label>
          ))}
        </fieldset>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Domain" id="domain"><Input id="domain" placeholder="example.com" autoCapitalize="none" required value={f.domain} onChange={(e) => setF({ ...f, domain: e.target.value })} /></Field>
          {lang && <Field label={`${langName[lang]} version`}><VersionSelect lang={lang} value={f.version} onChange={(version) => setF({ ...f, version })} /></Field>}
        </div>
        {f.kind === "wordpress" && <Field label="Website title" id="title"><Input id="title" maxLength={100} value={f.title} onChange={(e) => setF({ ...f, title: e.target.value })} /></Field>}
        {c.isPending && <p role="status" className="text-sm text-muted-foreground">The first website of a type can take a few minutes while its software downloads. Keep this window open.</p>}
        {f.kind === "n8n" && !me.n8n && <Alert><AlertTriangle /><AlertTitle>n8n is off for customers</AlertTitle><AlertDescription>You can install it for your own use. The n8n licence does not allow hosting it for clients without an agreement with n8n.</AlertDescription></Alert>}
      </FormDialog>
      <Dialog open={!!wp} onOpenChange={() => setWp(null)}><DialogContent><DialogHeader><DialogTitle>WordPress is installed</DialogTitle><DialogDescription>Save this password now. The panel does not show it again.</DialogDescription></DialogHeader>
        {wp && <div className="grid min-w-0 gap-2"><CopyLine label="Address" value={wp.url} /><CopyLine label="Username" value={wp.username} /><CopyLine label="Password" value={wp.password} /></div>}</DialogContent></Dialog>
    </>
  )
}

export function SiteCard({ s, d, me }: { s: Site; d: AccountDetail; me: Me }) {
  const usage = useGet<{ bytes: number; state: string }>(`/sites/${s.id}/usage`)
  const [show, setShow] = useState<"" | "logs" | "ssh" | "conf" | "version" | "copy" | "live" | "git" | "redis">("")
  const live = d.sites.find((x) => x.id === s.staging_of), copies = may(me.user, "websites", true) && may(me.user, "files", true) && may(me.user, "databases", true)
  const act = useChange("Done"), https = useChange("HTTPS is on"), del = useChange("Website deleted")
  const post = (what: string, body?: unknown) => act.mutate(["POST", `/sites/${s.id}/${what}`, body])
  const change = may(me.user, "websites", true), files = may(me.user, "files", true)
  const lang = langOf(s.kind), broken = !s.off && (!!s.down_since || (usage.data && usage.data.state !== "active"))
  const hostOff = s.paused_by === "admin" && !isStaff(me.user.role)
  const paused = !!s.paused_by, dead = d.account.off
  return (
    <Card>
      <CardHeader className="flex flex-row items-start justify-between gap-3">
        <div className="min-w-0"><CardTitle className="truncate"><a className="hover:underline" href={`${s.https ? "https" : "http"}://${s.domain}${me.web_port}`} target="_blank" rel="noreferrer">{s.domain}</a></CardTitle>
          <div className="mt-2 flex flex-wrap items-center gap-1.5">
            {live && <Badge variant="outline" className="font-normal text-warn">Staging copy of {live.domain}</Badge>}<Badge variant="secondary">{kindName[s.kind]}</Badge>{lang && s.version && <Badge variant="outline" className="font-normal">{langName[lang]} {s.release || s.version}</Badge>}
            <Status off={s.off || !!broken} on="Online" text={s.off ? (s.paused_by === "admin" ? "Turned off by the host" : "Off") : s.down_since ? "Down" : "Not running"} />
            {usage.data && <span className="text-xs text-muted-foreground tabular-nums">{bytes(usage.data.bytes)}</span>}
          </div></div>
        {!dead && change && (
          <DropdownMenu><DropdownMenuTrigger asChild><Button variant="ghost" size="icon" aria-label={`More for ${s.domain}`} disabled={act.isPending}><MoreHorizontal /></Button></DropdownMenuTrigger><DropdownMenuContent align="end">
            {!s.off && <DropdownMenuItem onSelect={() => post("restart")}><RotateCw />Restart</DropdownMenuItem>}
            {!s.off && lang && !(s.kind === "static") && <DropdownMenuItem onSelect={() => setShow("version")}><Layers />{langName[lang]} version</DropdownMenuItem>}
            {!s.off && s.kind !== "n8n" && <DropdownMenuItem onSelect={() => post("cache", { on: !s.cache })}><BarChart3 />{s.cache ? "Turn page cache off" : "Turn page cache on"}</DropdownMenuItem>}
            {!s.off && !!s.cache && <DropdownMenuItem onSelect={() => post("cache", { on: true })}><Trash2 />Empty page cache</DropdownMenuItem>}
            {!s.off && files && d.plan?.web_conf && s.kind !== "n8n" && !(me.web_server === "apache" && (s.kind === "node" || s.kind === "python")) && <DropdownMenuItem onSelect={() => setShow("conf")}><FileCog />Web server settings</DropdownMenuItem>}
            {!s.off && lang && s.kind !== "static" && <DropdownMenuItem onSelect={() => setShow("redis")}><Zap />Redis cache</DropdownMenuItem>}
            {!s.off && files && s.kind !== "n8n" && <DropdownMenuItem onSelect={() => setShow("git")}><GitBranch />Deploy from Git</DropdownMenuItem>}
            {copies && !s.staging_of && s.kind !== "n8n" && <DropdownMenuItem onSelect={() => setShow("copy")}><Copy />Make a staging copy</DropdownMenuItem>}
            <DropdownMenuSeparator />
            <DropdownMenuItem disabled={hostOff} onSelect={() => post("power", { on: paused })}>{paused ? "Turn website on" : "Turn website off"}</DropdownMenuItem>
          </DropdownMenuContent></DropdownMenu>
        )}
      </CardHeader>
      <CardContent className="flex flex-wrap gap-2">
        {!s.off && files && <><EditorButton site={s.id} />{d.plan?.terminal && <><TerminalButton site={s.id} domain={s.domain} /><Button variant="outline" size="sm" onClick={() => setShow("ssh")}><KeyRound />SSH</Button></>}</>}
        {may(me.user, "statistics") && <Button variant="outline" size="sm" asChild><Link to={`/sites/${s.id}/stats?name=${encodeURIComponent(s.domain)}&account=${s.user_id}`}><BarChart3 />Statistics</Link></Button>}
        {!s.off && may(me.user, "websites") && <Button variant="outline" size="sm" onClick={() => setShow("logs")}><ScrollText />Logs</Button>}
        {!s.off && change && !s.https && <Button variant="outline" size="sm" disabled={https.isPending} onClick={() => https.mutate(["POST", `/sites/${s.id}/https`])}><Lock />{https.isPending ? "Getting certificate…" : "Turn on HTTPS"}</Button>}
        {paused && !dead && change && <Button size="sm" disabled={hostOff || act.isPending} onClick={() => post("power", { on: true })}>{act.isPending ? "Starting…" : "Turn on"}</Button>}
        {live && !dead && copies && <Button size="sm" onClick={() => setShow("live")}><Rocket />Put live</Button>}
        {!dead && change && <ConfirmDelete what="website" name={s.domain} text={d.databases.some((x) => x.copied && x.site_id === s.id) ? "All of its files are deleted, and the databases that were made for this staging copy. The live website is not touched." : "All of its files are deleted. Its database, email and DNS stay."} busy={del.isPending} run={() => del.mutate(["DELETE", `/sites/${s.id}?confirm=${s.domain}`])} trigger={<Button variant="ghost" size="sm" className="ml-auto" aria-label={`Delete ${s.domain}`}><Trash2 /></Button>} />}
      </CardContent>
      <Dialog open={!!show} onOpenChange={() => setShow("")}>
        {show === "logs" && <Logs s={s} />}{show === "ssh" && <Ssh s={s} />}{show === "conf" && <Conf s={s} me={me} />}{show === "version" && <VersionBox s={s} close={() => setShow("")} />}
        {show === "git" && <GitBox s={s} />}{show === "redis" && <RedisBox s={s} />}{show === "copy" && <CopyBox s={s} d={d} close={() => setShow("")} />}{show === "live" && live && <LiveBox s={s} live={live} d={d} close={() => setShow("")} />}
      </Dialog>
    </Card>
  )
}

function CopyBox({ s, d, close }: { s: Site; d: AccountDetail; close: () => void }) {
  const taken = d.sites.map((x) => x.domain)
  const [name, setName] = useState(() => ["staging", "staging2", "staging3"].map((x) => `${x}.${s.domain}`).find((x) => !taken.includes(x)) ?? "")
  const [left, setLeft] = useState<string[]>([])
  const go = useChange<{ left: string[]; warning?: string }>("The staging copy is ready")
  const dbs = d.databases.filter((x) => x.site_id === s.id && x.kind !== "mongo"), mongo = d.databases.some((x) => x.kind === "mongo")
  if (left.length) return (
    <DialogContent><DialogHeader><DialogTitle>The copy is made, but it is off</DialogTitle><DialogDescription>These files in {name} name a database of another website. If the copy were on, it could change the data there. Put the new database in them, then turn the copy on.</DialogDescription></DialogHeader>
      <ul className="grid gap-1 rounded-md bg-muted p-3 font-mono text-xs">{left.map((f) => <li key={f}>{f}</li>)}</ul>
      <p className="text-sm text-muted-foreground">The new databases are listed under Databases, where you can also give them a new password.</p>
      <DialogFooter><Button onClick={close}>Close</Button></DialogFooter></DialogContent>
  )
  return (
    <DialogContent className="max-h-[90vh] overflow-y-auto"><form className="grid gap-5" onSubmit={(e) => { e.preventDefault(); go.mutate(["POST", `/sites/${s.id}/copy`, { domain: name }], { onSuccess: (r) => (r.left?.length ? setLeft(r.left) : close()) }) }}>
      <DialogHeader><DialogTitle>Make a staging copy of {s.domain}</DialogTitle><DialogDescription>A second website with the same files{dbs.length ? " and a copy of the data" : ""}. Try your changes there; visitors keep seeing the live website.</DialogDescription></DialogHeader>
      <Field label="Address of the copy" hint="It counts as one website in your package."><Input value={name} onChange={(e) => setName(e.target.value)} required /></Field>
      <ul className="grid list-disc gap-1 pl-5 text-sm text-muted-foreground">
        <li>{dbs.length ? `It gets ${dbs.length === 1 ? "its own copy of the database" : `its own copies of ${dbs.length} databases`}, with a new password.` : "No database belongs to this website in the panel, so none is copied."}</li>
        {mongo && <li>MongoDB databases are not copied.</li>}
        <li>Scheduled jobs are not copied, and search engines are asked not to list it.</li>
      </ul>
      <DialogFooter><Button type="submit" disabled={go.isPending || !name}>{go.isPending ? "Copying…" : "Make the copy"}</Button></DialogFooter>
    </form></DialogContent>
  )
}

function LiveBox({ s, live, d, close }: { s: Site; live: Site; d: AccountDetail; close: () => void }) {
  const has = d.databases.some((x) => x.site_id === s.id && x.copied)
  const [data, setData] = useState<"" | "yes" | "no">(has ? "" : "no")
  const go = useChange(`${live.domain} now has your changes`, close)
  const pick = (v: "yes" | "no", title: string, text: string) => (
    <label className="flex cursor-pointer items-start gap-3 rounded-md border p-3 text-sm has-checked:border-primary has-checked:bg-muted/50"><input type="radio" name="data" className="mt-1 accent-primary" checked={data === v} onChange={() => setData(v)} disabled={go.isPending} />
      <span className="grid gap-1"><span className="font-medium">{title}</span><span className="text-muted-foreground">{text}</span></span></label>
  )
  return (
    <DialogContent><DialogHeader><DialogTitle>Put {s.domain} live</DialogTitle><DialogDescription>The files of {live.domain} are replaced by the files of the copy. A backup of the live website is made first, so you can go back.</DialogDescription></DialogHeader>
      {has && <div role="radiogroup" aria-label="What to put live" className="grid gap-2">
        {pick("no", "Files only", "Themes, plugins and code. Pages and settings that you changed in the copy are in its database and stay there.")}
        {pick("yes", "Files and data", `Everything. Orders, comments and other data that ${live.domain} received since the copy was made are lost.`)}
      </div>}
      <p className="text-sm text-muted-foreground">{live.domain} keeps its own settings file and password, and the files that were uploaded there since.</p>
      <DialogFooter><Button variant="outline" onClick={close} disabled={go.isPending}>Cancel</Button><Button disabled={!data || go.isPending} onClick={() => go.mutate(["POST", `/sites/${s.id}/live`, { database: data === "yes" }])}>{go.isPending ? "Saving and copying…" : "Put live"}</Button></DialogFooter>
    </DialogContent>
  )
}

function RedisBox({ s }: { s: Site }) {
  const go = useChange(s.redis ? "The cache is off" : "The cache is on"), wp = s.kind === "wordpress", host = `panel-${s.username}-${s.id}-cache`
  return (
    <DialogContent><DialogHeader><DialogTitle>Redis cache of {s.domain}</DialogTitle><DialogDescription>{wp ? "WordPress keeps the answers of its database in memory, so pages that cannot come from the page cache, such as a shop's basket or the admin area, need less work." : "A fast store in memory for sessions, caches and queues. It speaks the language of Redis and belongs to this website only."}</DialogDescription></DialogHeader>
      <div className="grid grid-cols-1 gap-5">
        <Toggle checked={s.redis} disabled={go.isPending} onChange={(on) => go.mutate(["POST", `/sites/${s.id}/redis`, { on }])} label={go.isPending ? "Changing…" : "Redis cache"} hint={`The website restarts. It uses up to 64 MB of the memory in your package.${s.redis && !wp ? " Turning it off deletes what is in it." : ""}`} />
        {s.redis && (wp ? <p className="text-sm text-muted-foreground">WordPress is connected with the plugin Redis Object Cache. You see its figures in WordPress under Settings, Redis.</p>
          : <div className="grid min-w-0 grid-cols-1 gap-2"><CopyLine label="Host" value={host} /><CopyLine label="Port" value="6379" /><p className="text-sm text-muted-foreground">Your code finds these in the environment as REDIS_HOST, REDIS_PORT and REDIS_URL. There is no password; only your own websites reach it.{s.kind === "laravel" && " In .env, set CACHE_STORE, SESSION_DRIVER or QUEUE_CONNECTION to redis."}</p></div>)}
      </div>
    </DialogContent>
  )
}

function Logs({ s }: { s: Site }) {
  const l = useGet<{ logs: string }>(`/sites/${s.id}/logs`, { refetchInterval: 5000 })
  return <DialogContent className="sm:max-w-4xl"><DialogHeader><DialogTitle>Logs of {s.domain}</DialogTitle><DialogDescription>The last 200 lines, newest at the bottom.</DialogDescription></DialogHeader><pre className="max-h-[60vh] min-w-0 overflow-auto rounded-md bg-muted p-3 font-mono text-xs">{l.data?.logs ?? "Loading…"}</pre></DialogContent>
}

function VersionBox({ s, close }: { s: Site; close: () => void }) {
  const lang = langOf(s.kind), name = langName[lang]
  const [v, setV] = useState(s.version)
  const go = useChange(`${s.domain} works on the new version`, close), back = useChange("The website is back on the earlier version", close), auto = useChange("Saved")
  const busy = go.isPending || back.isPending
  return (
    <DialogContent><DialogHeader><DialogTitle>{name} version of {s.domain}</DialogTitle><DialogDescription>It runs {name} {s.release || s.version}. If the website does not work after a change, the panel puts the old version back by itself.</DialogDescription></DialogHeader>
      <div className="grid gap-5">
        <div className="flex flex-wrap items-end gap-2"><div className="min-w-48 flex-1"><Field label="Version"><VersionSelect lang={lang} value={v} onChange={setV} disabled={busy} /></Field></div>
          <Button disabled={busy || v === s.version} onClick={() => go.mutate(["POST", `/sites/${s.id}/version`, { version: v }])}>{go.isPending ? "Changing and checking…" : "Change"}</Button></div>
        <Toggle checked={s.auto_update} disabled={auto.isPending} onChange={(on) => auto.mutate(["POST", `/sites/${s.id}/auto`, { on }])} label={`Install security fixes for ${name} ${s.version} by itself`} hint={`Only inside ${s.version}. It never moves to another version without you.`} />
        {s.prev_release && <div><Button variant="outline" size="sm" disabled={busy} onClick={() => back.mutate(["POST", `/sites/${s.id}/back`])}>{back.isPending ? "Going back…" : `Go back to ${name} ${s.prev_release}`}</Button></div>}
      </div>
    </DialogContent>
  )
}

export const Toggle = ({ checked, onChange, label, hint, disabled }: { checked: boolean; onChange: (on: boolean) => void; label: string; hint?: string; disabled?: boolean }) => (
  <label className="flex cursor-pointer items-start gap-3 text-sm"><input type="checkbox" role="switch" checked={checked} disabled={disabled} onChange={(e) => onChange(e.target.checked)} className="relative mt-0.5 h-5 w-9 shrink-0 cursor-pointer appearance-none rounded-full bg-input transition-colors before:absolute before:top-0.5 before:left-0.5 before:size-4 before:rounded-full before:bg-background before:shadow-sm before:transition-transform checked:bg-primary checked:before:translate-x-4 focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none disabled:opacity-50" />
    <span className="grid gap-0.5"><span className="font-medium">{label}</span>{hint && <span className="text-xs text-muted-foreground">{hint}</span>}</span></label>
)

function Conf({ s, me }: { s: Site; me: Me }) {
  const server = me.web_server === "apache" ? "Apache" : "Nginx"
  const save = useChange("The new settings work and are in use"), undo = useChange<{ custom: boolean }>("The settings before are in use again")
  const [err, setErr] = useState("")
  return (
    <DialogContent className="sm:max-w-xl"><DialogHeader><DialogTitle>{server} settings of {s.domain}</DialogTitle><DialogDescription>{s.custom_conf ? "This website uses your own settings." : "This website uses the panel's standard settings."}</DialogDescription></DialogHeader>
      <ol className="grid gap-4 text-sm">
        <li className="flex flex-wrap items-center justify-between gap-3"><span>1. Edit <code className="font-mono text-xs">web-server/{me.web_server}.conf</code> in VS Code and save the file.</span><Button size="sm" variant="outline" onClick={() => openWindow(`/sites/${s.id}/conf/open`, "VS Code")}><FileCog />Open in VS Code</Button></li>
        <li className="flex flex-wrap items-center justify-between gap-3"><span>2. Test it. It is used only if {server} accepts it.</span><Button size="sm" disabled={save.isPending} onClick={() => { setErr(""); save.mutate(["POST", `/sites/${s.id}/conf/save`], { onError: (e) => setErr(e.message) }) }}>{save.isPending ? "Testing…" : "Test and use"}</Button></li>
      </ol>
      {err && <pre role="alert" className="max-h-48 min-w-0 overflow-auto rounded-md bg-muted p-3 font-mono text-xs whitespace-pre-wrap text-destructive">{err}</pre>}
      {s.custom_conf && <div className="border-t pt-4"><Button size="sm" variant="outline" disabled={undo.isPending} onClick={() => undo.mutate(["POST", `/sites/${s.id}/conf/undo`])}>Undo the last change</Button></div>}
    </DialogContent>
  )
}

type SSH = { keys: { id: number; name: string; fingerprint: string; created_at: string }[]; password: boolean; host: string; port: number; username: string }

function Ssh({ s }: { s: Site }) {
  const q = useGet<SSH>(`/sites/${s.id}/ssh`)
  const [k, setK] = useState({ name: "", key: "" })
  const [pw, setPw] = useState("")
  const add = useChange("Key added", () => setK({ name: "", key: "" })), del = useChange("Key removed"), pass = useChange<{ password?: string } | null>(undefined, (r) => setPw(r?.password ?? ""))
  const d = q.data
  return (
    <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-2xl"><DialogHeader><DialogTitle>SSH and SFTP for {s.domain}</DialogTitle><DialogDescription>For a terminal on your computer, FileZilla, or VS Code. It reaches this website only.</DialogDescription></DialogHeader>
      {!d ? <Skeleton className="h-40" /> : <div className="grid min-w-0 gap-6">
        <div className="grid min-w-0 gap-2"><CopyLine label="Terminal" value={`ssh -p ${d.port} ${d.username}@${d.host}`} /><CopyLine label="Files" value={`sftp -P ${d.port} ${d.username}@${d.host}`} /></div>
        <section className="grid gap-3"><h3 className="text-sm font-medium">Keys</h3>
          {d.keys.length > 0 && <div className="rounded-lg border"><Table><TableBody>{d.keys.map((x) => <TableRow key={x.id}><TableCell className="pl-4 font-medium">{x.name}</TableCell><TableCell className="max-w-56 truncate font-mono text-xs text-muted-foreground">{x.fingerprint}</TableCell><TableCell className="pr-4 text-right"><Button size="icon" variant="ghost" aria-label={`Remove ${x.name}`} onClick={() => del.mutate(["DELETE", `/sites/${s.id}/ssh/keys/${x.id}`])}><Trash2 /></Button></TableCell></TableRow>)}</TableBody></Table></div>}
          <form className="grid gap-3" onSubmit={(e) => { e.preventDefault(); add.mutate(["POST", `/sites/${s.id}/ssh/keys`, k]) }}>
            <Textarea aria-label="Public key" className="font-mono text-xs" rows={3} required placeholder="ssh-ed25519 AAAA… you@laptop" value={k.key} onChange={(e) => setK({ ...k, key: e.target.value })} />
            <div className="flex flex-wrap gap-2"><Input className="max-w-56" aria-label="Name of the key" maxLength={60} placeholder="Name, such as Laptop" value={k.name} onChange={(e) => setK({ ...k, name: e.target.value })} /><Button type="submit" variant="outline" disabled={add.isPending}>Add key</Button></div>
          </form></section>
        <section className="grid gap-3"><h3 className="text-sm font-medium">Password</h3>
          {pw ? <><p className="text-sm text-muted-foreground">Save it now. The panel does not show it again.</p><CopyLine label="Password" value={pw} /></> : <p className="text-sm text-muted-foreground">{d.password ? "Password sign-in is on." : "Password sign-in is off. A key is safer."}</p>}
          <div className="flex gap-2"><Button size="sm" variant="outline" disabled={pass.isPending} onClick={() => pass.mutate(["POST", `/sites/${s.id}/ssh/password`, { on: true }])}>{d.password ? "Make a new password" : "Make a password"}</Button>{d.password && <Button size="sm" variant="ghost" onClick={() => pass.mutate(["POST", `/sites/${s.id}/ssh/password`, { on: false }])}>Turn off</Button>}</div></section>
      </div>}
    </DialogContent>
  )
}

/* ---- statistics ---- */

type Totals = Record<"hits" | "visitors" | "bytes" | "ms" | "slow" | "cached" | "s4" | "s5" | "checks" | "fails" | "check_ms", number>
type SiteStats = { unit: "hour" | "day"; points: { at: string; hits: number; visitors: number; bytes: number; ms: number | null; errors: number; checks: number; fails: number }[]; total: Totals; tops: { kind: "page" | "from" | "error" | "slow"; name: string; hits: number; ms: number }[] | null }

const count = (n: number) => new Intl.NumberFormat(undefined, { notation: n >= 10000 ? "compact" : "standard", maximumFractionDigits: 1 }).format(n)

export function SiteStatsPage() {
  const { id } = useParams()
  const at = new URLSearchParams(location.search), name = at.get("name") ?? "website", account = Number(at.get("account"))
  const [range, setRange] = useState<"day" | "week" | "month" | "year">("week")
  const q = useGet<SiteStats>(`/sites/${Number(id)}/stats?range=${range}`, { refetchInterval: 60_000 })
  const d = q.data, t = d?.total
  const label = (s: string) => new Date(s).toLocaleString(undefined, d?.unit === "hour" ? { hour: "2-digit", minute: "2-digit" } : { day: "numeric", month: "short" })
  const top = (kind: string) => (d?.tops ?? []).filter((x) => x.kind === kind)
  const times = d?.points.map((p) => p.at) ?? []
  return (
    <Page title={`Statistics: ${name}`} text="Counted on the server, without cookies and without storing visitors' addresses. Search engines and other robots are left out of visitors and pages." actions={<><Range value={range} onChange={setRange} options={{ day: "24 hours", week: "7 days", month: "30 days", year: "Year" }} />{account > 0 && <Button variant="outline" asChild><Link to={`/accounts/${account}`}>Back</Link></Button>}</>}>
      {q.error ? <p className="text-destructive">{q.error.message}</p> : !d || !t ? <Skeleton className="h-96" /> : <>
        <Stats>
          <Stat label="Visitors" value={count(t.visitors)} note="Counted once a day" /><Stat label="Requests" value={count(t.hits)} note={`${bytes(t.bytes)} sent`} />
          <Stat label="Average answer time" value={t.hits ? (t.ms < 1 ? "Under 1 ms" : `${t.ms} ms`) : "No visits"} note={t.hits ? `${((t.slow / t.hits) * 100).toFixed(1)}% took over a second` : undefined} />
          <Stat label="Uptime" value={t.checks ? `${(100 - (t.fails / t.checks) * 100).toFixed(t.fails ? 2 : 0)}%` : "Not measured"} note="Checked every minute" />
        </Stats>
        <div className="grid items-start gap-6 lg:grid-cols-2">
          <Card><CardContent><Chart kind="bar" title="Visitors" at={times} label={label} format={count} series={[{ name: "Visitors", values: d.points.map((p) => p.visitors) }]} /></CardContent></Card>
          <Card><CardContent><Chart title="Answer time" at={times} label={label} format={(n) => `${Math.round(n)} ms`} series={[{ name: "Average", values: d.points.map((p) => p.ms) }]} /></CardContent></Card>
          <Tops title="Most visited pages" rows={top("page")} none="No visits in this period." unit="views" />
          <Tops title="Where visitors come from" rows={top("from")} none="No links from other websites yet." unit="visits" />
          <Tops title="Slowest pages" rows={top("slow")} none="No page took longer than 0.3 seconds on average." ms />
          <Tops title="Errors" rows={top("error")} none="No errors in this period." unit="times" />
        </div>
        {t.cached > 0 && <p className="text-sm text-muted-foreground">The page cache answered {((t.cached / t.hits) * 100).toFixed(0)}% of the requests.</p>}
      </>}
    </Page>
  )
}

function Tops({ title, rows, none, unit, ms }: { title: string; rows: { name: string; hits: number; ms: number }[]; none: string; unit?: string; ms?: boolean }) {
  return <Card><CardHeader><CardTitle>{title}</CardTitle></CardHeader><CardContent>{rows.length ? <Table><TableBody>{rows.map((r) => <TableRow key={r.name}><TableCell className="max-w-0 w-full truncate font-mono text-xs" title={r.name}>{r.name}</TableCell><TableCell className="text-right whitespace-nowrap tabular-nums">{ms ? `${r.ms} ms` : `${count(r.hits)} ${unit}`}</TableCell></TableRow>)}</TableBody></Table> : <p className="text-sm text-muted-foreground">{none}</p>}</CardContent></Card>
}

/* ---- scheduled jobs ---- */

type Job = { id: number; site_id: number; domain: string; name: string; schedule: string; command: string; enabled: boolean; running: boolean; last_at: string | null; last_exit: number | null; last_ms: number | null; last_output: string; next_at: string | null }
const often: [string, string][] = [["*/5 * * * *", "Every 5 minutes"], ["0 * * * *", "Every hour"], ["0 3 * * *", "Every night at 03:00"], ["0 3 * * 1", "Every Monday at 03:00"], ["0 3 1 * *", "On the 1st of each month"]]
const sample: Record<string, string> = { wordpress: "php /site/public/wp-cron.php", laravel: "php artisan schedule:run", php: "php /site/public/job.php", node: "node job.js", python: "python job.py" }

export function Jobs({ d, me }: { d: AccountDetail; me: Me }) {
  const q = useGet<{ jobs: Job[]; zone: string }>(`/accounts/${d.account.id}/jobs`, { refetchInterval: 10_000 })
  const sites = d.sites.filter((s) => s.kind !== "static" && s.kind !== "n8n")
  const [f, setF] = useState<Pick<Job, "id" | "site_id" | "name" | "schedule" | "command" | "enabled"> | null>(null)
  const [out, setOut] = useState<Job | null>(null)
  const save = useChange("Job saved"), run = useChange("Job started"), del = useChange("Job deleted")
  const change = may(me.user, "jobs", true) && !d.account.off, own = f && !often.some(([s]) => s === f.schedule)
  const jobs = q.data?.jobs ?? []
  return (
    <div className="grid gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3"><p className="text-sm text-muted-foreground">Commands that run by themselves inside a website. Times are in {q.data?.zone ?? "the server's time zone"}.</p>
        {change && sites.length > 0 && <Button onClick={() => setF({ id: 0, site_id: sites[0].id, name: "", schedule: "0 * * * *", command: sample[sites[0].kind] ?? "", enabled: true })}><Plus />Add job</Button>}</div>
      {jobs.length ? <div className="overflow-x-auto rounded-lg border"><Table><TableBody>{jobs.map((j) => (
        <TableRow key={j.id}><TableCell className="pl-4"><span className="font-medium">{j.name}</span><span className="block text-xs text-muted-foreground">{j.domain}</span></TableCell>
          <TableCell>{often.find(([s]) => s === j.schedule)?.[1] ?? <code className="font-mono text-xs">{j.schedule}</code>}<span className="block text-xs text-muted-foreground">{j.next_at ? `Next: ${when(j.next_at)}` : "Off"}</span></TableCell>
          <TableCell>{j.running ? "Running…" : j.last_at ? <button className="text-left hover:underline" onClick={() => setOut(j)}><span className={j.last_exit ? "text-destructive" : "text-good"}>{j.last_exit ? `Failed (${j.last_exit})` : "Worked"}</span><span className="block text-xs text-muted-foreground">{when(j.last_at)}</span></button> : <span className="text-muted-foreground">Not run yet</span>}</TableCell>
          <TableCell className="pr-4 text-right whitespace-nowrap">{change && <><Button size="sm" variant="ghost" disabled={j.running || run.isPending} onClick={() => run.mutate(["POST", `/jobs/${j.id}/run`])}>Run now</Button><Button size="sm" variant="ghost" onClick={() => setF(j)}>Edit</Button><Button size="icon" variant="ghost" className="size-8" aria-label={`Delete ${j.name}`} onClick={() => { if (window.confirm(`Delete the job "${j.name}"?`)) del.mutate(["DELETE", `/jobs/${j.id}`]) }}><Trash2 /></Button></>}</TableCell></TableRow>))}</TableBody></Table></div>
        : !q.isPending && <Empty icon={RotateCw} title="No scheduled jobs" text={sites.length ? "Add one for a Laravel scheduler, a backup script or anything else that should run by itself." : "Jobs run inside a PHP, Node.js or Python website. Add one first."} />}
      <FormDialog open={!!f} setOpen={() => setF(null)} title={f?.id ? "Edit job" : "New scheduled job"} action="Save job" busy={save.isPending} submit={(close) => save.mutate(["POST", `/sites/${f!.site_id}/jobs`, { id: f!.id, name: f!.name, schedule: f!.schedule, command: f!.command, enabled: f!.enabled }], { onSuccess: close })}>
        {f && <>
          <Field label="Website"><Select value={String(f.site_id)} disabled={!!f.id} onValueChange={(v) => setF({ ...f, site_id: Number(v), command: sample[sites.find((s) => s.id === Number(v))?.kind ?? ""] ?? f.command })}><SelectTrigger className="w-full" aria-label="Website"><SelectValue /></SelectTrigger><SelectContent>{sites.map((s) => <SelectItem key={s.id} value={String(s.id)}>{s.domain}</SelectItem>)}</SelectContent></Select></Field>
          <Field label="Name" id="job-name"><Input id="job-name" required maxLength={60} value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} /></Field>
          <Field label="Command" id="job-cmd" hint="It starts in the folder /site and can run for 9 minutes at most."><Input id="job-cmd" className="font-mono" required maxLength={2000} value={f.command} onChange={(e) => setF({ ...f, command: e.target.value })} /></Field>
          <Field label="How often"><Select value={own ? "own" : f.schedule} onValueChange={(v) => setF({ ...f, schedule: v === "own" ? "15 4 * * *" : v })}><SelectTrigger className="w-full" aria-label="How often"><SelectValue /></SelectTrigger><SelectContent>{often.map(([v, t]) => <SelectItem key={v} value={v}>{t}</SelectItem>)}<SelectItem value="own">My own schedule</SelectItem></SelectContent></Select></Field>
          {own && <Field label="Schedule" id="job-when" hint="Minute, hour, day, month and weekday, as in cron."><Input id="job-when" className="font-mono" required value={f.schedule} onChange={(e) => setF({ ...f, schedule: e.target.value })} /></Field>}
          <Toggle checked={f.enabled} onChange={(enabled) => setF({ ...f, enabled })} label="On" />
        </>}
      </FormDialog>
      <Dialog open={!!out} onOpenChange={() => setOut(null)}><DialogContent className="sm:max-w-3xl"><DialogHeader><DialogTitle>Last run of {out?.name}</DialogTitle><DialogDescription>{out?.last_at && when(out.last_at)}{out?.last_ms != null && `, ${(out.last_ms / 1000).toFixed(1)} seconds`}</DialogDescription></DialogHeader><pre className="max-h-[60vh] min-w-0 overflow-auto rounded-md bg-muted p-3 font-mono text-xs whitespace-pre-wrap">{out?.last_output || "It printed nothing."}</pre></DialogContent></Dialog>
    </div>
  )
}
