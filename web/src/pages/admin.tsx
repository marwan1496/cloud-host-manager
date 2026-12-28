// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

import { Bell, Blocks, CheckCheck, Package, Plus, Search, ShieldCheck, Trash2, Users } from "lucide-react"
import { useState } from "react"
import { Link, useNavigate } from "react-router"
import { CopyLine, Empty, Field, FormDialog, Page, PasswordField, Status } from "@/components/bits"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Checkbox } from "@/components/ui/checkbox"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { Renewal } from "@/pages/home"
import { Toggle } from "@/pages/site"
import { diskSpeed, may, megabytes, newPassword, roleName, useChange, useGet, when, wholeServer, type Account, type Activity, type Addons, type Disk, type DiskLimit, type Me, type Notice, type Plan, type Role } from "@/lib/api"

export const accountForm = (a?: Account) => ({
  name: a?.name ?? "", email: a?.email ?? "", plan_id: String(a?.plan_id ?? ""), parent_id: String(a?.parent_id ?? 0),
  renews_on: a?.renews_on?.slice(0, 10) ?? "", price: a?.price_cents ? (a.price_cents / 100).toFixed(2) : "", currency: a?.currency ?? "USD", period_months: a?.period_months ?? 12,
})
type AF = ReturnType<typeof accountForm>
export const accountBody = (f: AF, role: Role) => ({
  name: f.name, email: f.email, parent_id: Number(f.parent_id), renews_on: f.renews_on, price_cents: Math.round(Number(f.price || 0) * 100), currency: f.currency, period_months: Number(f.period_months),
  ...(role === "customer" ? { plan_id: Number(f.plan_id) } : {}),
})

export function AccountForm({ f, setF, role, self }: { f: AF; setF: (f: AF) => void; role: Role; self?: number }) {
  const plans = useGet<Plan[]>("/plans"), accounts = useGet<Account[]>("/accounts")
  const parents = (accounts.data ?? []).filter((a) => a.id !== self && ((a.role === "reseller" && role !== "reseller") || (a.role === "client" && role === "customer")))
  return (
    <div className="grid gap-4 sm:grid-cols-2">
      <Field label="Name" id="acc-name"><Input id="acc-name" maxLength={100} value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} /></Field>
      <Field label="Email" id="acc-email"><Input id="acc-email" type="email" required value={f.email} onChange={(e) => setF({ ...f, email: e.target.value })} /></Field>
      {role === "customer" && <Field label="Package"><Select value={f.plan_id} onValueChange={(plan_id) => setF({ ...f, plan_id })} required><SelectTrigger className="w-full" aria-label="Package"><SelectValue placeholder="Choose a package" /></SelectTrigger><SelectContent>{plans.data?.map((p) => <SelectItem key={p.id} value={String(p.id)}>{p.name}</SelectItem>)}</SelectContent></Select></Field>}
      {role !== "reseller" && <Field label="Belongs to"><Select value={f.parent_id} onValueChange={(parent_id) => setF({ ...f, parent_id })}><SelectTrigger className="w-full" aria-label="Belongs to"><SelectValue /></SelectTrigger><SelectContent><SelectItem value="0">Me</SelectItem>{f.parent_id !== "0" && !parents.some((p) => String(p.id) === f.parent_id) && <SelectItem value={f.parent_id}>Current owner</SelectItem>}{parents.map((p) => <SelectItem key={p.id} value={String(p.id)}>{p.name || p.username} ({roleName[p.role].toLowerCase()})</SelectItem>)}</SelectContent></Select></Field>}
      <Field label="Renews on" id="acc-renew"><Input id="acc-renew" type="date" value={f.renews_on} onChange={(e) => setF({ ...f, renews_on: e.target.value })} /></Field>
      <Field label="Renewal period in months" id="acc-months"><Input id="acc-months" type="number" min={1} max={120} required value={f.period_months} onChange={(e) => setF({ ...f, period_months: +e.target.value })} /></Field>
      <Field label="Price" id="acc-price"><Input id="acc-price" type="number" min={0} step="0.01" value={f.price} onChange={(e) => setF({ ...f, price: e.target.value })} /></Field>
      <Field label="Currency" id="acc-cur"><Input id="acc-cur" maxLength={3} minLength={3} required value={f.currency} onChange={(e) => setF({ ...f, currency: e.target.value.toUpperCase() })} /></Field>
    </div>
  )
}

function NewAccount({ me }: { me: Me }) {
  const nav = useNavigate()
  const [role, setRole] = useState<Role>("customer")
  const [f, setF] = useState(() => accountForm())
  const [login, setLogin] = useState(() => ({ username: "", password: newPassword() }))
  const main = useGet<Plan[]>("/plans").data?.find((p) => p.default)
  const c = useChange<{ id: number }>("Account created", (r) => nav(`/accounts/${r.id}`))
  const chosen = { ...f, plan_id: f.plan_id || String(main?.id ?? "") }
  const hint: Record<string, string> = { customer: "Hosts websites, email and databases in one package.", client: "One login for a customer with several hosting accounts.", reseller: "Creates packages and customers of their own." }
  return (
    <FormDialog wide trigger={<Button><Plus />New account</Button>} title="New account" text="The customer uses this username and password to sign in." action="Create account" busy={c.isPending} submit={() => c.mutate(["POST", "/accounts", { ...login, role, ...accountBody(chosen, role) }])}>
      <Field label="Type" hint={hint[role]}><Select value={role} onValueChange={(r) => setRole(r as Role)}><SelectTrigger className="w-full" aria-label="Type"><SelectValue /></SelectTrigger><SelectContent><SelectItem value="customer">Hosting account</SelectItem><SelectItem value="client">Client with several accounts</SelectItem>{wholeServer(me.user.role) && <SelectItem value="reseller">Reseller</SelectItem>}</SelectContent></Select></Field>
      <Field label="Username" id="acc-user" hint="3 to 16 lowercase letters or numbers. It cannot be changed later."><Input id="acc-user" className="font-mono" required pattern="[a-z][a-z0-9]{2,15}" autoCapitalize="none" autoComplete="off" value={login.username} onChange={(e) => setLogin({ ...login, username: e.target.value.toLowerCase() })} /></Field>
      <PasswordField value={login.password} onChange={(password) => setLogin({ ...login, password })} />
      <AccountForm f={chosen} setF={setF} role={role} />
    </FormDialog>
  )
}

export function AccountsPage({ me }: { me: Me }) {
  const accounts = useGet<Account[]>("/accounts"), plans = useGet<Plan[]>("/plans")
  const [q, setQ] = useState("")
  const rows = (accounts.data ?? []).filter((a) => `${a.username} ${a.name} ${a.email} ${a.parent_name}`.toLowerCase().includes(q.toLowerCase().trim()))
  return (
    <Page title="Accounts" text="Open an account to manage its websites, email, databases and DNS." actions={!may(me.user, "accounts", true) ? null : plans.data?.length ? <NewAccount me={me} /> : plans.data && <Button asChild><Link to="/plans">Create a package first</Link></Button>}>
      <div className="relative max-w-sm"><Search className="absolute top-2.5 left-3 size-4 text-muted-foreground" aria-hidden /><Input className="pl-9" placeholder="Search accounts" aria-label="Search" value={q} onChange={(e) => setQ(e.target.value)} /></div>
      {accounts.isPending ? <Skeleton className="h-64" /> : rows.length ? (
        <div className="overflow-x-auto rounded-lg border"><Table>
          <TableHeader><TableRow><TableHead className="pl-4">Account</TableHead><TableHead>Package</TableHead><TableHead>Belongs to</TableHead><TableHead className="text-right">Websites</TableHead><TableHead>Renews</TableHead><TableHead className="pr-4">Status</TableHead></TableRow></TableHeader>
          <TableBody>{rows.map((a) => (
            <TableRow key={a.id}><TableCell className="pl-4"><Link className="font-medium hover:underline" to={`/accounts/${a.id}`}>{a.username}</Link><span className="block text-xs text-muted-foreground">{a.name || a.email}</span></TableCell><TableCell>{a.role === "customer" ? a.plan_name : <Badge variant="secondary">{roleName[a.role]}</Badge>}</TableCell><TableCell>{a.parent_name || <span className="text-muted-foreground">Me</span>}</TableCell><TableCell className="text-right tabular-nums">{a.role === "customer" ? a.sites : ""}</TableCell><TableCell><Renewal on={a.renews_on} /></TableCell><TableCell className="pr-4"><Status off={a.off} /></TableCell></TableRow>))}</TableBody>
        </Table></div>
      ) : <Empty icon={Users} title={q ? "No match" : "No accounts yet"} text={q ? "Try part of the username or email." : "Create a package, then add your first customer."} />}
    </Page>
  )
}

type NumKey = "mem_mb" | "cpu_pct" | "max_sites" | "max_mailboxes" | "max_databases" | "mail_hour" | "mail_day"

export function PlansPage({ me }: { me: Me }) {
  const plans = useGet<Plan[]>("/plans")
  const blank: Plan = { id: 0, name: "", mem_mb: 1024, cpu_pct: 100, max_sites: 3, max_mailboxes: 10, max_databases: 3, disk_mb: 10240, mail_mb: 5120, terminal: true, web_conf: true, mail_hour: 100, mail_day: 500, used: 0, disk_mode: "auto", disk_mbs: 0, disk_ops: 0, default: false }
  const [f, setF] = useState<Plan | null>(null)
  const main = useChange("Default package changed"), save = useChange("Package saved"), del = useChange("Package deleted")
  const change = may(me.user, "plans", true)
  const num = (k: NumKey, label: string, hint?: string, min = 0) => <Field label={label} id={k} hint={hint}><Input id={k} type="number" min={min} required value={f![k]} onChange={(e) => setF({ ...f!, [k]: +e.target.value })} /></Field>
  const gb = (k: "disk_mb" | "mail_mb", label: string) => <Field label={label} id={k} hint="0 means no limit."><Input id={k} type="number" min={0} step="any" required value={+(f![k] / 1024).toFixed(2)} onChange={(e) => setF({ ...f!, [k]: Math.round(+e.target.value * 1024) })} /></Field>
  return (
    <Page title="Packages" text="A package sets what each hosting account can use. Changes apply at once to every account on it." actions={change && <Button onClick={() => setF(blank)}><Plus />New package</Button>}>
      {plans.isPending ? <Skeleton className="h-40" /> : plans.data?.length ? (
        <div className="overflow-x-auto rounded-lg border"><Table><TableHeader><TableRow><TableHead className="pl-4">Package</TableHead><TableHead className="text-right">Storage</TableHead><TableHead className="text-right">Memory</TableHead><TableHead className="text-right">Processor</TableHead><TableHead className="text-right">Disk speed</TableHead><TableHead className="text-right">Websites</TableHead><TableHead className="text-right">Databases</TableHead><TableHead className="text-right">Email</TableHead><TableHead className="text-right">Accounts</TableHead><TableHead /></TableRow></TableHeader>
          <TableBody>{plans.data.map((p) => <TableRow key={p.id} className="tabular-nums"><TableCell className="pl-4 font-medium"><span className="flex items-center gap-2">{p.name}{p.default && <Badge variant="secondary">Default</Badge>}</span></TableCell><TableCell className="text-right">{megabytes(p.disk_mb)}</TableCell><TableCell className="text-right">{megabytes(p.mem_mb)}</TableCell><TableCell className="text-right">{p.cpu_pct}%</TableCell><TableCell className="text-right whitespace-nowrap">{p.speed ? (p.disk_mode === "auto" && !p.speed.read_mb ? "Not measured yet" : diskSpeed(p.speed)) : "Not available"}</TableCell><TableCell className="text-right">{p.max_sites}</TableCell><TableCell className="text-right">{p.max_databases}</TableCell><TableCell className="text-right">{p.max_mailboxes ? <>{megabytes(p.mail_mb)}<span className="block text-xs text-muted-foreground">{p.max_mailboxes} mailboxes</span></> : "None"}</TableCell><TableCell className="text-right">{p.used}</TableCell><TableCell className="pr-4 text-right whitespace-nowrap">{change && <>{!p.default && <Button size="sm" variant="ghost" disabled={main.isPending} onClick={() => main.mutate(["POST", `/plans/${p.id}/default`])}>Make default</Button>}<Button size="sm" variant="ghost" onClick={() => setF(p)}>Edit</Button><Button size="icon" variant="ghost" className="size-8" aria-label={`Delete ${p.name}`} disabled={p.used > 0 || del.isPending} onClick={() => { if (window.confirm(`Delete the package "${p.name}"?`)) del.mutate(["DELETE", `/plans/${p.id}`]) }}><Trash2 /></Button></>}</TableCell></TableRow>)}</TableBody></Table></div>
      ) : <Empty icon={Package} title="No packages yet" text="Create your first package, for example Starter with 10 GB for websites, 5 GB for email and 3 websites." />}
      {me.user.role === "admin" && <DiskCard />}
      <FormDialog wide open={!!f} setOpen={() => setF(null)} title={f?.id ? "Edit package" : "New package"} action="Save package" busy={save.isPending} submit={(close) => save.mutate(["POST", "/plans", { ...f, used: undefined, owner_id: undefined, default: undefined, speed: undefined }], { onSuccess: close })}>
        {f && <div className="grid gap-4 sm:grid-cols-2"><div className="sm:col-span-2"><Field label="Name" id="plan-name"><Input id="plan-name" required maxLength={60} value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} /></Field></div>
          {gb("disk_mb", "Storage for files and databases in GB")}{gb("mail_mb", "Email storage in GB")}
          {num("max_sites", "Websites")}{num("max_databases", "Databases")}{num("max_mailboxes", "Mailboxes", "0 hides email from the customer.")}{num("mem_mb", "Memory in MB", "Shared by all websites of the account.", 256)}
          {num("cpu_pct", "Processor in %", "100 is one full core. Shared by all websites of the account.", 10)}<DiskField f={f} setF={setF} />{f.max_mailboxes > 0 && <>{num("mail_hour", "Emails an hour")}{num("mail_day", "Emails a day")}</>}
          <div className="grid gap-3 sm:col-span-2"><Toggle checked={f.terminal} onChange={(terminal) => setF({ ...f, terminal })} label="Terminal and SSH" hint="Inside the customer's own websites only." /><Toggle checked={f.web_conf} onChange={(web_conf) => setF({ ...f, web_conf })} label="Change web server settings" hint="Each website has its own web server, so a mistake stays in that website." /></div></div>}
      </FormDialog>
    </Page>
  )
}

const seconds = (d: DiskLimit) => `reading ${d.read_mb.toLocaleString()} MB, writing ${d.write_mb.toLocaleString()} MB, and ${d.read_ops.toLocaleString()} / ${d.write_ops.toLocaleString()} small reads and writes a second`

/** The disk speed of a package: estimated, own numbers or no limit. */
function DiskField({ f, setF }: { f: Plan; setF: (f: Plan) => void }) {
  const d = useGet<Disk>(`/disk?cpu=${f.cpu_pct}`)
  const e = d.data?.estimate
  const hint = d.data && !d.data.limits ? "This server cannot limit the disk speed, because its disk does not support it (for example in Docker). The choice is saved."
    : f.disk_mode === "auto" ? (e?.read_mb ? `Follows the processor limit. Now: ${seconds(e)}.` : "Works after the speed of this server's disk has been measured.")
    : f.disk_mode === "own" ? "Reading and writing get this limit each." : "One busy account can slow down all others."
  const pick = (disk_mode: string) => setF({ ...f, disk_mode: disk_mode as Plan["disk_mode"], ...(disk_mode === "own" && !f.disk_mbs ? { disk_mbs: e?.write_mb || 100, disk_ops: e?.write_ops || 1000 } : {}) })
  return (<>
    <Field label="Disk speed" hint={hint}><Select value={f.disk_mode} onValueChange={pick}><SelectTrigger className="w-full" aria-label="Disk speed"><SelectValue /></SelectTrigger><SelectContent><SelectItem value="auto">Estimated for this server</SelectItem><SelectItem value="own">My own numbers</SelectItem><SelectItem value="none">No limit</SelectItem></SelectContent></Select></Field>
    {f.disk_mode === "own" && <><Field label="Disk speed in MB a second" id="disk_mbs"><Input id="disk_mbs" type="number" min={1} required value={f.disk_mbs} onChange={(x) => setF({ ...f, disk_mbs: +x.target.value })} /></Field><Field label="Small reads or writes a second" id="disk_ops" hint="Databases need these most. 0 means no limit."><Input id="disk_ops" type="number" min={0} required value={f.disk_ops} onChange={(x) => setF({ ...f, disk_ops: +x.target.value })} /></Field></>}
  </>)
}

/** How fast the server's disk is. The estimates of the packages come from it. */
function DiskCard() {
  const d = useGet<Disk>("/disk")
  const go = useChange("The disk is measured, and every account has its new limit")
  if (!d.data) return null
  return (
    <Card><CardHeader><CardTitle>Speed of this server's disk</CardTitle><CardDescription>{!d.data.limits ? "This server cannot limit the disk speed, because its disk does not support it. This is normal in Docker." : d.data.at ? `Measured ${when(d.data.at)}: ${seconds(d.data.server)}.` : "Not measured yet. The panel does it by itself about 10 minutes after it starts."} {d.data.limits && "A package with an estimated speed gets the same part of it as of the processors, from a tenth to a half."}</CardDescription></CardHeader>
      {d.data.limits && <CardContent><Button variant="outline" disabled={go.isPending} onClick={() => go.mutate(["POST", "/disk"])}>{go.isPending ? "Measuring…" : d.data.at ? "Measure again" : "Measure now"}</Button><p className="mt-2 text-xs text-muted-foreground">It takes about 12 seconds and keeps the disk busy meanwhile.</p></CardContent>}</Card>
  )
}

export function NoticesPage() {
  const n = useGet<Notice[]>("/notifications")
  const read = useChange()
  const to = (x: Notice) => x.link || (x.about_id ? `/accounts/${x.about_id}/settings` : "")
  return (
    <Page title="Notifications" text="Important ones are also sent to your email address." actions={n.data?.some((x) => !x.read_at) && <Button variant="outline" onClick={() => read.mutate(["POST", "/notifications/read"])}><CheckCheck />Mark all as read</Button>}>
      {n.isPending ? <Skeleton className="h-40" /> : n.data?.length ? (
        <ul className="divide-y rounded-lg border">{n.data.map((x) => (
          <li key={x.id} className="flex flex-wrap items-center justify-between gap-3 p-4"><div className="flex min-w-0 flex-1 items-start gap-3"><span className={`mt-1.5 size-2 shrink-0 rounded-full ${x.read_at ? "bg-transparent" : x.level === "bad" || x.stage < 0 ? "bg-destructive" : "bg-primary"}`} /><div className="min-w-0"><p className={x.read_at ? "text-muted-foreground" : "font-medium"}>{x.body}</p><p className="text-xs text-muted-foreground">{when(x.created_at)}</p></div></div>{to(x) && <Button size="sm" variant="outline" asChild><Link to={to(x)}>Open</Link></Button>}</li>))}</ul>
      ) : <Empty icon={Bell} title="Nothing new" text="Renewals, problems with websites, full storage and email limits appear here." />}
    </Page>
  )
}

const known: Record<string, { name: string; text: string; how: string; link: string; open?: (h: string) => string }> = {
  imunify360: { name: "Imunify360", text: "Malware scanner and firewall. It needs its own licence. This panel provides the account lists that Imunify360 asks for.", how: "See ADD-ONS.md in the panel's files for the setup steps.", link: "https://docs.imunify360.com/control_panel_integration/" },
  jetbackup: { name: "JetBackup 5", text: "Off-site backups. It needs its own licence, and its Linux edition finds this panel's accounts as Linux users.", how: "See ADD-ONS.md in the panel's files for the setup steps.", link: "https://docs.jetbackup.com/v5.3/adminpanel/gettingStarted.html", open: (h) => `https://${h}:3035/` },
}

export function AddonsPage({ me }: { me: Me }) {
  const a = useGet<Addons>("/addons")
  const [f, setF] = useState({ name: "", url: "https://", for_customers: false })
  const add = useChange("Add-on added"), del = useChange("Add-on removed")
  return (
    <Page title="Add-ons" text="Tools that work beside the panel. cPanel's own plugins do not run here, but these vendors support other panels." actions={me.user.role === "admin" &&
      <FormDialog trigger={<Button><Plus />Add a link</Button>} title="Add a tool to the menu" text="It opens in a new tab." action="Add" busy={add.isPending} submit={(close) => add.mutate(["POST", "/addons", f], { onSuccess: () => { setF({ name: "", url: "https://", for_customers: false }); close() } })}>
        <Field label="Name" id="addon-name"><Input id="addon-name" required maxLength={60} value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} /></Field><Field label="Address" id="addon-url"><Input id="addon-url" type="url" required pattern="https://.+" value={f.url} onChange={(e) => setF({ ...f, url: e.target.value })} /></Field>
        <div className="flex items-center gap-2"><Checkbox id="addon-all" checked={f.for_customers} onCheckedChange={(v) => setF({ ...f, for_customers: v === true })} /><Label htmlFor="addon-all">Show it to customers too</Label></div></FormDialog>}>
      <div className="grid gap-4 md:grid-cols-2">{(a.data?.known ?? []).map((k) => { const i = known[k.key]; return i && (
        <Card key={k.key}><CardHeader className="flex flex-row items-start justify-between gap-3"><CardTitle>{i.name}</CardTitle><Status off={!k.running} on="Running" text={k.installed ? "Stopped" : "Not installed"} /></CardHeader>
          <CardContent className="grid gap-3 text-sm"><p className="text-muted-foreground">{i.text}</p>{!k.installed && <p>{i.how}</p>}<div className="flex gap-2">{k.installed && i.open && <Button size="sm" asChild><a href={i.open(me.host)} target="_blank" rel="noreferrer">Open</a></Button>}<Button size="sm" variant="outline" asChild><a href={i.link} target="_blank" rel="noreferrer">Vendor guide</a></Button></div></CardContent></Card>) })}</div>
      {a.data?.links.length ? <div className="rounded-lg border"><Table><TableBody>{a.data.links.map((l) => <TableRow key={l.id}><TableCell className="pl-4 font-medium">{l.name}</TableCell><TableCell className="max-w-xs truncate text-muted-foreground">{l.url}</TableCell><TableCell>{l.for_customers ? "Everyone" : "Admins only"}</TableCell><TableCell className="pr-4 text-right"><Button size="icon" variant="ghost" aria-label={`Remove ${l.name}`} onClick={() => del.mutate(["DELETE", `/addons/${l.id}`])}><Trash2 /></Button></TableCell></TableRow>)}</TableBody></Table></div> : <Empty icon={Blocks} title="No links yet" text="Add your billing system, a support page or any other tool to the menu." />}
    </Page>
  )
}

export function ActivityPage() {
  const a = useGet<Activity[]>("/activity")
  return (
    <Page title="Activity" text="The last 200 changes and sign-ins.">
      {a.isPending ? <Skeleton className="h-64" /> : <div className="overflow-x-auto rounded-lg border"><Table><TableHeader><TableRow><TableHead className="pl-4">When</TableHead><TableHead>Who</TableHead><TableHead>What</TableHead><TableHead className="pr-4">From</TableHead></TableRow></TableHeader>
        <TableBody>{a.data?.map((x) => <TableRow key={x.id}><TableCell className="pl-4 whitespace-nowrap text-muted-foreground">{new Date(x.at).toLocaleString()}</TableCell><TableCell>{x.actor}</TableCell><TableCell className="max-w-md whitespace-normal">{x.action}{x.detail && `: ${x.detail}`}{x.error && <span className="block text-xs text-destructive">{x.error}</span>}</TableCell><TableCell className="pr-4 font-mono text-xs">{x.ip}</TableCell></TableRow>)}</TableBody></Table></div>}
    </Page>
  )
}

export function SecurityPage({ me }: { me: Me }) {
  const [p, setP] = useState({ current: "", password: "" })
  const [code, setCode] = useState("")
  const [off, setOff] = useState("")
  const [setup, setSetup] = useState<{ secret: string; uri: string } | null>(null)
  const pass = useChange("Password changed", () => setP({ current: "", password: "" }))
  const start = useChange<{ secret: string; uri: string }>(undefined, setSetup)
  const confirm = useChange("Two-step sign-in is on", () => { setSetup(null); setCode("") }), stop = useChange("Two-step sign-in is off", () => setOff(""))
  return (
    <Page title="Sign-in and security">
      <div className="grid items-start gap-6 lg:grid-cols-2">
        <Card><CardHeader><CardTitle>Password</CardTitle><CardDescription>Changing it signs you out on other devices.</CardDescription></CardHeader><CardContent>
          <form className="grid gap-4" onSubmit={(e) => { e.preventDefault(); pass.mutate(["POST", "/me/password", p]) }}><Field label="Current password" id="cur"><Input id="cur" type="password" autoComplete="current-password" required value={p.current} onChange={(e) => setP({ ...p, current: e.target.value })} /></Field><PasswordField label="New password" value={p.password} onChange={(password) => setP({ ...p, password })} /><div><Button type="submit" disabled={pass.isPending}>Change password</Button></div></form></CardContent></Card>
        <Card><CardHeader><CardTitle className="flex items-center gap-2"><ShieldCheck className="size-4" />Two-step sign-in</CardTitle><CardDescription>{me.user.totp_on ? "On. You need a code from your app to sign in." : "Off. Turn it on to protect this login if the password leaks."}</CardDescription></CardHeader><CardContent>
          {me.user.totp_on ? <form className="grid gap-4" onSubmit={(e) => { e.preventDefault(); stop.mutate(["POST", "/me/totp", { action: "off", password: off }]) }}><Field label="Your password" id="offpw"><Input id="offpw" type="password" required value={off} onChange={(e) => setOff(e.target.value)} /></Field><div><Button variant="outline" type="submit">Turn off</Button></div></form>
            : setup ? <form className="grid min-w-0 gap-4" onSubmit={(e) => { e.preventDefault(); confirm.mutate(["POST", "/me/totp", { action: "on", code }]) }}><p className="text-sm">In Google Authenticator, 1Password or a similar app, add an account with this key. On your phone you can <a className="underline" href={setup.uri}>open the app directly</a>.</p><CopyLine label="Key" value={setup.secret} /><Field label="6-digit code from the app" id="tcode"><Input id="tcode" inputMode="numeric" required value={code} onChange={(e) => setCode(e.target.value)} /></Field><div><Button type="submit" disabled={confirm.isPending}>Turn on</Button></div></form>
            : <Button onClick={() => start.mutate(["POST", "/me/totp", { action: "start" }])}>Set up</Button>}</CardContent></Card>
      </div>
    </Page>
  )
}
