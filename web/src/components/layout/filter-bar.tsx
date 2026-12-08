/* Vael filter bar — global time-range + data-source pickers. Fixed flex item
   below the TopBar; the pickers' panels are portalled, so nothing here clips
   them. Config has no period, and only its per-source sections have a source:
   the other two say so here instead of offering a picker that changes nothing. */
import { useLocation } from 'react-router-dom'
import { PeriodPicker } from './period-picker'
import { SourcePicker } from '../source/source-picker'
import { usePeriodControls } from '../../lib/use-period-controls'
import { configSectionFromHash, configSectionUsesSource } from '../../lib/config-sections'

export function FilterBar() {
  const { pathname, hash } = useLocation()
  const isConfig = pathname.startsWith('/config')
  const sourceApplies = !isConfig || configSectionUsesSource(configSectionFromHash(hash))
  // Reset URL-driven pagination when the range changes (no-op for views without ?page=).
  const { pickerProps } = usePeriodControls({
    mutateUrl: (params) => {
      if (params.has('page')) params.set('page', '1')
    },
  })

  return (
    <div
      className="vael-bar"
      style={{
        height: 'var(--filterbar-height)',
        flexShrink: 0,
        display: 'flex',
        alignItems: 'center',
        gap: 8,
        minWidth: 0,
        borderBottom: '1px solid var(--border-default)',
        background: 'var(--ink-850)',
        position: 'relative',
        zIndex: 'var(--z-filterbar)',
      }}
    >
      {!isConfig && <PeriodPicker {...pickerProps} />}
      {sourceApplies ? (
        <SourcePicker />
      ) : (
        // The bar keeps its height, so the tab row below does not jump when
        // moving between sections with and without a picker.
        <span style={{ font: '400 12.5px/1.3 var(--font-ui)', color: 'var(--fg-muted)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
          Applies to the whole dashboard, not to one source.
        </span>
      )}
    </div>
  )
}
