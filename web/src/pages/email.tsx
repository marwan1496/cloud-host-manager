// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

import { AlertTriangle, Globe, Mail, MoreHorizontal, Plus, Search, Trash2 } from "lucide-react"
import { useState } from "react"
import { Link } from "react-router"
import { ConfirmDelete, CopyLine, Empty, Field, FormDialog, Page, PasswordField, Status } from "@/components/bits"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { Textarea } from "@/components/ui/textarea"
import { bytes, isStaff, may, megabytes, newPassword, useChange, useGet, when, wholeServer, type AccountDetail, type Appeal, type MailDomain, type Me } from "@/lib/api"

/* ---- one account ---- */

export function MailTab({ d, me }: { d: AccountDetail; me: Me }) {
  const [domain, setDomain] = useState("")
  const c = useChange("Email domain added")
  const used = d.mail.reduce((n, m) => n + m.mailboxes.length, 0)
  const change = may(me.user, "email", true) && !d.account.off
  return (
    <div className="grid gap-4">
      <SendingBox d={d} me={me} />
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-sm text-muted-foreground">{used} of {d.plan?.max_mailboxes} mailboxes used</p>
        <div className="flex gap-2"><Button variant="outline" asChild><a href={me.webmail} target="_blank" rel="noreferrer">Open webmail</a></Button>
          {change && <FormDialog trigger={<Button><Plus />Add domain</Button>} title="Use a domain for email" action="Add domain" busy={c.isPending} submit={(close) => c.mutate(["POST", `/accounts/${d.account.id}/mail`, { domain }], { onSuccess: close })}><Field label="Domain" id="mail-domain"><Input id="mail-domain" placeholder="example.com" autoCapitalize="none" required value={domain} onChange={(e) => setDomain(e.target.value)} /></Field></FormDialog>}</div>
      </div>
      {d.mail.length ? d.mail.map((m) => <MailCard key={m.id} m={m} me={me} off={!change} />) : <Empty icon={Globe} title="No email yet" text="Add a domain, prove that it is yours, then create mailboxes." />}
    </div>
  )
}

function SendingBox({ d, me }: { d: AccountDetail; me: Me }) {
  const s = d.sending, a = d.account, host = isStaff(me.user.role) && may(me.user, "email", true)
  const [f, setF] = useState({ what: "", fix: "" })
  const [lim, setLim] = useState({ hour: "", day: "" })
  const [why, setWhy] = useState("")
  const appeal = useChange("Your appeal was sent. You get a notice when it is answered."), set = useChange("Saved")
  if (!s) return null
  const post = (body: unknown, close?: () => void) => set.mutate(["POST", `/accounts/${a.id}/sending`, body], { onSuccess: close })
  return (
    <>
      {s.block && <Alert variant="destructive"><AlertTriangle /><AlertTitle>Email sending is off</AlertTitle><AlertDescription>
        <p className="first-letter:uppercase">{s.block}. Mailboxes still receive email.</p>
        {s.appeal?.status === "open" ? <p>{host ? "The customer sent an appeal. Answer it under Email." : `Your appeal of ${when(s.appeal.at)} is waiting for an answer.`}</p>
          : s.appeal?.status === "declined" && s.block_at && s.appeal.at > s.block_at && <p>The last appeal was declined. {s.appeal.answer}</p>}
        <div className="mt-2 flex gap-2">
          {host && <Button size="sm" variant="outline" disabled={set.isPending} onClick={() => post({ unblock: true })}>Turn sending on</Button>}
          {!host && s.appeal?.status !== "open" && may(me.user, "email", true) && <FormDialog trigger={<Button size="sm" variant="outline">Appeal</Button>} title="Ask to send email again" text="Your hosting provider reads this and answers here." action="Send appeal" busy={appeal.isPending} submit={(close) => appeal.mutate(["POST", `/accounts/${a.id}/appeal`, f], { onSuccess: close })}>
            <Field label="What happened?" id="ap-what" hint="For example a newsletter, a hacked password or a broken contact form."><Textarea id="ap-what" required minLength={10} maxLength={3000} value={f.what} onChange={(e) => setF({ ...f, what: e.target.value })} /></Field>
            <Field label="What did you change so it does not happen again?" id="ap-fix"><Textarea id="ap-fix" required minLength={10} maxLength={3000} value={f.fix} onChange={(e) => setF({ ...f, fix: e.target.value })} /></Field></FormDialog>}
        </div></AlertDescription></Alert>}
      <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border px-4 py-3 text-sm">
        <p>Sent in the last hour: <b className="font-medium tabular-nums">{s.sent_hour} of {s.hour}</b>. In the last day: <b className="font-medium tabular-nums">{s.sent_day} of {s.day}</b>.{s.own_limits && <span className="text-muted-foreground"> This account has its own limits.</span>}</p>
        {host && !a.off && <div className="flex gap-2">
          <FormDialog trigger={<Button size="sm" variant="outline" onClick={() => setLim({ hour: String(s.hour), day: String(s.day) })}>Change limits</Button>} title={`Sending limits of ${a.username}`} text="Leave both empty to use the package's limits." action="Save" busy={set.isPending} submit={(close) => post({ hour: lim.hour === "" ? null : +lim.hour, day: lim.day === "" ? null : +lim.day }, close)}>
            <div className="grid gap-4 sm:grid-cols-2"><Field label="Emails an hour" id="lim-h"><Input id="lim-h" type="number" min={0} value={lim.hour} onChange={(e) => setLim({ ...lim, hour: e.target.value })} /></Field><Field label="Emails a day" id="lim-d"><Input id="lim-d" type="number" min={0} value={lim.day} onChange={(e) => setLim({ ...lim, day: e.target.value })} /></Field></div></FormDialog>
          {!s.block && <FormDialog trigger={<Button size="sm" variant="outline">Turn sending off</Button>} title={`Stop ${a.username} from sending email`} text="The account keeps receiving email and can send you an appeal." action="Turn sending off" busy={set.isPending} submit={(close) => post({ block: why }, close)}><Field label="Reason" id="why" hint="The customer sees this."><Input id="why" required maxLength={300} value={why} onChange={(e) => setWhy(e.target.value)} /></Field></FormDialog>}
        </div>}
      </div>
    </>
  )
}

function MailCard({ m, me, off }: { m: MailDomain; me: Me; off: boolean }) {
  const blank = { local: "", password: "", quota_mb: 1024 }
  const [f, setF] = useState(blank)
  const [pw, setPw] = useState<{ id: number; name: string; password: string } | null>(null)
  const [log, setLog] = useState(false)
  const verify = useChange("Domain verified. You can create mailboxes now."), add = useChange("Mailbox created"), change = useChange("Password changed"), del = useChange("Deleted"), block = useChange("Saved")
  return (
    <Card>
      <CardHeader className="flex flex-row items-start justify-between gap-3">
        <div className="min-w-0"><CardTitle className="truncate">{m.domain}</CardTitle><CardDescription className="mt-1">{m.verified ? "Ready to send and receive." : "Waiting for proof that this domain is yours."}</CardDescription></div>
        <div className="flex gap-1">
          {m.verified && <Button size="sm" variant="ghost" onClick={() => setLog(true)}>Deliveries</Button>}
          {!off && m.verified && <FormDialog trigger={<Button size="sm"><Plus />Mailbox</Button>} title={`New mailbox at ${m.domain}`} action="Create mailbox" busy={add.isPending} submit={(close) => add.mutate(["POST", `/mail/${m.id}/mailboxes`, f], { onSuccess: () => { setF(blank); close() } })}>
            <Field label="Address" id="local"><div className="flex items-center gap-2"><Input id="local" autoCapitalize="none" required value={f.local} onChange={(e) => setF({ ...f, local: e.target.value })} /><span className="text-sm text-muted-foreground">@{m.domain}</span></div></Field>
            <PasswordField value={f.password} onChange={(password) => setF({ ...f, password })} />
            <Field label="Size in MB" id="quota"><Input id="quota" type="number" min={10} max={102400} required value={f.quota_mb} onChange={(e) => setF({ ...f, quota_mb: +e.target.value })} /></Field>
          </FormDialog>}
          {!off && <ConfirmDelete what="email domain" name={m.domain} text="Its mailboxes are deleted. The server keeps their messages for 30 days, but the panel cannot show them again." busy={del.isPending} run={() => del.mutate(["DELETE", `/mail/${m.id}?confirm=${m.domain}`])} trigger={<Button size="icon" variant="ghost" className="size-8" aria-label={`Remove ${m.domain}`}><Trash2 /></Button>} />}
        </div>
      </CardHeader>
      <CardContent className="grid min-w-0 gap-4">
        {!m.verified && (
          <div className="grid min-w-0 gap-3 rounded-lg bg-muted/60 p-4">
            <p className="text-sm">If the domain uses this panel's name servers, the record below is already there: press Check now. Otherwise add this TXT record where the domain's DNS is managed.</p>
            <CopyLine label="TXT record" value={m.token} />
            <div className="flex gap-2"><Button size="sm" disabled={verify.isPending || off} onClick={() => verify.mutate(["POST", `/mail/${m.id}/verify`, {}])}>{verify.isPending ? "Checking…" : "Check now"}</Button>
              {wholeServer(me.user.role) && <Button size="sm" variant="outline" disabled={verify.isPending || off} onClick={() => verify.mutate(["POST", `/mail/${m.id}/verify`, { force: true }])}>Approve without check</Button>}</div>
          </div>
        )}
        {m.mailboxes.length > 0 && <Table><TableBody>{m.mailboxes.map((b) => (
          <TableRow key={b.id}><TableCell className="font-medium">{b.local}@{m.domain}{b.blocked && <span className="block text-xs font-normal text-destructive">Cannot send</span>}</TableCell><TableCell className="text-muted-foreground tabular-nums">{megabytes(b.quota_mb)}</TableCell><TableCell className="text-right">
            {!off && <DropdownMenu><DropdownMenuTrigger asChild><Button size="icon" variant="ghost" className="size-8" aria-label={`Actions for ${b.local}`}><MoreHorizontal /></Button></DropdownMenuTrigger><DropdownMenuContent align="end">
              <DropdownMenuItem onSelect={() => setPw({ id: b.id, name: `${b.local}@${m.domain}`, password: newPassword() })}>Change password</DropdownMenuItem>
              {isStaff(me.user.role) && <DropdownMenuItem onSelect={() => block.mutate(["POST", `/mailboxes/${b.id}/blocked`, { blocked: !b.blocked }])}>{b.blocked ? "Let it send again" : "Stop it from sending"}</DropdownMenuItem>}
              <DropdownMenuItem variant="destructive" onSelect={() => { if (window.confirm(`Delete ${b.local}@${m.domain}? It stops receiving email. The server keeps its messages for 30 days, but the panel cannot show them again.`)) del.mutate(["DELETE", `/mailboxes/${b.id}`]) }}>Delete</DropdownMenuItem>
            </DropdownMenuContent></DropdownMenu>}</TableCell></TableRow>))}</TableBody></Table>}
        {m.verified && <details className="group text-sm"><summary className="cursor-pointer text-muted-foreground hover:text-foreground">Settings for mail apps and outside DNS</summary><div className="mt-3 grid min-w-0 gap-2">
          <CopyLine label="Incoming" value={`${me.host}, IMAP, port 993, SSL/TLS`} /><CopyLine label="Outgoing" value={`${me.host}, SMTP, port 587, STARTTLS`} /><CopyLine label="MX" value={`10 ${me.host}`} /><CopyLine label="SPF (TXT)" value={`v=spf1 mx a:${me.host} ~all`} /><CopyLine label="DKIM name" value={`dkim._domainkey.${m.domain}`} /><CopyLine label="DKIM (TXT)" value={m.dkim} />
        </div></details>}
      </CardContent>
      <FormDialog open={!!pw} setOpen={() => setPw(null)} title={`New password for ${pw?.name ?? ""}`} action="Change password" busy={change.isPending} submit={(close) => change.mutate(["POST", `/mailboxes/${pw!.id}/password`, { password: pw!.password }], { onSuccess: close })}><PasswordField value={pw?.password ?? ""} onChange={(password) => pw && setPw({ ...pw, password })} /></FormDialog>
      <Dialog open={log} onOpenChange={setLog}><DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-3xl"><DialogHeader><DialogTitle>Deliveries of {m.domain}</DialogTitle><DialogDescription>The last two days, newest first.</DialogDescription></DialogHeader>{log && <Deliveries path={`/mail/${m.id}/log`} />}</DialogContent></Dialog>
    </Card>
  )
}

type Delivery = { at: string; to: string; from: string; status: string; reason: string }
const outcome: Record<string, [string, string]> = { sent: ["Delivered", "text-good"], deferred: ["Waiting", "text-warn"], bounced: ["Returned", "text-destructive"], refused: ["Refused", "text-destructive"] }

function Deliveries({ path }: { path: string }) {
  const q = useGet<Delivery[]>(path)
  if (q.error) return <p className="text-sm text-destructive first-letter:uppercase">{q.error.message}</p>
  if (!q.data) return <Skeleton className="h-40" />
  if (!q.data.length) return <Empty icon={Mail} title="No deliveries" text="Nothing was sent or received in the last two days." />
  return <ul className="divide-y rounded-lg border text-sm">{q.data.map((x, i) => { const [t, c] = outcome[x.status] ?? [x.status, ""]; return <li key={i} className="grid gap-0.5 px-4 py-2.5"><p className="flex flex-wrap justify-between gap-x-3"><span className="min-w-0 break-all">{x.from || "The mail server"} to {x.to}</span><span className={c}>{t}</span></p><p className="text-xs break-words text-muted-foreground">{when(x.at)}{x.status !== "sent" && `. ${x.reason}`}</p></li> })}</ul>
}

/* ---- the whole server ---- */

type Box = { id: number; address: string; user_id: number; username: string; quota_mb: number; blocked: boolean; off: boolean; sent_hour: number; sent_day: number }
type AllEmail = { mailboxes: Box[]; appeals: Appeal[]; blocked: { id: number; username: string; reason: string; at: string }[] }
type Queue = { messages: { id: string; queue: string; at: number; bytes: number; sender: string; recipients: string[] | null; reason: string }[]; total: number }

export function EmailPage({ me }: { me: Me }) {
  const q = useGet<AllEmail>("/email", { refetchInterval: 30_000 })
  const [find, setFind] = useState("")
  const block = useChange("Saved")
  const owner = me.user.role === "admin", change = may(me.user, "email", true)
  const d = q.data, open = d?.appeals.filter((a) => a.status === "open") ?? []
  const rows = (d?.mailboxes ?? []).filter((b) => `${b.address} ${b.username}`.includes(find.toLowerCase().trim()))
  return (
    <Page title="Email" text="Every mailbox, who sends how much, and appeals of accounts that may not send.">
      {q.error ? <p className="text-destructive">{q.error.message}</p> : !d ? <Skeleton className="h-64" /> : (
        <Tabs defaultValue={open.length ? "appeals" : "mailboxes"} className="gap-5">
          <div className="overflow-x-auto overflow-y-hidden"><TabsList><TabsTrigger value="mailboxes">Mailboxes</TabsTrigger><TabsTrigger value="appeals">Restricted{open.length > 0 && ` (${open.length})`}</TabsTrigger>{owner && <><TabsTrigger value="queue">Waiting email</TabsTrigger><TabsTrigger value="log">Deliveries</TabsTrigger></>}</TabsList></div>
          <TabsContent value="mailboxes" className="grid gap-4">
            <div className="relative max-w-sm"><Search className="absolute top-2.5 left-3 size-4 text-muted-foreground" aria-hidden /><Input className="pl-9" placeholder="Search by address or account" aria-label="Search" value={find} onChange={(e) => setFind(e.target.value)} /></div>
            {rows.length ? <div className="overflow-x-auto rounded-lg border"><Table><TableHeader><TableRow><TableHead className="pl-4">Mailbox</TableHead><TableHead>Account</TableHead><TableHead className="text-right">Size</TableHead><TableHead className="text-right">Sent, last hour</TableHead><TableHead className="text-right">Last day</TableHead><TableHead>Sending</TableHead><TableHead /></TableRow></TableHeader>
              <TableBody>{rows.map((b) => <TableRow key={b.id}><TableCell className="pl-4 font-medium">{b.address}</TableCell><TableCell><Link className="hover:underline" to={`/accounts/${b.user_id}/email`}>{b.username}</Link></TableCell><TableCell className="text-right tabular-nums">{megabytes(b.quota_mb)}</TableCell><TableCell className="text-right tabular-nums">{b.sent_hour}</TableCell><TableCell className="text-right tabular-nums">{b.sent_day}</TableCell><TableCell><Status off={b.off || b.blocked} on="On" text="Off" /></TableCell><TableCell className="pr-4 text-right">{change && !b.off && <Button size="sm" variant="ghost" disabled={block.isPending} onClick={() => block.mutate(["POST", `/mailboxes/${b.id}/blocked`, { blocked: !b.blocked }])}>{b.blocked ? "Let it send" : "Stop sending"}</Button>}</TableCell></TableRow>)}</TableBody></Table></div>
              : <Empty icon={Mail} title={find ? "No match" : "No mailboxes yet"} text="Mailboxes appear here when an account creates them." />}
          </TabsContent>
          <TabsContent value="appeals" className="grid gap-4">
            {d.appeals.filter((a) => a.status === "open").map((a) => <AppealCard key={a.id} a={a} change={change} />)}
            {d.blocked.length ? <Card><CardHeader><CardTitle>Accounts that may not send</CardTitle></CardHeader><CardContent><Table><TableBody>{d.blocked.map((b) => <TableRow key={b.id}><TableCell><Link className="font-medium hover:underline" to={`/accounts/${b.id}/email`}>{b.username}</Link></TableCell><TableCell className="max-w-md whitespace-normal first-letter:uppercase">{b.reason}</TableCell><TableCell className="text-right whitespace-nowrap text-muted-foreground">{when(b.at)}</TableCell></TableRow>)}</TableBody></Table></CardContent></Card>
              : <Empty icon={Mail} title="No one is restricted" text="An account that tries to send far more than its limit is stopped by itself, and you get a notice." />}
            {d.appeals.some((a) => a.status !== "open") && <Card><CardHeader><CardTitle>Answered appeals</CardTitle></CardHeader><CardContent><Table><TableBody>{d.appeals.filter((a) => a.status !== "open").map((a) => <TableRow key={a.id}><TableCell className="font-medium">{a.username}</TableCell><TableCell>{a.status === "approved" ? "Approved" : "Declined"}</TableCell><TableCell className="max-w-md whitespace-normal text-muted-foreground">{a.answer}</TableCell><TableCell className="text-right whitespace-nowrap text-muted-foreground">{a.answered_at && when(a.answered_at)}</TableCell></TableRow>)}</TableBody></Table></CardContent></Card>}
          </TabsContent>
          {owner && <TabsContent value="queue"><QueueList /></TabsContent>}
          {owner && <TabsContent value="log"><LogSearch /></TabsContent>}
        </Tabs>
      )}
    </Page>
  )
}

function AppealCard({ a, change }: { a: Appeal; change: boolean }) {
  const [answer, setAnswer] = useState("")
  const c = useChange("Answered")
  const go = (approve: boolean) => c.mutate(["POST", `/appeals/${a.id}`, { approve, answer }])
  return (
    <Card><CardHeader><CardTitle>Appeal of {a.username} <Badge variant="secondary" className="ml-1">Waiting</Badge></CardTitle><CardDescription className="first-letter:uppercase">{a.reason}. Sent {when(a.at)}.</CardDescription></CardHeader>
      <CardContent className="grid gap-4 text-sm"><div><p className="font-medium">What happened</p><p className="whitespace-pre-wrap">{a.what}</p></div><div><p className="font-medium">What they changed</p><p className="whitespace-pre-wrap">{a.fix}</p></div>
        {change && <><Field label="Your answer (optional)" id={`ans-${a.id}`}><Textarea id={`ans-${a.id}`} maxLength={3000} value={answer} onChange={(e) => setAnswer(e.target.value)} /></Field><div className="flex gap-2"><Button disabled={c.isPending} onClick={() => go(true)}>Approve and turn sending on</Button><Button variant="outline" disabled={c.isPending} onClick={() => go(false)}>Decline</Button></div></>}</CardContent></Card>
  )
}

function QueueList() {
  const q = useGet<Queue>("/email/queue", { refetchInterval: 15_000 })
  const c = useChange("Done")
  if (!q.data) return <Skeleton className="h-40" />
  if (!q.data.total) return <Empty icon={Mail} title="No email is waiting" text="Email that another server does not take yet waits here and is tried again for up to five days." />
  return (
    <div className="grid gap-4"><div className="flex flex-wrap items-center justify-between gap-3"><p className="text-sm text-muted-foreground">{q.data.total} waiting{q.data.total > q.data.messages.length && `, the first ${q.data.messages.length} are shown`}</p><Button size="sm" variant="outline" disabled={c.isPending} onClick={() => c.mutate(["POST", "/email/queue", { retry: true }])}>Try all again now</Button></div>
      <ul className="divide-y rounded-lg border text-sm">{q.data.messages.map((m) => <li key={m.id} className="flex flex-wrap items-start justify-between gap-3 px-4 py-3"><div className="min-w-0 flex-1"><p className="break-all">{m.sender || "The mail server"} to {m.recipients?.join(", ")}</p><p className="text-xs break-words text-muted-foreground">{when(new Date(m.at * 1000).toISOString())}, {bytes(m.bytes)}. {m.reason}</p></div>
        <div className="flex gap-1"><Button size="sm" variant="ghost" disabled={c.isPending} onClick={() => { if (window.confirm("Delete this email?")) c.mutate(["POST", "/email/queue", { id: m.id }]) }}>Delete</Button>{m.sender && <Button size="sm" variant="ghost" disabled={c.isPending} onClick={() => { if (window.confirm(`Delete every waiting email from ${m.sender}?`)) c.mutate(["POST", "/email/queue", { sender: m.sender }]) }}>Delete all from sender</Button>}</div></li>)}</ul></div>
  )
}

function LogSearch() {
  const [v, setV] = useState("")
  const [find, setFind] = useState("")
  return <div className="grid gap-4"><form className="flex max-w-md gap-2" onSubmit={(e) => { e.preventDefault(); setFind(v.trim()) }}><Input aria-label="Address or domain" placeholder="Address or domain" value={v} onChange={(e) => setV(e.target.value)} /><Button type="submit" variant="outline">Search</Button></form><Deliveries path={`/email/log?q=${encodeURIComponent(find)}`} /></div>
}
