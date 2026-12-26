// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

import { useQueryClient } from "@tanstack/react-query"
import { Activity, Archive, Bell, Blocks, ExternalLink, Globe, History, LayoutDashboard, LogOut, Mail, Moon, Package, RefreshCw, ShieldCheck, SquareTerminal, Sun, UserCog, Users } from "lucide-react"
import { useTheme } from "next-themes"
import { useState } from "react"
import { Link, Navigate, Route, Routes, useLocation } from "react-router"
import { About, Credit } from "@/components/about"
import { Field } from "@/components/bits"
import { ServerTerminalPage, TerminalPage } from "@/components/tools"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Sidebar, SidebarContent, SidebarFooter, SidebarGroup, SidebarGroupContent, SidebarGroupLabel, SidebarHeader, SidebarInset, SidebarMenu, SidebarMenuBadge, SidebarMenuButton, SidebarMenuItem, SidebarProvider, SidebarTrigger, useSidebar } from "@/components/ui/sidebar"
import { api, isStaff, may, roleName, useGet, type Addons, type Me, type Notice } from "@/lib/api"
import { AccountPage } from "@/pages/account"
import { AccountsPage, ActivityPage, AddonsPage, NoticesPage, PlansPage, SecurityPage } from "@/pages/admin"
import { BackupsPage } from "@/pages/backups"
import { EmailPage } from "@/pages/email"
import { DomainsPage, HomePage, ProductsPage } from "@/pages/home"
import { MonitoringPage } from "@/pages/monitoring"
import { SiteStatsPage } from "@/pages/site"
import { MyTeamPage, TeamPage } from "@/pages/team"
import { UpdatesPage } from "@/pages/updates"

export default function App() {
  const me = useGet<Me>("/me", { refetchInterval: 60_000 })
  if (me.isPending) return null
  if (me.error?.status === 401) return <Login />
  if (!me.data) return <p className="p-8">The panel is not answering. Reload the page in a moment.</p>
  return <Shell me={me.data} />
}

const Logo = () => <img src="/icon.svg" alt="" className="size-8 rounded-lg" />

function Login() {
  const qc = useQueryClient()
  const [f, setF] = useState({ username: "", password: "", code: "" })
  const [step2, setStep2] = useState(false)
  const [err, setErr] = useState("")
  const [busy, setBusy] = useState(false)
  const go = async () => {
    setBusy(true)
    setErr("")
    try {
      const r = await api<{ need_code?: boolean }>("POST", "/login", f)
      if (r.need_code) setStep2(true)
      else await qc.resetQueries()
    } catch (e) {
      setErr((e as Error).message)
    }
    setBusy(false)
  }
  return (
    <main className="grid min-h-svh place-content-center justify-items-center gap-4 bg-muted p-4 *:w-full">
      <Card className="w-full max-w-sm">
        <CardHeader>
          <Logo />
          <CardTitle className="mt-3 text-xl"><h1>Sign in</h1></CardTitle>
          <CardDescription>{step2 ? "Enter the 6-digit code from your authenticator app." : "Manage your websites, email and domains."}</CardDescription>
        </CardHeader>
        <CardContent>
          <form className="grid gap-4" onSubmit={(e) => { e.preventDefault(); go() }}>
            {step2 ? (
              <Field label="Code" id="code"><Input id="code" inputMode="numeric" autoComplete="one-time-code" autoFocus value={f.code} onChange={(e) => setF({ ...f, code: e.target.value })} /></Field>
            ) : (
              <>
                <Field label="Username" id="username"><Input id="username" autoComplete="username" autoCapitalize="none" autoFocus required value={f.username} onChange={(e) => setF({ ...f, username: e.target.value })} /></Field>
                <Field label="Password" id="password"><Input id="password" type="password" autoComplete="current-password" required value={f.password} onChange={(e) => setF({ ...f, password: e.target.value })} /></Field>
              </>
            )}
            {err && <p role="alert" className="text-sm text-destructive first-letter:uppercase">{err}</p>}
            <Button type="submit" disabled={busy}>{busy ? "Signing in…" : "Sign in"}</Button>
          </form>
        </CardContent>
      </Card>
      <Credit />
    </main>
  )
}

function Shell({ me }: { me: Me }) {
  const staff = isStaff(me.user.role), owner = me.user.role === "admin"
  const see = (menu: string) => may(me.user, menu)
  const notices = useGet<Notice[]>("/notifications", { refetchInterval: 60_000 })
  const unread = notices.data?.filter((n) => !n.read_at).length ?? 0
  return (
    <SidebarProvider>
      <Nav me={me} unread={unread} />
      <SidebarInset className="min-w-0">
        <header className="flex h-14 shrink-0 items-center gap-2 border-b px-4">
          <SidebarTrigger />
          <span className="truncate text-sm text-muted-foreground">{me.host}</span>
          <div className="ml-auto flex items-center gap-1">
            <Button variant="ghost" size="icon" asChild className="relative">
              <Link to="/notifications" aria-label={`Notifications, ${unread} new`}><Bell />{unread > 0 && <span className="absolute top-1 right-1 grid h-4 min-w-4 place-items-center rounded-full bg-primary px-1 text-[10px] font-medium text-primary-foreground">{unread}</span>}</Link>
            </Button>
            <ThemeButton />
          </div>
        </header>
        <Routes>
          <Route path="/" element={staff ? <HomePage me={me} /> : <ProductsPage me={me} />} />
          <Route path="/domains" element={<DomainsPage me={me} />} />
          <Route path="/accounts/:id/:tab?" element={<AccountPage me={me} />} />
          <Route path="/terminal/:site" element={<TerminalPage />} />
          <Route path="/addons" element={<AddonsPage me={me} />} />
          <Route path="/activity" element={<ActivityPage />} />
          <Route path="/security" element={<SecurityPage me={me} />} />
          <Route path="/notifications" element={<NoticesPage />} />
          <Route path="/sites/:id/stats" element={<SiteStatsPage />} />
          {staff && <Route path="/accounts" element={<AccountsPage me={me} />} />}
          {staff && see("plans") && <Route path="/plans" element={<PlansPage me={me} />} />}
          {staff && see("monitoring") && <Route path="/monitoring" element={<MonitoringPage />} />}
          {staff && see("email") && <Route path="/email" element={<EmailPage me={me} />} />}
          {owner && <Route path="/backups" element={<BackupsPage />} />}
          {owner && <Route path="/updates" element={<UpdatesPage />} />}
          {owner && <Route path="/server-terminal" element={<ServerTerminalPage />} />}
          {owner && <Route path="/team" element={<TeamPage />} />}
          {(me.user.role === "client" || me.user.role === "customer") && <Route path="/team" element={<MyTeamPage me={me} />} />}
          <Route path="*" element={<Navigate to="/" replace />} />
        </Routes>
      </SidebarInset>
    </SidebarProvider>
  )
}

function ThemeButton() {
  const { resolvedTheme, setTheme } = useTheme()
  const dark = resolvedTheme === "dark"
  return <Button variant="ghost" size="icon" aria-label={dark ? "Use light colors" : "Use dark colors"} onClick={() => setTheme(dark ? "light" : "dark")}>{dark ? <Sun /> : <Moon />}</Button>
}

function Nav({ me, unread }: { me: Me; unread: number }) {
  const { pathname } = useLocation()
  const { setOpenMobile } = useSidebar()
  const qc = useQueryClient()
  const addons = useGet<Addons>("/addons")
  const staff = isStaff(me.user.role), owner = me.user.role === "admin"
  const see = (menu: string) => may(me.user, menu)
  const items = [
    { to: "/", icon: LayoutDashboard, text: staff ? "Overview" : "My products" },
    ...(staff && see("accounts") ? [{ to: "/accounts", icon: Users, text: "Accounts" }] : []),
    { to: "/domains", icon: Globe, text: staff ? "All domains" : "Websites and domains" },
    ...(staff && see("email") ? [{ to: "/email", icon: Mail, text: "Email" }] : []),
    ...(staff && see("monitoring") ? [{ to: "/monitoring", icon: Activity, text: "Monitoring" }] : []),
    ...(staff && see("plans") ? [{ to: "/plans", icon: Package, text: "Packages" }] : []),
    ...(owner ? [{ to: "/backups", icon: Archive, text: "Backups" }] : []),
    ...(owner ? [{ to: "/updates", icon: RefreshCw, text: "Updates" }] : []),
    { to: "/notifications", icon: Bell, text: "Notifications", badge: unread },
    ...(owner || me.user.role === "client" || me.user.role === "customer" ? [{ to: "/team", icon: UserCog, text: owner ? "Team and roles" : "Team" }] : []),
    ...(owner || (staff && me.user.role === "staff" && see("addons")) ? [{ to: "/addons", icon: Blocks, text: "Add-ons" }] : []),
    ...(owner ? [{ to: "/server-terminal", icon: SquareTerminal, text: "Server terminal" }] : []),
    ...(see("activity") ? [{ to: "/activity", icon: History, text: "Activity" }] : []),
    { to: "/security", icon: ShieldCheck, text: "Sign-in and security" },
  ]
  return (
    <Sidebar>
      <SidebarHeader className="h-14 flex-row items-center gap-2.5 border-b px-4">
        <Logo />
        <div className="min-w-0 leading-tight"><p className="truncate text-sm font-semibold">{staff ? "Server admin" : "Hosting"}</p><p className="truncate text-xs text-muted-foreground">{me.user.username}, {(me.user.role_name || roleName[me.user.role]).toLowerCase()}</p></div>
      </SidebarHeader>
      <SidebarContent>
        <SidebarGroup><SidebarGroupContent><SidebarMenu>
          {items.map((i) => (
            <SidebarMenuItem key={i.to}>
              <SidebarMenuButton asChild isActive={i.to === "/" ? pathname === "/" : pathname.startsWith(i.to)} onClick={() => setOpenMobile(false)}><Link to={i.to}><i.icon /><span>{i.text}</span></Link></SidebarMenuButton>
              {!!i.badge && <SidebarMenuBadge>{i.badge}</SidebarMenuBadge>}
            </SidebarMenuItem>
          ))}
        </SidebarMenu></SidebarGroupContent></SidebarGroup>
        <SidebarGroup><SidebarGroupLabel>Tools</SidebarGroupLabel><SidebarGroupContent><SidebarMenu>
          <SidebarMenuItem><SidebarMenuButton asChild><a href={me.webmail} target="_blank" rel="noreferrer"><Mail /><span>Webmail</span><ExternalLink className="ml-auto opacity-50" /></a></SidebarMenuButton></SidebarMenuItem>
          {addons.data?.links.map((l) => (
            <SidebarMenuItem key={l.id}><SidebarMenuButton asChild><a href={l.url} target="_blank" rel="noreferrer"><Blocks /><span>{l.name}</span><ExternalLink className="ml-auto opacity-50" /></a></SidebarMenuButton></SidebarMenuItem>
          ))}
        </SidebarMenu></SidebarGroupContent></SidebarGroup>
      </SidebarContent>
      <SidebarFooter>
        <SidebarMenu><SidebarMenuItem><About /></SidebarMenuItem><SidebarMenuItem><SidebarMenuButton onClick={() => api("POST", "/logout").finally(() => qc.resetQueries())}><LogOut />Sign out</SidebarMenuButton></SidebarMenuItem></SidebarMenu>
      </SidebarFooter>
    </Sidebar>
  )
}
