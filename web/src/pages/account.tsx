// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

import { Globe, Plus, Trash2 } from "lucide-react"
import { useState, type ReactNode } from "react"
import { Link, useNavigate, useParams } from "react-router"
import { ConfirmDelete, Empty, Field, FormDialog, Page, PasswordField, Status } from "@/components/bits"
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "@/components/ui/alert-dialog"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Progress } from "@/components/ui/progress"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { AccountForm, accountBody, accountForm } from "@/pages/admin"
import { Backups } from "@/pages/backups"
import { Databases } from "@/pages/databases"
import { MailTab } from "@/pages/email"
import { Renewal } from "@/pages/home"
import { ImportButton } from "@/components/import"
import { Workers } from "@/components/workers"
import { Jobs, NewSite, SiteCard } from "@/pages/site"
import { MembersCard } from "@/pages/team"
import { bytes, diskSpeed, isStaff, may, megabytes, money, roleName, useChange, useGet, wholeServer, type Account, type AccountDetail, type DnsRecord, type Me, type Zone } from "@/lib/api"

export function AccountPage({ me }: { me: Me }) {
  const { id, tab } = useParams()
  const nav = useNavigate()
  const q = useGet<AccountDetail>(`/accounts/${Number(id)}`)
  if (q.isPending) return <Page title="Account"><Skeleton className="h-64" /></Page>
  if (!q.data) return <Page title="Account not found" text="It may have been deleted, or it belongs to someone else."><div><Button asChild><Link to="/">Back</Link></Button></div></Page>
  const d = q.data, a = d.account
  const provider = isStaff(me.user.role) && a.id !== me.user.id && may(me.user, "accounts", true)
  if (a.role !== "customer") return <LoginOnly a={a} provider={provider} me={me} />
  const see = (m: string) => may(me.user, m)
  const team = me.user.role !== "member" && see("accounts")
  const tabs = ([
    ["websites", "Websites", see("websites") || see("files") || see("statistics"), <Sites d={d} me={me} />],
    ["email", "Email", see("email") && (!!d.plan?.max_mailboxes || d.mail.length > 0), <MailTab d={d} me={me} />],
    ["databases", "Databases", see("databases"), <Databases d={d} me={me} />],
    ["dns", "DNS", see("dns"), <Dns d={d} me={me} />],
    ["jobs", "Jobs and workers", see("jobs"), <div className="grid gap-10"><Jobs d={d} me={me} /><Workers d={d} me={me} /></div>],
    ["backups", "Backups", see("backups"), <Backups d={d} me={me} />],
    ["team", "Team", team, <MembersCard id={a.id} />],
    ["settings", "Settings", provider, <Settings a={a} />],
  ] as [string, string, boolean, ReactNode][]).filter(([, , on]) => on)
  const now = tabs.some(([k]) => k === tab) ? tab! : (tabs[0]?.[0] ?? "")
  return (
    <Page
      title={<span className="flex flex-wrap items-center gap-3">{a.name || a.username}<Status off={a.off} /></span>}
      text={<>{a.username} on {d.plan?.name}{a.parent_name && isStaff(me.user.role) && <>, under {a.parent_name}</>}. Renewal: <Renewal on={a.renews_on} /></>}
      actions={provider && <StatusButton a={a} />}
    >
      {a.off && <Alert variant="destructive"><AlertTitle>This account is deactivated</AlertTitle><AlertDescription>Its websites are offline and its mailboxes cannot sign in or send. Files, databases and incoming email are kept.</AlertDescription></Alert>}
      {a.disk_full && !a.off && <Alert variant="destructive"><AlertTitle>The storage is full</AlertTitle><AlertDescription>Websites stay online, but new files and new database rows are refused. Delete files or data you do not need, or move to a bigger package.</AlertDescription></Alert>}
      <Storage d={d} />
      <Tabs value={now} onValueChange={(t) => nav(`/accounts/${a.id}/${t}`, { replace: true })} className="gap-5">
        <div className="overflow-x-auto overflow-y-hidden"><TabsList>{tabs.map(([k, name]) => <TabsTrigger key={k} value={k}>{name}</TabsTrigger>)}</TabsList></div>
        {tabs.map(([k, , , body]) => <TabsContent key={k} value={k}>{body}</TabsContent>)}
      </Tabs>
    </Page>
  )
}

function LoginOnly({ a, provider, me }: { a: Account; provider: boolean; me: Me }) {
  const all = useGet<Account[]>("/accounts")
  const kids = (all.data ?? []).filter((x) => x.parent_id === a.id)
  return (
    <Page title={<span className="flex flex-wrap items-center gap-3">{a.name || a.username}<Status off={a.off} /></span>} text={`${roleName[a.role]} login: ${a.username}, ${a.email}`} actions={provider && <StatusButton a={a} />}>
      <Card>
        <CardHeader><CardTitle>Accounts under this login</CardTitle><CardDescription>{a.role === "client" ? "This client sees and manages all of these from one dashboard." : "This reseller manages these accounts and their plans."}</CardDescription></CardHeader>
        <CardContent>
          {kids.length ? <Table><TableBody>{kids.map((k) => <TableRow key={k.id}><TableCell><Link className="font-medium hover:underline" to={`/accounts/${k.id}`}>{k.username}</Link></TableCell><TableCell>{k.plan_name || roleName[k.role]}</TableCell><TableCell>{k.sites} {k.sites === 1 ? "website" : "websites"}</TableCell><TableCell><Status off={k.off} /></TableCell></TableRow>)}</TableBody></Table>
            : <p className="text-sm text-muted-foreground">None yet. Open a hosting account, then Settings, and choose {a.username} under “Belongs to”{!wholeServer(me.user.role) && " to add it here"}.</p>}
        </CardContent>
      </Card>
      {a.role === "client" && may(me.user, "accounts") && me.user.role !== "member" && <Card><CardHeader><CardTitle>Team</CardTitle></CardHeader><CardContent><MembersCard id={a.id} /></CardContent></Card>}
      {provider && <Settings a={a} />}
    </Page>
  )
}

function StatusButton({ a }: { a: Account }) {
  const c = useChange(a.status === "active" ? `${a.username} is deactivated` : `${a.username} is active`)
  const go = (active: boolean) => c.mutate(["POST", `/accounts/${a.id}/status`, { active }])
  if (a.status !== "active") return <Button onClick={() => go(true)} disabled={c.isPending}>{c.isPending ? "Activating…" : "Activate"}</Button>
  return (
    <AlertDialog>
      <AlertDialogTrigger asChild><Button variant="outline" disabled={c.isPending}>{c.isPending ? "Deactivating…" : "Deactivate"}</Button></AlertDialogTrigger>
      <AlertDialogContent>
        <AlertDialogHeader><AlertDialogTitle>Deactivate {a.username}?</AlertDialogTitle><AlertDialogDescription>The websites go offline, and the customer cannot sign in or send email. Nothing is deleted, and you can activate it again at any time.</AlertDialogDescription></AlertDialogHeader>
        <AlertDialogFooter><AlertDialogCancel>Cancel</AlertDialogCancel><AlertDialogAction onClick={() => go(false)}>Deactivate</AlertDialogAction></AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

/* ---- websites ---- */

function Sites({ d, me }: { d: AccountDetail; me: Me }) {
  const max = d.plan?.max_sites ?? 0
  return (
    <div className="grid gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3"><p className="text-sm text-muted-foreground">{d.sites.length} of {max} websites used</p>{!d.account.off && may(me.user, "websites", true) && <div className="flex flex-wrap gap-2">{(me.user.role === "reseller" || (isStaff(me.user.role) && may(me.user, "accounts", true))) && <ImportButton d={d} />}<NewSite id={d.account.id} me={me} /></div>}</div>
      {d.sites.length ? <div className="grid gap-4 lg:grid-cols-2">{d.sites.map((s) => <SiteCard key={s.id} s={s} d={d} me={me} />)}</div>
        : <Empty icon={Globe} title="No websites yet" text="Add WordPress, Laravel, PHP, Node.js, Python or a static website." />}
    </div>
  )
}

/** How much of the package's storage is used. Without a limit it is only a number. */
function Storage({ d }: { d: AccountDetail }) {
  const a = d.account, p = d.plan
  if (!p) return null
  const part = [megabytes(p.mem_mb) + " memory", `${p.cpu_pct / 100} processor ${p.cpu_pct === 100 ? "core" : "cores"}`, ...(p.speed?.read_mb ? [`disk ${diskSpeed(p.speed)}`] : [])]
  const items = [["Websites and databases", a.disk_used, p.disk_mb], ...(p.max_mailboxes ? [["Email storage", a.mail_used, p.mail_mb]] : [])] as [string, number, number][]
  return (<div className="grid gap-3">
    <div className="grid gap-4 sm:grid-cols-2">{items.map(([label, used, mb]) => { const part = mb ? (used / (mb * 1048576)) * 100 : 0; return (
      <div key={label} className="grid gap-2 text-sm"><div className="flex justify-between gap-3"><span>{label}</span><span className={part >= 100 ? "text-destructive" : part >= 80 ? "text-warn" : "text-muted-foreground"}>{bytes(used)}{mb ? ` of ${megabytes(mb)}` : " used, no limit"}</span></div>{!!mb && <Progress value={Math.min(100, part)} aria-label={label} />}</div>) })}</div>
    <p className="text-xs text-muted-foreground">{a.db_used > 0 && `${bytes(a.db_used)} of it in databases. `}All websites of this account share {part.join(", ")}.</p>
  </div>)
}

/* ---- DNS ---- */

const types = ["A", "AAAA", "CNAME", "MX", "TXT", "SRV", "CAA", "NS"]
const example: Record<string, string> = { A: "203.0.113.10", AAAA: "2001:db8::10", CNAME: "example.com", MX: "mail.example.com", TXT: "v=spf1 mx ~all", SRV: "5 443 host.example.com", CAA: '0 issue "letsencrypt.org"', NS: "ns1.example.com" }

function Dns({ d, me }: { d: AccountDetail; me: Me }) {
  const [domain, setDomain] = useState("")
  const add = useChange("DNS zone added")
  const off = d.account.off || !may(me.user, "dns", true)
  return (
    <div className="grid gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="max-w-2xl text-sm text-muted-foreground">These records work when the domain uses the name servers {me.nameservers.join(" and ")}. Set them where the domain was bought.</p>
        {!off && <FormDialog trigger={<Button><Plus />Add zone</Button>} title="Add a DNS zone" action="Add zone" busy={add.isPending} submit={(close) => add.mutate(["POST", `/accounts/${d.account.id}/zones`, { domain }], { onSuccess: close })}><Field label="Domain" id="zone"><Input id="zone" placeholder="example.com" autoCapitalize="none" required value={domain} onChange={(e) => setDomain(e.target.value)} /></Field></FormDialog>}
      </div>
      {d.zones.length ? d.zones.map((z) => <ZoneCard key={z.id} z={z} off={off} />) : <Empty icon={Globe} title="No DNS zones yet" text="A zone is made for you when you add a website." />}
    </div>
  )
}

function ZoneCard({ z, off }: { z: Zone; off: boolean }) {
  const blank: DnsRecord = { id: 0, name: "@", type: "A", value: "", priority: 10, ttl: 3600 }
  const [f, setF] = useState<DnsRecord | null>(null)
  const save = useChange("Record saved"), del = useChange("Deleted")
  const pri = f?.type === "MX" || f?.type === "SRV"
  return (
    <Card className="min-w-0">
      <CardHeader className="flex flex-row items-center justify-between gap-3"><CardTitle className="truncate">{z.domain}</CardTitle>
        {!off && <div className="flex gap-1"><Button size="sm" onClick={() => setF(blank)}><Plus />Record</Button><ConfirmDelete what="DNS zone" name={z.domain} text="The domain stops working if it uses these name servers." busy={del.isPending} run={() => del.mutate(["DELETE", `/zones/${z.id}?confirm=${z.domain}`])} trigger={<Button size="icon" variant="ghost" className="size-8" aria-label={`Delete the zone ${z.domain}`}><Trash2 /></Button>} /></div>}</CardHeader>
      <CardContent className="overflow-x-auto">
        <Table><TableHeader><TableRow><TableHead>Name</TableHead><TableHead>Type</TableHead><TableHead>Value</TableHead><TableHead>TTL</TableHead><TableHead /></TableRow></TableHeader>
          <TableBody>{z.records.map((r) => (
            <TableRow key={r.id}><TableCell className="font-mono">{r.name}</TableCell><TableCell><Badge variant="secondary">{r.type}</Badge></TableCell><TableCell className="max-w-md truncate font-mono text-xs" title={r.value}>{(r.type === "MX" || r.type === "SRV") && `${r.priority} `}{r.value}</TableCell><TableCell className="tabular-nums">{r.ttl}</TableCell>
              <TableCell className="text-right whitespace-nowrap">{!off && <><Button size="sm" variant="ghost" onClick={() => setF(r)}>Edit</Button><Button size="icon" variant="ghost" className="size-8" aria-label={`Delete ${r.type} ${r.name}`} disabled={del.isPending} onClick={() => { if (window.confirm(`Delete the ${r.type} record "${r.name}"?`)) del.mutate(["DELETE", `/zones/${z.id}/records/${r.id}`]) }}><Trash2 /></Button></>}</TableCell></TableRow>))}</TableBody></Table>
      </CardContent>
      <FormDialog open={!!f} setOpen={() => setF(null)} title={f?.id ? "Edit record" : `New record in ${z.domain}`} action="Save record" busy={save.isPending} submit={(close) => save.mutate(["POST", `/zones/${z.id}/records`, { ...f, priority: pri ? f!.priority : 0 }], { onSuccess: close })}>
        {f && <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Type"><Select value={f.type} onValueChange={(type) => setF({ ...f, type })}><SelectTrigger className="w-full" aria-label="Type"><SelectValue /></SelectTrigger><SelectContent>{types.map((t) => <SelectItem key={t} value={t}>{t}</SelectItem>)}</SelectContent></Select></Field>
          <Field label="Name" id="rec-name" hint="@ is the domain itself."><Input id="rec-name" className="font-mono" autoCapitalize="none" required value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} /></Field>
          <div className="sm:col-span-2"><Field label="Value" id="rec-value" hint={f.type === "SRV" ? "Weight, port and host." : undefined}><Input id="rec-value" className="font-mono" placeholder={example[f.type]} required value={f.value} onChange={(e) => setF({ ...f, value: e.target.value })} /></Field></div>
          <Field label="TTL in seconds" id="rec-ttl"><Input id="rec-ttl" type="number" min={60} max={604800} required value={f.ttl} onChange={(e) => setF({ ...f, ttl: +e.target.value })} /></Field>
          {pri && <Field label="Priority" id="rec-pri"><Input id="rec-pri" type="number" min={0} max={65535} required value={f.priority} onChange={(e) => setF({ ...f, priority: +e.target.value })} /></Field>}
        </div>}
      </FormDialog>
    </Card>
  )
}

/* ---- provider settings ---- */

const Section = ({ title, text, children }: { title: string; text: string; children: ReactNode }) => (
  <Card><CardHeader><CardTitle>{title}</CardTitle><CardDescription>{text}</CardDescription></CardHeader><CardContent>{children}</CardContent></Card>
)

function Settings({ a }: { a: Account }) {
  const nav = useNavigate()
  const [f, setF] = useState(() => accountForm(a))
  const [pw, setPw] = useState("")
  const save = useChange("Saved"), renew = useChange("Renewed"), pass = useChange("The new password works now"), del = useChange("Account deleted", () => nav("/accounts"))
  return (
    <div className="grid items-start gap-6 lg:grid-cols-2">
      <Section title="Account and renewal" text="You get a notification 30, 14, 7, 3 and 1 days before the renewal date, on the day, and when it is late.">
        <form className="grid gap-5" onSubmit={(e) => { e.preventDefault(); save.mutate(["PATCH", `/accounts/${a.id}`, accountBody(f, a.role)]) }}>
          <AccountForm f={f} setF={setF} role={a.role} self={a.id} />
          <div className="flex flex-wrap gap-2"><Button type="submit" disabled={save.isPending}>Save</Button>
            {a.renews_on && <Button type="button" variant="outline" disabled={renew.isPending} onClick={() => renew.mutate(["POST", `/accounts/${a.id}/renew`], { onSuccess: (r) => setF({ ...f, renews_on: (r as { renews_on: string }).renews_on }) })}>Mark as renewed for {a.period_months} months{a.price_cents ? ` (${money(a.price_cents, a.currency)})` : ""}</Button>}</div>
        </form>
      </Section>
      <div className="grid gap-6">
        <Section title="Sign-in" text={`The customer signs in as ${a.username}. A new password signs them out everywhere.`}>
          <form className="grid gap-4" onSubmit={(e) => { e.preventDefault(); pass.mutate(["POST", `/accounts/${a.id}/password`, { password: pw, reset_totp: true }]) }}><PasswordField label="New password" value={pw} onChange={setPw} /><div><Button type="submit" variant="outline" disabled={pass.isPending || pw.length < 12}>Set password{a.totp_on && " and turn off two-step sign-in"}</Button></div></form>
        </Section>
        <Section title="Delete account" text="To stop an account but keep its data, deactivate it instead.">
          <ConfirmDelete what="account" name={a.username} text="All of its websites, databases, mailboxes and DNS zones are deleted." busy={del.isPending} run={() => del.mutate(["DELETE", `/accounts/${a.id}?confirm=${a.username}`])} trigger={<Button variant="destructive">Delete {a.username}</Button>} />
        </Section>
      </div>
    </div>
  )
}
