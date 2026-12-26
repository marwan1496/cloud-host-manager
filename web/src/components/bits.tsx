// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

import { Copy, type LucideIcon } from "lucide-react"
import { useState, type ReactNode } from "react"
import { toast } from "sonner"
import { Button } from "@/components/ui/button"
import { Badge } from "@/components/ui/badge"
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { cn } from "@/lib/utils"
import { newPassword } from "@/lib/api"

export function Page({ title, text, actions, children }: { title: ReactNode; text?: ReactNode; actions?: ReactNode; children: ReactNode }) {
  return (
    <div className="mx-auto flex w-full max-w-6xl flex-col gap-6 p-4 md:p-8">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <h1 className="truncate text-2xl font-semibold tracking-tight">{title}</h1>
          {text && <p className="mt-1 max-w-2xl text-sm text-muted-foreground">{text}</p>}
        </div>
        {actions && <div className="flex flex-wrap gap-2">{actions}</div>}
      </div>
      {children}
    </div>
  )
}

export const Status = ({ off, on = "Active", text = "Deactivated" }: { off: boolean; on?: string; text?: string }) => (
  <Badge variant="outline" className={cn("gap-1.5 font-normal", off ? "text-destructive" : "text-good")}>
    <span className="size-1.5 rounded-full bg-current" />
    {off ? text : on}
  </Badge>
)

export function Empty({ icon: Icon, title, text, children }: { icon: LucideIcon; title: string; text: string; children?: ReactNode }) {
  return (
    <div className="flex flex-col items-center gap-2 rounded-lg border border-dashed px-6 py-12 text-center">
      <Icon className="size-6 text-muted-foreground" aria-hidden />
      <p className="font-medium">{title}</p>
      <p className="max-w-sm text-sm text-muted-foreground">{text}</p>
      {children && <div className="mt-2">{children}</div>}
    </div>
  )
}

export function Field({ label, hint, children, id }: { label: string; hint?: ReactNode; children: ReactNode; id?: string }) {
  return (
    <div className="grid content-start gap-2">
      <Label htmlFor={id}>{label}</Label>
      {children}
      {hint && <p className="text-xs text-muted-foreground">{hint}</p>}
    </div>
  )
}

export function PasswordField({ value, onChange, label = "Password" }: { value: string; onChange: (v: string) => void; label?: string }) {
  return (
    <Field label={label} id="new-password" hint="At least 12 characters. Copy it now: the panel does not show it again.">
      <div className="flex gap-2">
        <Input id="new-password" className="font-mono" value={value} onChange={(e) => onChange(e.target.value)} autoComplete="off" required minLength={12} />
        <Button type="button" variant="outline" onClick={() => onChange(newPassword())}>Generate</Button>
        <CopyButton text={value} />
      </div>
    </Field>
  )
}

export function CopyButton({ text }: { text: string }) {
  return (
    <Button type="button" variant="outline" size="icon" aria-label="Copy" onClick={() => navigator.clipboard.writeText(text).then(() => toast.success("Copied"), () => toast.error("Could not copy"))}>
      <Copy />
    </Button>
  )
}

export const CopyLine = ({ label, value }: { label: string; value: string }) => (
  <div className="flex min-w-0 items-center gap-2">
    <span className="w-24 shrink-0 text-sm text-muted-foreground">{label}</span>
    <code className="min-w-0 flex-1 overflow-x-auto rounded-md bg-muted px-2 py-1.5 font-mono text-xs whitespace-nowrap">{value}</code>
    <CopyButton text={value} />
  </div>
)

/** A dialog with a form. `submit` closes it by calling `close`. */
export function FormDialog({ trigger, title, text, submit, busy, action, children, open, setOpen, wide }: {
  trigger?: ReactNode; title: string; text?: ReactNode; submit: (close: () => void) => void; busy: boolean; action: string
  children: ReactNode; open?: boolean; setOpen?: (o: boolean) => void; wide?: boolean
}) {
  const [own, setOwn] = useState(false)
  const set = setOpen ?? setOwn
  return (
    <Dialog open={open ?? own} onOpenChange={(o) => !busy && set(o)}>
      {trigger && <DialogTrigger asChild>{trigger}</DialogTrigger>}
      <DialogContent className={cn("max-h-[90vh] overflow-y-auto", wide && "sm:max-w-2xl")}>
        <form className="grid gap-5" onSubmit={(e) => { e.preventDefault(); submit(() => set(false)) }}>
          <DialogHeader>
            <DialogTitle>{title}</DialogTitle>
            <DialogDescription>{text}</DialogDescription>
          </DialogHeader>
          {children}
          <DialogFooter>
            <Button type="submit" disabled={busy}>{busy ? "Working…" : action}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

/** Deleting asks for the name, because it cannot be undone. */
export function ConfirmDelete({ trigger, what, name, text, run, busy }: { trigger: ReactNode; what: string; name: string; text: string; busy: boolean; run: (close: () => void) => void }) {
  const [typed, setTyped] = useState("")
  return (
    <Dialog onOpenChange={() => setTyped("")}>
      <DialogTrigger asChild>{trigger}</DialogTrigger>
      <DialogContent>
        <form className="grid gap-5" onSubmit={(e) => { e.preventDefault(); if (typed === name) run(() => undefined) }}>
          <DialogHeader>
            <DialogTitle>Delete {what}</DialogTitle>
            <DialogDescription>{text} This cannot be undone.</DialogDescription>
          </DialogHeader>
          <Field label={`Type ${name} to confirm`} id="confirm-name"><Input id="confirm-name" value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" /></Field>
          <DialogFooter><Button variant="destructive" type="submit" disabled={typed !== name || busy}>{busy ? "Deleting…" : "Delete"}</Button></DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
