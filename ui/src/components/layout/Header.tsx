import { WalletButton } from '../wallet/WalletButton'

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

interface HeaderProps {
  onNavigate: (page: 'dashboard' | 'swap' | 'keeper') => void
  currentPage: 'dashboard' | 'swap' | 'keeper'
}

// ---------------------------------------------------------------------------
// Component
// ---------------------------------------------------------------------------

export function Header({ onNavigate, currentPage }: HeaderProps) {
  return (
    <header className="header">
      <div className="header__left">
        <a
          href="#"
          className="header__logo"
          onClick={(e) => {
            e.preventDefault()
            onNavigate('dashboard')
          }}
        >
          DEX<span className="header__logo-accent">_Term</span>
        </a>
        <nav className="header__nav" aria-label="Main navigation">
          <a
            href="#"
            className={`header__link ${currentPage === 'dashboard' ? 'header__link--active' : ''}`}
            onClick={(e) => {
              e.preventDefault()
              onNavigate('dashboard')
            }}
          >
            Dashboard
          </a>
          <a
            href="#swap"
            className={`header__link ${currentPage === 'swap' ? 'header__link--active' : ''}`}
            onClick={(e) => {
              e.preventDefault()
              onNavigate('swap')
            }}
          >
            Swap
          </a>
          <a
            href="#keeper"
            className={`header__link ${currentPage === 'keeper' ? 'header__link--active' : ''}`}
            onClick={(e) => {
              e.preventDefault()
              onNavigate('keeper')
            }}
          >
            Keeper Status
          </a>
        </nav>
      </div>
      <div className="header__right">
        <WalletButton />
      </div>
    </header>
  )
}
