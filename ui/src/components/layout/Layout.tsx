import type { ReactNode } from 'react'
import { Header } from './Header'

// ---------------------------------------------------------------------------
// Component
// ---------------------------------------------------------------------------

interface LayoutProps {
  children: ReactNode
}

export function Layout({ children }: LayoutProps) {
  return (
    <div className="app-layout">
      <Header />
      <main className="app-main">{children}</main>
    </div>
  )
}
