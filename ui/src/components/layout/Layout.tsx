import type { ReactNode } from 'react'
import { Header } from './Header'

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

export type PageId = 'dashboard' | 'swap' | 'keeper'

interface LayoutProps {
  children: ReactNode
  onNavigate: (page: PageId) => void
  currentPage: PageId
}

// ---------------------------------------------------------------------------
// Component
// ---------------------------------------------------------------------------

export function Layout({ children, onNavigate, currentPage }: LayoutProps) {
  return (
    <div className="app-layout">
      <Header onNavigate={onNavigate} currentPage={currentPage} />
      <main className="app-main">{children}</main>
    </div>
  )
}
