import { WalletButton } from '../wallet/WalletButton'

// ---------------------------------------------------------------------------
// Component
// ---------------------------------------------------------------------------

export function Header() {
  return (
    <header className="header">
      <div className="header__left">
        <a href="/" className="header__logo">
          DEX<span className="header__logo-accent">_Term</span>
        </a>
        <nav className="header__nav" aria-label="Main navigation">
          <a href="/" className="header__link header__link--active">
            Dashboard
          </a>
          <a href="/swap" className="header__link">
            Swap
          </a>
          <a href="/portfolio" className="header__link">
            Portfolio
          </a>
          <a href="/keeper" className="header__link">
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
