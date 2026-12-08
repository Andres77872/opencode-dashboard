import { Icon } from '../vael/icon'

/** The assistant's mark: a speech bubble with an accent spark. */
export function AssistantGlyph({ size = 20, plain = false }: { size?: number; plain?: boolean }) {
  return (
    <span className={`analytics-assistant-glyph${plain ? ' plain' : ''}`} aria-hidden="true">
      <Icon name="message-square" size={size} />
      <span className="analytics-assistant-glyph-spark" />
    </span>
  )
}
