/* The Config view's sections, shared with the filter bar: the bar offers the
   source picker only on the sections that are about one source. */

export type ConfigSection = 'data-sources' | 'source-config' | 'pricing-aliases' | 'assistant-providers'

export const CONFIG_SECTION_LABELS: Record<ConfigSection, string> = {
  'data-sources': 'Data sources',
  'source-config': 'Source config',
  'pricing-aliases': 'Pricing aliases',
  'assistant-providers': 'Assistant providers',
}

export const CONFIG_SECTION_ORDER = Object.keys(CONFIG_SECTION_LABELS) as ConfigSection[]
export const DEFAULT_CONFIG_SECTION: ConfigSection = 'data-sources'

// Sections that read from the source selected in the filter bar. The other
// two are about the dashboard as a whole: every source at once, or none.
const SOURCE_SCOPED: ReadonlySet<ConfigSection> = new Set(['source-config', 'pricing-aliases'])

/** The section a URL hash names; anything unknown (or no hash) is the default. */
export function configSectionFromHash(hash: string): ConfigSection {
  const value = hash.replace(/^#/, '')
  return (CONFIG_SECTION_ORDER as string[]).includes(value) ? (value as ConfigSection) : DEFAULT_CONFIG_SECTION
}

export function configSectionUsesSource(section: ConfigSection): boolean {
  return SOURCE_SCOPED.has(section)
}

/**
 * DOM id of a section's panel. Deliberately not the hash itself: an element
 * whose id equals the URL fragment is scrolled to by the browser, which pushed
 * the tab row out of view on every deep link to a section.
 */
export function configPanelId(section: ConfigSection): string {
  return `config-panel-${section}`
}
