// Copyright (C) 2026 Marwan Shokry
// SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { ThemeProvider } from "next-themes"
import { createRoot } from "react-dom/client"
import { BrowserRouter } from "react-router"
import { Toaster } from "@/components/ui/sonner"
import { TooltipProvider } from "@/components/ui/tooltip"
import { ApiError } from "@/lib/api"
import App from "./App"
import "./index.css"

const qc = new QueryClient({ defaultOptions: { queries: { staleTime: 5000, retry: (n, e) => n < 1 && !(e instanceof ApiError && e.status < 500) } } })
createRoot(document.getElementById("root")!).render(
  <ThemeProvider attribute="class" defaultTheme="system" enableSystem>
    <QueryClientProvider client={qc}>
      <TooltipProvider>
        <BrowserRouter><App /></BrowserRouter>
        <Toaster position="top-center" />
      </TooltipProvider>
    </QueryClientProvider>
  </ThemeProvider>,
)
