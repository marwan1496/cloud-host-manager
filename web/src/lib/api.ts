// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

export type Role = "admin" | "staff" | "reseller" | "client" | "customer" | "member"
export type Perms = Record<string, "view" | "change">
export type Account = {
  id: number; username: string; email: string; name: string; role: Role
  parent_id: number | null; plan_id: number | null; status: "active" | "suspended"; off: boolean
  renews_on: string | null; price_cents: number; currency: string; period_months: number
  totp_on: boolean; created_at: string; plan_name: string; parent_name: string; sites: number
  role_id: number | null; role_name: string; perms: Perms | null
  disk_used: number; db_used: number; mail_used: number; disk_full: boolean; mail_hour: number | null; mail_day: number | null; mail_block: string
}
export type Me = { user: Account; host: string; ipv4: string; nameservers: string[]; web_server: "nginx" | "apache"; web_port: string; webmail: string; n8n: boolean; laptop: boolean }
export type Plan = {
  id: number; name: string; mem_mb: number; cpu_pct: number; max_sites: number; max_mailboxes: number; max_databases: number
  disk_mb: number; mail_mb: number; terminal: boolean; web_conf: boolean; mail_hour: number; mail_day: number; used: number
  disk_mode: "auto" | "own" | "none"; disk_mbs: number; disk_ops: number; default: boolean; speed?: DiskLimit
}
/** Disk speed in MB and operations a second. 0 is no limit. */
export type DiskLimit = { read_mb: number; write_mb: number; read_ops: number; write_ops: number }
export type Disk = { limits: boolean; at: string | null; server: DiskLimit; estimate: DiskLimit }
export type Site = {
  id: number; user_id: number; username: string; domain: string; kind: string; https: boolean; off: boolean; paused_by: "" | "client" | "admin"
  version: string; release: string; prev_version: string; prev_release: string; auto_update: boolean; custom_conf: boolean; cache: number; down_since: string | null; staging_of: number | null; redis: boolean
}
export type DomainRow = { domain: string; user_id: number; username: string; owner: string; site_id: number | null; kind: string; https: boolean; email: boolean; dns: boolean; off: boolean; renews_on: string | null; note: string }
export type Mailbox = { id: number; local: string; quota_mb: number; blocked: boolean }
export type MailDomain = { id: number; domain: string; token: string; verified: boolean; dkim: string; mailboxes: Mailbox[] }
export type Appeal = { id: number; user_id: number; username: string; reason: string; what: string; fix: string; status: "open" | "approved" | "declined"; answer: string; at: string; answered_at: string | null }
export type Sending = { hour: number; day: number; sent_hour: number; sent_day: number; block: string; block_at: string | null; own_limits: boolean; appeal: Appeal | null }
export type DnsRecord = { id: number; name: string; type: string; value: string; priority: number; ttl: number }
export type Zone = { id: number; domain: string; records: DnsRecord[] }
export type DbKind = "mysql" | "postgres" | "mongo"
export type Db = { id: number; name: string; kind: DbKind; site_id: number | null; copied: boolean; created_at: string }
export type AccountDetail = { account: Account; plan?: Plan; sites: Site[]; databases: Db[]; mail: MailDomain[]; zones: Zone[]; sending?: Sending }
export type ServerStatus = { hostname: string; load: number; cpus: number; mem_total: number; mem_used: number; disk_total: number; disk_used: number; uptime_sec: number; services: { name: string; active: boolean }[] }
export type Overview = { counts: { accounts: number; off: number; sites: number; mailboxes: number; databases: number; due: number }; server?: ServerStatus }
export type Notice = { id: number; about_id: number | null; body: string; stage: number; level: "info" | "warn" | "bad"; link: string; created_at: string; read_at: string | null }
export type Activity = { id: number; actor: string; action: string; detail: string; error: string; ip: string; at: string }
export type Addons = { links: { id: number; name: string; url: string; for_customers: boolean }[]; known?: { key: string; installed: boolean; running: boolean }[] }
export type Version = { lang: string; version: string; main: boolean; eol: string; release: string }

export type Backup = {
  id: number; user_id: number; username: string; kind: "nightly" | "manual" | "safety"; at: string; running: boolean; bytes: number; added: number; failed: string[]; error: string
  has: { sites?: { id: number; domain: string; kind: string }[]; databases?: { name: string; kind: DbKind }[]; mailboxes?: string[] }
}

export class ApiError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

export async function api<T = unknown>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch("/api" + path, {
    method,
    headers: { "X-Panel": "1", ...(body === undefined ? {} : { "Content-Type": "application/json" }) },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  const data = await res.json().catch(() => ({ error: "the server did not answer" }))
  if (!res.ok) throw new ApiError(res.status, data.error ?? "something went wrong")
  return data as T
}

export const useGet = <T,>(path: string, opts: { refetchInterval?: number; enabled?: boolean } = {}) =>
  useQuery<T, ApiError>({ queryKey: [path], queryFn: () => api<T>("GET", path), ...opts })

const sentence = (s: string) => s.charAt(0).toUpperCase() + s.slice(1)

/** A change: shows the result as a toast and refreshes what is on screen. */
export function useChange<T = unknown>(done?: string, after?: (out: T) => void) {
  const qc = useQueryClient()
  return useMutation<T, ApiError, [method: string, path: string, body?: unknown]>({
    mutationFn: ([m, p, b]) => api<T>(m, p, b),
    onSuccess: (out) => {
      if (done) toast.success(done)
      after?.(out)
    },
    onError: (e) => toast.error(sentence(e.message)),
    onSettled: () => qc.invalidateQueries(),
  })
}

export const isStaff = (r: Role) => r === "admin" || r === "staff" || r === "reseller"
export const wholeServer = (r: Role) => r === "admin" || r === "staff"

/** Whether someone can see a menu, or change things in it. The server checks the same rule. */
export function may(u: Account, menu: string, change = false) {
  if (u.role !== "staff" && u.role !== "member") return true
  if (u.role === "staff") {
    if (menu === "files" || menu === "jobs" || menu === "backups") [menu, change] = ["websites", true]
    if (menu === "statistics") menu = "websites"
  }
  const v = u.perms?.[menu]
  return v === "change" || (v === "view" && !change)
}
export const date = (s: string) => new Date(s.slice(0, 10) + "T00:00:00").toLocaleDateString(undefined, { day: "numeric", month: "short", year: "numeric" })
export const money = (cents: number, currency: string) => {
  try {
    return new Intl.NumberFormat(undefined, { style: "currency", currency }).format(cents / 100)
  } catch {
    return `${(cents / 100).toFixed(2)} ${currency}`
  }
}
export const daysLeft = (s: string) => Math.round((Date.parse(s.slice(0, 10)) - Date.parse(new Date().toLocaleDateString("en-CA"))) / 864e5)
export const bytes = (n: number) => {
  const u = ["B", "KB", "MB", "GB", "TB"]
  let i = 0
  while (n >= 1024 && i < 4) { n /= 1024; i++ }
  return `${n.toFixed(n < 10 && i > 1 ? 1 : 0)} ${u[i]}`
}
export const kindName: Record<string, string> = { wordpress: "WordPress", laravel: "Laravel", php: "PHP", node: "Node.js", python: "Python", static: "Static HTML", n8n: "n8n" }
export const roleName: Record<Role, string> = { admin: "Admin", reseller: "Reseller", client: "Client", customer: "Hosting account", staff: "Staff", member: "Team member" }
export const megabytes = (mb: number) => (mb ? bytes(mb * 1024 * 1024) : "No limit")
/** "120 MB/s", or both when reading and writing differ. */
export const diskSpeed = (d: DiskLimit) => (!d.read_mb ? "No limit" : d.read_mb === d.write_mb ? `${d.read_mb} MB/s` : `${d.read_mb} / ${d.write_mb} MB/s`)
export const when = (s: string) => new Date(s).toLocaleString(undefined, { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" })
export const langName: Record<string, string> = { php: "PHP", node: "Node.js", python: "Python" }
export const langOf = (kind: string) => (kind === "node" || kind === "python" ? kind : kind === "static" || kind === "n8n" ? "" : "php")
export const newPassword = () => {
  const abc = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
  let s = ""
  while (s.length < 18) {
    const [x] = crypto.getRandomValues(new Uint8Array(1))
    if (x < 256 - (256 % abc.length)) s += abc[x % abc.length]
  }
  return s
}
