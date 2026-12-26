// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

import { Plus, Trash2, Users } from "lucide-react"
import { useEffect, useState } from "react"
import { Empty, Field, FormDialog, Page, PasswordField } from "@/components/bits"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table"
import { Toggle } from "@/pages/site"
import { newPassword, useChange, useGet, type Account, type Me, type Perms } from "@/lib/api"

type RoleRow = { id: number; name: string; perms: Perms; used: number }
const menuName: Record<string, string> = {
  accounts: "Accounts", websites: "Websites", files: "Files, terminal, SSH and VS Code", email: "Email", databases: "Databases", dns: "DNS", plans: "Packages", renewals: "Renewals",
  monitoring: "Monitoring", updates: "Updates", addons: "Add-ons", activity: "Activity", jobs: "Scheduled jobs", backups: "Backups", statistics: "Statistics",
}
const viewOnly = new Set(["activity", "statistics", "monitoring"])
const list = (p: Perms | null) => Object.entries(p ?? {}).map(([m, v]) => menuName[m] + (v === "view" && !viewOnly.has(m) ? " (view)" : "")).join(", ")

function PermsField({ menus, value, onChange }: { menus: string[]; value: Perms; onChange: (p: Perms) => void }) {
  return (
    <fieldset className="grid gap-1"><legend className="mb-2 text-sm font-medium">Can use</legend>
      <div className="divide-y rounded-lg border">{menus.map((m) => (
        <div key={m} className="flex items-center justify-between gap-3 px-3 py-2 text-sm"><span>{menuName[m]}</span>
          <select aria-label={menuName[m]} className="h-8 rounded-md border border-input bg-background px-2 text-sm focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none" value={value[m] ?? ""} onChange={(e) => { const p = { ...value }; if (e.target.value) p[m] = e.target.value as "view"; else delete p[m]; onChange(p) }}>
            <option value="">Nothing</option><option value="view">View</option>{!viewOnly.has(m) && <option value="change">View and change</option>}</select></div>))}</div></fieldset>
  )
}

type Person = { id: number; username: string; name: string; email: string; password: string; role_id: number | null; perms: Perms }
const person = (a?: Account): Person => ({ id: a?.id ?? 0, username: a?.username ?? "", name: a?.name ?? "", email: a?.email ?? "", password: a ? "" : newPassword(), role_id: a?.role_id ?? null, perms: a?.perms ?? {} })

function PersonFields({ f, setF }: { f: Person; setF: (f: Person) => void }) {
  return <>
    <div className="grid gap-4 sm:grid-cols-2">
      <Field label="Username" id="p-user" hint={f.id ? undefined : "It cannot be changed later."}><Input id="p-user" className="font-mono" disabled={!!f.id} required pattern="[a-z][a-z0-9]{2,15}" autoCapitalize="none" autoComplete="off" value={f.username} onChange={(e) => setF({ ...f, username: e.target.value.toLowerCase() })} /></Field>
      <Field label="Name" id="p-name"><Input id="p-name" maxLength={100} value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} /></Field></div>
    <Field label="Email" id="p-email"><Input id="p-email" type="email" required value={f.email} onChange={(e) => setF({ ...f, email: e.target.value })} /></Field>
    {f.id && !f.password ? <div><Button type="button" size="sm" variant="outline" onClick={() => setF({ ...f, password: newPassword() })}>Set a new password</Button></div> : <PasswordField value={f.password} onChange={(password) => setF({ ...f, password })} />}
  </>
}

const People = ({ rows, what, edit, remove }: { rows: Account[]; what: (a: Account) => string; edit: (a: Account) => void; remove: (a: Account) => void }) => (
  <Table><TableBody>{rows.map((p) => <TableRow key={p.id}><TableCell><span className="font-medium">{p.name || p.username}</span><span className="block text-xs text-muted-foreground">{p.username}, {p.email}</span></TableCell><TableCell className="max-w-md whitespace-normal">{what(p)}</TableCell>
    <TableCell className="text-right whitespace-nowrap">{p.role !== "admin" && <><Button size="sm" variant="ghost" onClick={() => edit(p)}>Edit</Button><Button size="icon" variant="ghost" className="size-8" aria-label={`Remove ${p.username}`} onClick={() => { if (window.confirm(`Remove ${p.username}? They are signed out at once.`)) remove(p) }}><Trash2 /></Button></>}</TableCell></TableRow>)}</TableBody></Table>
)

/** People who work for the host, their roles, and settings of the whole server. */
export function TeamPage() {
  const q = useGet<{ roles: RoleRow[]; people: Account[]; menus: string[] }>("/team")
  const [f, setF] = useState<Person | null>(null)
  const [r, setR] = useState<{ id: number; name: string; perms: Perms } | null>(null)
  const save = useChange("Saved"), del = useChange("Removed")
  const d = q.data
  if (!d) return <Page title="Team and roles">{q.error ? <p className="text-destructive">{q.error.message}</p> : <Skeleton className="h-64" />}</Page>
  return (
    <Page title="Team and roles" text="People who help you run this server. A role says which menus they see and where they can change things. Only you can use the server terminal, updates and this page.">
      <Card><CardHeader className="flex flex-row items-center justify-between gap-3"><CardTitle>People</CardTitle><Button size="sm" disabled={!d.roles.length} onClick={() => setF({ ...person(), role_id: d.roles[0].id })}><Plus />Add person</Button></CardHeader><CardContent><People rows={d.people} what={(p) => (p.role === "admin" ? "Super admin: everything" : p.role_name)} edit={(p) => setF(person(p))} remove={(p) => del.mutate(["DELETE", `/team/${p.id}`])} /></CardContent></Card>
      <Card><CardHeader className="flex flex-row items-center justify-between gap-3"><CardTitle>Roles</CardTitle><Button size="sm" variant="outline" onClick={() => setR({ id: 0, name: "", perms: {} })}><Plus />New role</Button></CardHeader><CardContent>
        <Table><TableBody>{d.roles.map((x) => <TableRow key={x.id}><TableCell className="font-medium">{x.name}<span className="block text-xs font-normal text-muted-foreground">{x.used} {x.used === 1 ? "person" : "people"}</span></TableCell><TableCell className="max-w-md whitespace-normal text-muted-foreground">{list(x.perms)}</TableCell><TableCell className="text-right whitespace-nowrap"><Button size="sm" variant="ghost" onClick={() => setR(x)}>Edit</Button><Button size="icon" variant="ghost" className="size-8" aria-label={`Delete ${x.name}`} disabled={x.used > 0} onClick={() => { if (window.confirm(`Delete the role "${x.name}"?`)) del.mutate(["DELETE", `/roles/${x.id}`]) }}><Trash2 /></Button></TableCell></TableRow>)}</TableBody></Table></CardContent></Card>
      <ServerSettings />
      <FormDialog open={!!f} setOpen={() => setF(null)} title={f?.id ? `Edit ${f.username}` : "Add a person"} action="Save" busy={save.isPending} submit={(close) => save.mutate([f!.id ? "PATCH" : "POST", f!.id ? `/team/${f!.id}` : "/team", { ...f, id: undefined }], { onSuccess: close })}>
        {f && <><PersonFields f={f} setF={setF} /><Field label="Role"><Select value={String(f.role_id ?? "")} onValueChange={(v) => setF({ ...f, role_id: Number(v) })}><SelectTrigger className="w-full" aria-label="Role"><SelectValue placeholder="Choose a role" /></SelectTrigger><SelectContent>{d.roles.map((x) => <SelectItem key={x.id} value={String(x.id)}>{x.name}</SelectItem>)}</SelectContent></Select></Field></>}
      </FormDialog>
      <FormDialog open={!!r} setOpen={() => setR(null)} title={r?.id ? "Edit role" : "New role"} action="Save role" busy={save.isPending} submit={(close) => save.mutate(["POST", "/roles", { id: r!.id, name: r!.name, perms: r!.perms }], { onSuccess: close })}>
        {r && <><Field label="Name" id="r-name"><Input id="r-name" required maxLength={60} value={r.name} onChange={(e) => setR({ ...r, name: e.target.value })} /></Field><PermsField menus={d.menus.filter((m) => m !== "updates" && m !== "addons")} value={r.perms} onChange={(perms) => setR({ ...r, perms })} /></>}
      </FormDialog>
    </Page>
  )
}

type ServerSet = { n8n_for_clients: boolean; reseller_mail_hour: number; reseller_mail_day: number }

function ServerSettings() {
  const q = useGet<ServerSet>("/settings")
  const [f, setF] = useState<ServerSet | null>(null)
  const save = useChange("Saved")
  useEffect(() => { if (q.data && !f) setF(q.data) }, [q.data, f])
  if (!f) return null
  return (
    <Card><CardHeader><CardTitle>Server settings</CardTitle></CardHeader><CardContent><form className="grid gap-5" onSubmit={(e) => { e.preventDefault(); save.mutate(["POST", "/settings", f]) }}>
      <Toggle checked={f.n8n_for_clients} onChange={(n8n_for_clients) => setF({ ...f, n8n_for_clients })} label="Offer n8n to customers" hint="The n8n licence does not allow hosting it for clients without an agreement with n8n. Ask license@n8n.io first. You can always install it for yourself." />
      <div className="grid max-w-xl gap-4 sm:grid-cols-2"><Field label="Resellers: most emails an hour" id="s-h" hint="For each account they create."><Input id="s-h" type="number" min={0} required value={f.reseller_mail_hour} onChange={(e) => setF({ ...f, reseller_mail_hour: +e.target.value })} /></Field><Field label="Resellers: most emails a day" id="s-d"><Input id="s-d" type="number" min={0} required value={f.reseller_mail_day} onChange={(e) => setF({ ...f, reseller_mail_day: +e.target.value })} /></Field></div>
      <div><Button type="submit" variant="outline" disabled={save.isPending}>Save</Button></div></form></CardContent></Card>
  )
}

/** People a customer invites into their own account. */
export function MembersCard({ id }: { id: number }) {
  const q = useGet<{ people: Account[]; menus: string[] }>(`/accounts/${id}/team`)
  const [f, setF] = useState<Person | null>(null)
  const save = useChange("Saved"), del = useChange("Removed")
  const d = q.data
  if (!d) return q.error ? <p className="text-destructive">{q.error.message}</p> : <Skeleton className="h-40" />
  return (
    <div className="grid gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3"><p className="max-w-2xl text-sm text-muted-foreground">Give someone their own sign-in with only the menus you choose, for example email only.</p><Button onClick={() => setF({ ...person(), perms: { email: "change" } })}><Plus />Add person</Button></div>
      {d.people.length ? <div className="rounded-lg border p-2"><People rows={d.people} what={(p) => list(p.perms)} edit={(p) => setF(person(p))} remove={(p) => del.mutate(["DELETE", `/accounts/${id}/team/${p.id}`])} /></div> : <Empty icon={Users} title="No one else has access" text="People you add sign in with their own username and see only what you choose." />}
      <FormDialog open={!!f} setOpen={() => setF(null)} title={f?.id ? `Edit ${f.username}` : "Add a person"} action="Save" busy={save.isPending} submit={(close) => save.mutate([f!.id ? "PATCH" : "POST", `/accounts/${id}/team${f!.id ? `/${f!.id}` : ""}`, { ...f, id: undefined, role_id: undefined }], { onSuccess: close })}>
        {f && <><PersonFields f={f} setF={setF} /><PermsField menus={d.menus} value={f.perms} onChange={(perms) => setF({ ...f, perms })} /></>}
      </FormDialog>
    </div>
  )
}

export const MyTeamPage = ({ me }: { me: Me }) => <Page title="Team" text="People who can sign in and work in your account."><MembersCard id={me.user.id} /></Page>
