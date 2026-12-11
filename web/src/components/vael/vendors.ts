import type { SourceID } from '../../types/api'

/**
 * Per-source ("vendor") presentation metadata: the monogram + brand accent used
 * by VendorChip, SourceStack, chart series, and legends. Brand colors come from
 * the --vendor-* tokens; the monogram text is rendered on a solid chip.
 */
export interface VendorMeta {
  id: SourceID
  name: string
  short: string
  mono: string
  color: string
}

export const VENDORS: Record<SourceID, VendorMeta> = {
 antigravity: {id:'antigravity', name:'Antigravity', short:'Antigravity', mono:'Ag',color:'var(--vendor-antigravity)'},
  opencode: { id: 'opencode', name: 'OpenCode', short: 'OpenCode', mono: 'oc', color: 'var(--vendor-opencode)' },
  claude_code: { id: 'claude_code', name: 'Claude Code', short: 'Claude', mono: 'C', color: 'var(--vendor-claude)' },
  codex: { id: 'codex', name: 'Codex', short: 'Codex', mono: 'Cx', color: 'var(--vendor-codex)' },
  kimi_code: { id: 'kimi_code', name: 'Kimi Code', short: 'Kimi', mono: 'K', color: 'var(--vendor-kimi)' },
  qwen_code: { id: 'qwen_code', name: 'Qwen Code', short: 'Qwen', mono: 'Q', color: 'var(--vendor-qwen)' },
  pi: { id: 'pi', name: 'Pi', short: 'Pi', mono: 'π', color: 'var(--vendor-pi)' },
}

export function vendorMeta(id?: SourceID): VendorMeta {
  return (id && VENDORS[id]) || VENDORS.opencode
}
