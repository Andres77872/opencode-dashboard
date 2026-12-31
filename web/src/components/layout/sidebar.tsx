/* Vael sidebar — constellation logo + Vael wordmark, nav rail, live status footer.
   Desktop: fixed 232px rail. Mobile: slide-over drawer (via sidebar-context). */
import { useEffect, useRef } from 'react'
import { NavLink, useLocation } from 'react-router-dom'
import type { CSSProperties } from 'react'
import { navItems } from './nav-items'
import { Icon } from '../vael/icon'
import { useEscapeKey, useFocusTrap } from '../vael/overlay'
import { useDashboardContext } from './dashboard-context'
import { NAV_DRAWER_ID, useSidebar } from './sidebar-context'
import { QuotaSection } from './quota-section'
import { UpdatedLabel } from './updated-label'
import { Switch } from '../vael/forms'
import { AUTO_REFRESH_INTERVAL_MS } from '../../lib/auto-refresh'
import { globalSearch } from '../../lib/global-params'

const REFRESH_SECONDS = AUTO_REFRESH_INTERVAL_MS / 1000

const Logo = () => (
  <svg width="26" height="26" viewBox="0 0 40 40" fill="none">
    <path d="M9 9.5 L20 30 L31 9.5" stroke="#4d9fff" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" opacity="0.55" />
    <circle cx="9" cy="9.5" r="3" fill="#8fc1ff" />
    <circle cx="20" cy="30" r="3.4" fill="#4d9fff" />
    <circle cx="31" cy="9.5" r="3" fill="#8fc1ff" />
    <circle cx="29.5" cy="20" r="1.4" fill="#aab3c0" opacity="0.7" />
  </svg>
)

function navItemStyle(isActive: boolean): CSSProperties {
  return {
    position: 'relative',
    display: 'flex',
    alignItems: 'center',
    gap: 10,
    width: '100%',
    height: 34,
    padding: '0 11px',
    borderRadius: 'var(--radius-md)',
    background: isActive ? 'var(--accent-soft)' : 'transparent',
    color: isActive ? 'var(--fg-primary)' : 'var(--fg-secondary)',
    font: `${isActive ? 600 : 500} 13px/1 var(--font-ui)`,
    cursor: 'pointer',
    textAlign: 'left',
    transition: 'background var(--dur-fast)',
  }
}

function NavList({ search, onNavigate }: { search: string; onNavigate?: () => void }) {
  return (
    <nav aria-label="Main" style={{ padding: '10px', flex: 1, display: 'flex', flexDirection: 'column', gap: 1, overflowY: 'auto', minHeight: 96 }}>
      <div aria-hidden="true" style={{ font: '600 10px/1 var(--font-ui)', letterSpacing: '0.08em', textTransform: 'uppercase', color: 'var(--fg-faint)', padding: '8px 11px 6px' }}>Analyze</div>
      {navItems.map((item) => (
        <NavLink
          key={item.href}
          to={{ pathname: item.href, search }}
          onClick={onNavigate}
          style={({ isActive }) => navItemStyle(isActive)}
        >
          {({ isActive }) => (
            <>
              {isActive && <span style={{ position: 'absolute', left: -1, top: 8, bottom: 8, width: 3, borderRadius: 2, background: 'var(--accent)' }} />}
              <Icon name={item.icon} size={18} color={isActive ? 'var(--accent)' : 'var(--fg-muted)'} />
              <span style={{ flex: 1 }}>{item.label}</span>
            </>
          )}
        </NavLink>
      ))}
    </nav>
  )
}

function StatusFooter() {
  const { autoRefresh, lastUpdatedAt, isRefreshing, requestRefresh } = useDashboardContext()
  const status = isRefreshing ? 'Refreshing…' : lastUpdatedAt ? <>Updated <UpdatedLabel /></> : 'No usage loaded yet'
  return (
    <div style={{ padding: 10, borderTop: '1px solid var(--border-subtle)', flexShrink: 0 }}>
      <button
        type="button"
        className="vael-nav-status"
        onClick={requestRefresh}
        aria-label="Refresh data"
      >
        <span aria-hidden="true" style={{ width: 8, height: 8, borderRadius: '50%', background: 'var(--success)', boxShadow: 'var(--glow-success)', flexShrink: 0 }} />
        <div style={{ flex: 1, minWidth: 0 }}>
          <div style={{ font: '600 12px/1.2 var(--font-ui)', color: 'var(--fg-primary)' }}>Local data</div>
          <div style={{ font: '400 11px/1 var(--font-mono)', color: 'var(--fg-muted)', marginTop: 3, whiteSpace: 'nowrap', overflow: 'hidden', textOverflow: 'ellipsis' }}>{status}</div>
        </div>
        <Icon name="refresh" size={14} color="var(--fg-muted)" style={isRefreshing ? { animation: 'vael-spin 0.9s linear infinite' } : undefined} />
      </button>
      {autoRefresh && (
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, padding: '9px 3px 0 11px' }}>
          <span aria-hidden="true" style={{ font: '400 12px/1.2 var(--font-ui)', color: 'var(--fg-secondary)' }}>Refresh every {REFRESH_SECONDS}s</span>
          <Switch checked={autoRefresh.enabled} onChange={autoRefresh.setEnabled} label={`Refresh every ${REFRESH_SECONDS} seconds while the page is open`} />
        </div>
      )}
    </div>
  )
}

const BrandRow = () => (
  <div style={{ height: 'var(--topbar-height)', display: 'flex', alignItems: 'center', gap: 9, padding: '0 16px', borderBottom: '1px solid var(--border-subtle)', flexShrink: 0 }}>
    <Logo />
    <span style={{ font: '700 18px/1 var(--font-ui)', letterSpacing: '-0.02em', color: 'var(--fg-primary)' }}>Vael</span>
  </div>
)

export function Sidebar() {
  const { mobileOpen, closeMobile } = useSidebar()
  const search = globalSearch(useLocation().search)
  const drawerRef = useRef<HTMLElement>(null)

  useEffect(() => {
    if (!mobileOpen) return
    document.body.style.overflow = 'hidden'
    return () => {
      document.body.style.overflow = ''
    }
  }, [mobileOpen])

  // The drawer is a modal: Escape closes it (topmost overlay only), focus
  // moves in, Tab stays inside, and focus returns to the menu button after.
  useEscapeKey(mobileOpen, closeMobile)
  useFocusTrap(mobileOpen, drawerRef)

  return (
    <>
      {/* Desktop rail */}
      <aside
        className="hidden xl:flex"
        style={{ width: 'var(--rail-width)', flexShrink: 0, background: 'var(--ink-850)', borderRight: '1px solid var(--border-default)', flexDirection: 'column', height: '100%' }}
      >
        <BrandRow />
        <NavList search={search} />
        <QuotaSection />
        <StatusFooter />
      </aside>

      {/* Mobile drawer */}
      {mobileOpen && (
        <div className="xl:hidden" style={{ position: 'fixed', inset: 0, zIndex: 'var(--z-nav-drawer)' }}>
          {/* Decorative scrim: clicking it closes the drawer, but Escape and
              the nav links cover that for the keyboard, so it is not exposed. */}
          <div aria-hidden="true" onClick={closeMobile} style={{ position: 'absolute', inset: 0, background: 'var(--scrim)', animation: 'vael-fade-in var(--dur-base) var(--ease-out)' }} />
          <aside
            ref={drawerRef}
            id={NAV_DRAWER_ID}
            role="dialog"
            aria-modal="true"
            aria-label="Main navigation"
            tabIndex={-1}
            style={{
              outline: 'none',
              position: 'absolute',
              left: 0,
              top: 0,
              height: '100%',
              width: 'var(--rail-width)',
              maxWidth: 'calc(100vw - 56px)',
              background: 'var(--ink-850)',
              borderRight: '1px solid var(--border-default)',
              display: 'flex',
              flexDirection: 'column',
              boxShadow: 'var(--shadow-xl)',
              animation: 'vael-slide-in-left var(--dur-base) var(--ease-out)',
            }}
          >
            <BrandRow />
            <NavList search={search} onNavigate={closeMobile} />
            <QuotaSection />
            <StatusFooter />
          </aside>
        </div>
      )}
    </>
  )
}
