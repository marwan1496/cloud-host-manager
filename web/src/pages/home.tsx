// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

import { CalendarClock, ChevronRight, ExternalLink, Globe, Mail, Search } from "lucide-react"
import { useState } from "react"
import { Link } from "react-router"
import { Empty, Field, FormDialog, Page, Status } from "@/components/bits"
import { EditorButton, TerminalButton } from "@/components/tools"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Progress } from "@/components/ui/progress"
import { Skeleton } from "@/components/ui/skeleton"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { cn } from "@/lib/utils"
import { bytes, date, daysLeft, isStaff, kindName, may, money, useChange, useGet, wholeServer, type Account, type DomainRow, type Me, type Overview } from "@/lib/api"

export function Renewal({ on }: { on: string | null }) {
  if (!on) return <span className="text-muted-foreground">Not set</span>
  const d = daysLeft(on)
  return (
    <span className="whitespace-nowrap">{date(on)}
      {d <= 30 && <span className={cn("ml-2 text-xs", d < 0 ? "text-destructive" : "text-warn")}>{d < 0 ? `${-d} days late` : d === 0 ? "today" : `in ${d} days`}</span>}
    </span>
  )
}

const Tile = ({ label, value, to }: { label: string; value: number; to?: string }) => {
  const body = <><p className="text-sm text-muted-foreground">{label}</p><p className="mt-1 text-2xl font-semibold tabular-nums">{value}</p></>
  return to ? <Link to={to} className="bg-card p-4 transition-colors hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none focus-visible:ring-inset">{body}</Link> : <div className="bg-card p-4">{body}</div>
}

const Meter = ({ label, value, text }: { label: string; value: number; text: string }) => (
  <div className="grid gap-2"><div className="flex justify-between text-sm"><span>{label}</span><span className="text-muted-foreground tabular-nums">{text}</span></div><Progress value={Math.min(100, value)} aria-label={label} /></div>
)

export function HomePage({ me }: { me: Me }) {
  const o = useGet<Overview>("/overview", { refetchInterval: 15_000 })
  const accounts = useGet<Account[]>("/accounts")
  const due = (accounts.data ?? []).filter((a) => a.renews_on && daysLeft(a.renews_on) <= 30).sort((a, b) => a.renews_on!.localeCompare(b.renews_on!))
  const c = o.data?.counts, s = o.data?.server
  if (o.error) return <Page title="Overview"><p className="text-destructive">{o.error.message}</p></Page>
  if (!c) return <Page title="Overview"><Skeleton className="h-24" /><Skeleton className="h-64" /></Page>
  return (
    <Page title="Overview" text={wholeServer(me.user.role) ? "Every account on this server." : "Your customers' accounts."}>
      <div className="grid grid-cols-2 gap-px overflow-hidden rounded-lg border bg-border md:grid-cols-3 lg:grid-cols-6">
        <Tile label="Accounts" value={c.accounts} to="/accounts" /><Tile label="Websites" value={c.sites} to="/domains" /><Tile label="Mailboxes" value={c.mailboxes} />
        <Tile label="Databases" value={c.databases} /><Tile label="Due in 30 days" value={c.due} to="/accounts" /><Tile label="Deactivated" value={c.off} to="/accounts" />
      </div>
      <div className={cn("grid items-start gap-6", s && "lg:grid-cols-[3fr_2fr]")}>
        <Card>
          <CardHeader><CardTitle>Coming up for renewal</CardTitle></CardHeader>
          <CardContent>
            {due.length ? (
              <Table>
                <TableHeader><TableRow><TableHead>Account</TableHead><TableHead>Renews</TableHead><TableHead className="text-right">Price</TableHead></TableRow></TableHeader>
                <TableBody>{due.map((a) => (
                  <TableRow key={a.id}><TableCell><Link className="font-medium hover:underline" to={`/accounts/${a.id}/settings`}>{a.username}</Link></TableCell><TableCell><Renewal on={a.renews_on} /></TableCell><TableCell className="text-right tabular-nums">{a.price_cents ? money(a.price_cents, a.currency) : ""}</TableCell></TableRow>
                ))}</TableBody>
              </Table>
            ) : <Empty icon={CalendarClock} title="Nothing due" text="Accounts that renew in the next 30 days appear here." />}
          </CardContent>
        </Card>
        {s && (
          <Card>
            <CardHeader><CardTitle>Server</CardTitle></CardHeader>
            <CardContent className="grid gap-5">
              <Meter label="Processor load" value={(s.load / s.cpus) * 100} text={`${s.load.toFixed(2)} on ${s.cpus} cores`} />
              <Meter label="Memory" value={(s.mem_used / s.mem_total) * 100} text={`${bytes(s.mem_used)} of ${bytes(s.mem_total)}`} />
              <Meter label="Disk" value={(s.disk_used / s.disk_total) * 100} text={`${bytes(s.disk_used)} of ${bytes(s.disk_total)}`} />
              <ul className="grid grid-cols-1 gap-x-4 gap-y-2 border-t pt-4 text-sm sm:grid-cols-2">
                {s.services.map((x) => <li key={x.name} className="flex items-center justify-between gap-2">{x.name}<span className={x.active ? "text-good" : "text-destructive"}>{x.active ? "Running" : "Stopped"}</span></li>)}
              </ul>
            </CardContent>
          </Card>
        )}
      </div>
    </Page>
  )
}

/** Where every customer lands: all their products and websites, even if there is only one. */
export function ProductsPage({ me }: { me: Me }) {
  const accounts = useGet<Account[]>("/accounts")
  const domains = useGet<DomainRow[]>("/domains")
  const sites = (domains.data ?? []).filter((d) => d.site_id)
  return (
    <Page title="My products" text="Your hosting packages and every website on them.">
      {accounts.isPending ? <Skeleton className="h-40" /> : !accounts.data?.length ? <Empty icon={Globe} title="No products yet" text="Your hosting provider has not added a product to this login yet." /> : (
        <div className="grid gap-4 md:grid-cols-2">
          {accounts.data.map((a) => (
            <Card key={a.id}>
              <CardHeader className="flex flex-row items-start justify-between gap-3">
                <div className="min-w-0"><CardTitle className="truncate text-lg">{a.plan_name || "Hosting"}</CardTitle><p className="mt-1 truncate text-sm text-muted-foreground">{a.name || a.username}</p></div>
                <Status off={a.off} />
              </CardHeader>
              <CardContent className="grid gap-4">
                <dl className="grid grid-cols-2 gap-3 text-sm">
                  <div><dt className="text-muted-foreground">Websites</dt><dd className="tabular-nums">{a.sites}</dd></div>
                  <div><dt className="text-muted-foreground">Renews</dt><dd><Renewal on={a.renews_on} /></dd></div>
                </dl>
                <div className="flex flex-wrap gap-2"><Button size="sm" asChild><Link to={`/accounts/${a.id}`}>Manage</Link></Button>{may(me.user, "email") && <Button size="sm" variant="outline" asChild><Link to={`/accounts/${a.id}/email`}><Mail />Email</Link></Button>}{may(me.user, "dns") && <Button size="sm" variant="outline" asChild><Link to={`/accounts/${a.id}/dns`}><Globe />DNS</Link></Button>}</div>
              </CardContent>
            </Card>
          ))}
        </div>
      )}
      <div className="grid gap-3"><h2 className="text-lg font-semibold">All websites</h2>
        {sites.length ? <DomainTable rows={sites} me={me} /> : !domains.isPending && <Empty icon={Globe} title="No websites yet" text="Open a product and add your first website. WordPress takes one click." />}
      </div>
    </Page>
  )
}

/** The date a domain must be renewed at its registrar. Everyone involved is reminded. */
function DomainDate({ d, edit }: { d: DomainRow; edit: boolean }) {
  const [f, setF] = useState({ renews_on: "", note: "" })
  const save = useChange("Saved")
  if (!edit) return <Renewal on={d.renews_on} />
  return (
    <FormDialog trigger={<button className="rounded text-left hover:underline focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none" onClick={() => setF({ renews_on: d.renews_on?.slice(0, 10) ?? "", note: d.note })}>{d.renews_on ? <Renewal on={d.renews_on} /> : <span className="text-muted-foreground">Set date</span>}</button>}
      title={`Renewal of ${d.domain}`} text="You and the customer get a notice 30, 14, 7, 3 and 1 days before, and on the day. Leave the date empty to stop." action="Save" busy={save.isPending} submit={(close) => save.mutate(["PUT", `/domains/${d.domain}/renewal`, f], { onSuccess: close })}>
      <Field label="Renews on" id="dom-date"><Input id="dom-date" type="date" value={f.renews_on} onChange={(e) => setF({ ...f, renews_on: e.target.value })} /></Field>
      <Field label="Note" id="dom-note" hint="For example where the domain was bought."><Input id="dom-note" maxLength={200} value={f.note} onChange={(e) => setF({ ...f, note: e.target.value })} /></Field>
    </FormDialog>
  )
}

function DomainTable({ rows, me }: { rows: DomainRow[]; me: Me }) {
  const many = me.user.role !== "customer"
  const edit = isStaff(me.user.role) && may(me.user, "renewals", true)
  return (
    <div className="overflow-x-auto rounded-lg border">
      <Table>
        <TableHeader className="max-md:hidden"><TableRow><TableHead className="pl-4">Domain</TableHead>{many && <TableHead>Account</TableHead>}<TableHead>Used for</TableHead><TableHead>Domain renews</TableHead><TableHead>Status</TableHead><TableHead className="pr-4 text-right">Open</TableHead></TableRow></TableHeader>
        <TableBody>
          {rows.map((d) => (
            <TableRow key={d.domain} className="max-md:flex max-md:flex-wrap max-md:items-center max-md:gap-x-3 max-md:gap-y-2 max-md:p-3 max-md:*:p-0">
              <TableCell className="max-md:w-full md:pl-4"><a className="inline-flex items-center gap-1.5 font-medium hover:underline" href={`${d.https ? "https" : "http"}://${d.domain}${me.web_port}`} target="_blank" rel="noreferrer">{d.domain}<ExternalLink className="size-3 opacity-50" /></a></TableCell>
              {many && <TableCell><Link className="hover:underline" to={`/accounts/${d.user_id}`}>{d.username}</Link>{d.owner && d.owner !== me.user.username && <span className="block text-xs text-muted-foreground">under {d.owner}</span>}</TableCell>}
              <TableCell><div className="flex flex-wrap gap-1">{d.kind && <Badge variant="secondary">{kindName[d.kind]}</Badge>}{d.email && <Badge variant="secondary">Email</Badge>}{d.dns && <Badge variant="secondary">DNS</Badge>}</div></TableCell>
              <TableCell className={d.renews_on || edit ? "" : "max-md:hidden"}><DomainDate d={d} edit={edit} /></TableCell>
              <TableCell><Status off={d.off} /></TableCell>
              <TableCell className="max-md:w-full md:pr-4"><div className="flex gap-1.5 md:justify-end">
                {d.site_id && !d.off && may(me.user, "files", true) && <><EditorButton site={d.site_id} label="Files" /><TerminalButton site={d.site_id} domain={d.domain} /></>}
                {!d.off && may(me.user, "email") && <Button size="sm" variant="outline" asChild><Link to={`/accounts/${d.user_id}/email`}><Mail />Email</Link></Button>}
                <Button size="sm" variant="ghost" asChild><Link to={`/accounts/${d.user_id}`} aria-label={`Open the account of ${d.domain}`}><ChevronRight /></Link></Button>
              </div></TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  )
}

export function DomainsPage({ me }: { me: Me }) {
  const domains = useGet<DomainRow[]>("/domains")
  const [q, setQ] = useState("")
  const rows = (domains.data ?? []).filter((d) => (d.domain + " " + d.username + " " + d.owner).includes(q.toLowerCase().trim()))
  return (
    <Page title={isStaff(me.user.role) ? "All domains" : "Websites and domains"} text="Open any domain's files, terminal or email from here.">
      <div className="relative max-w-sm"><Search className="absolute top-2.5 left-3 size-4 text-muted-foreground" aria-hidden /><Input className="pl-9" placeholder="Search by domain or account" aria-label="Search" value={q} onChange={(e) => setQ(e.target.value)} /></div>
      {domains.isPending ? <Skeleton className="h-64" /> : rows.length ? <DomainTable rows={rows} me={me} /> : <Empty icon={Globe} title={q ? "No match" : "No domains yet"} text={q ? "Try part of the domain or the account name." : "Domains appear here when an account adds a website, email or DNS zone."} />}
    </Page>
  )
}
