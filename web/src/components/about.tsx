// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

import { Info } from "lucide-react"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle, DialogTrigger } from "@/components/ui/dialog"
import { SidebarMenuButton } from "@/components/ui/sidebar"
import { brand } from "@/lib/brand"

const link = "underline underline-offset-4 hover:text-foreground"
const Out = ({ to, children }: { to: string; children: string }) => <a href={to} target="_blank" rel="noreferrer" className={link}>{children}</a>

// The one-line credit on the sign-in page.
export const Credit = () => <p className="text-center text-xs text-muted-foreground">{brand.name}, created by <Out to={brand.creatorUrl}>{brand.creator}</Out>. <Out to={brand.source}>Source code</Out></p>

// The panel's legal notice. The AGPL and NOTICE ask changed versions to keep it.
export function About() {
  return (
    <Dialog>
      <DialogTrigger asChild><SidebarMenuButton><Info />About</SidebarMenuButton></DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{brand.fullName}</DialogTitle>
          <DialogDescription>Created by <Out to={brand.creatorUrl}>{brand.creator}</Out></DialogDescription>
        </DialogHeader>
        <div className="grid gap-3 text-sm text-muted-foreground">
          <p>Copyright © 2026 {brand.creator} and contributors.</p>
          <p>This is free software. You may use, change and share it under the <Out to="/license.txt">GNU Affero General Public License, version 3</Out>, with the credit terms in the <Out to="/notice.txt">notice</Out>. It comes with no warranty.</p>
          <p><Out to={brand.source}>Source code</Out> · <Out to="/third-party.txt">Other people's software inside</Out></p>
        </div>
      </DialogContent>
    </Dialog>
  )
}
