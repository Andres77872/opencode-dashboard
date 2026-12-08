import { useEffect, useRef, type HTMLAttributes, type Ref } from 'react'
import { Icon, type IconName } from '../vael/icon'
import { Popover } from '../vael/controls'
import { useCopyFeedback } from '../../lib/clipboard'
import { AssistantGlyph } from './assistant-glyph'
import { AssistantRenameField } from './assistant-rename-field'
import type { AssistantMode } from '../../lib/assistant-position'

function HeaderButton({
  label,
  icon,
  active,
  expanded,
  buttonRef,
  onClick,
}: {
  label: string
  icon: IconName
  active?: boolean
  expanded?: boolean
  buttonRef?: Ref<HTMLButtonElement>
  onClick: () => void
}) {
  return (
    <button
      ref={buttonRef}
      type="button"
      className={`analytics-assistant-header-button${active ? ' active' : ''}`}
      aria-label={label}
      aria-pressed={active}
      aria-expanded={expanded}
      aria-haspopup={expanded === undefined ? undefined : 'menu'}
      title={label}
      onClick={onClick}
    >
      <Icon name={icon} size={16} />
    </button>
  )
}

function MenuAction({ icon, children, onClick }: { icon: IconName; children: string; onClick: () => void }) {
  return (
    <button type="button" role="menuitem" className="analytics-assistant-menu-item" onClick={onClick}>
      <Icon name={icon} size={14} />
      <span>{children}</span>
    </button>
  )
}

export interface AssistantHeaderProps {
  titleId: string
  /** The open conversation's name, or null for one that has not been saved yet. */
  sessionTitle: string | null
  /** What the conversation has cost so far, when the provider reports it. */
  usage: string
  /** How the panel is shown; null while it is a phone sheet, which has no alternative. */
  mode: AssistantMode | null
  canDock: boolean
  onToggleMode: () => void
  hasMessages: boolean
  onNewChat: () => void
  historyAvailable: boolean
  historyOpen: boolean
  onToggleHistory: () => void
  /** Assembled on demand: the whole transcript as Markdown. */
  transcript: () => string
  renaming: boolean
  onStartRename?: () => void
  onRename: (title: string) => Promise<string | null>
  onCancelRename: () => void
  onResetPosition?: () => void
  onOpenSettings: () => void
  onClose: () => void
  /** Pointer and key handlers that make the header the floating panel's drag handle. */
  dragHandlers?: HTMLAttributes<HTMLDivElement>
}

/**
 * The panel's title bar. Four controls stay visible — new chat, saved
 * conversations, dock/float, close — and the occasional ones sit behind "More",
 * so the conversation name is never squeezed out of its own header.
 */
export function AssistantHeader({
  titleId,
  sessionTitle,
  usage,
  mode,
  canDock,
  onToggleMode,
  hasMessages,
  onNewChat,
  historyAvailable,
  historyOpen,
  onToggleHistory,
  transcript,
  renaming,
  onStartRename,
  onRename,
  onCancelRename,
  onResetPosition,
  onOpenSettings,
  onClose,
  dragHandlers,
}: AssistantHeaderProps) {
  const { state: copyState, copy } = useCopyFeedback(1_400)
  const draggable = dragHandlers !== undefined

  // Renaming starts from the More menu and its field takes focus with it when
  // it closes, so hand focus back to the button the rename started from.
  const moreRef = useRef<HTMLButtonElement>(null)
  const wasRenamingRef = useRef(renaming)
  useEffect(() => {
    const ended = wasRenamingRef.current && !renaming
    wasRenamingRef.current = renaming
    if (!ended) return
    if (document.activeElement && document.activeElement !== document.body) return
    moreRef.current?.focus()
  }, [renaming])
  return (
    <div
      className={`analytics-assistant-header${draggable ? ' draggable' : ''}`}
      tabIndex={draggable ? 0 : undefined}
      aria-label={draggable ? 'Move the assistant with the arrow keys' : undefined}
      {...dragHandlers}
    >
      <AssistantGlyph size={18} />
      <div className="analytics-assistant-title-block">
        {renaming && sessionTitle !== null ? (
          <AssistantRenameField title={sessionTitle} onSubmit={onRename} onCancel={onCancelRename} />
        ) : (
          <>
            <strong id={titleId} title={sessionTitle ?? undefined}>{sessionTitle ?? 'Analytics assistant'}</strong>
            {usage && <span>{usage}</span>}
          </>
        )}
      </div>
      <div className="analytics-assistant-header-actions">
        {/* While the name is being edited it gets the whole bar; only Close stays. */}
        {!renaming && hasMessages && (
          <button
            type="button"
            className="analytics-assistant-new-chat"
            aria-label="New chat"
            title="Start a new conversation"
            onClick={onNewChat}
          >
            <Icon name="plus" size={15} />
            <span>New chat</span>
          </button>
        )}
        {!renaming && historyAvailable && (
          <HeaderButton
            label={historyOpen ? 'Back to the conversation' : 'Saved conversations'}
            icon="clock"
            active={historyOpen}
            onClick={onToggleHistory}
          />
        )}
        {!renaming && mode !== null && canDock && (
          <HeaderButton
            label={mode === 'docked' ? 'Float over the page' : 'Dock beside the page'}
            icon={mode === 'docked' ? 'picture-in-picture' : 'panel-right'}
            onClick={onToggleMode}
          />
        )}
        {!renaming && (
          <Popover
            portal
            align="right"
            width={232}
            closeOnClick={false}
            trigger={(open, toggle) => (
              <HeaderButton label="More actions" icon="more-horizontal" expanded={open} buttonRef={moreRef} onClick={toggle} />
            )}
          >
            {(close) => (
              <div role="menu" aria-label="More actions" className="analytics-assistant-menu">
                {hasMessages && (
                  // Stays open so the confirmation is seen where the click happened.
                  <MenuAction icon={copyState === 'copied' ? 'check' : 'copy'} onClick={() => copy(transcript)}>
                    {copyState === 'copied' ? 'Copied as Markdown' : copyState === 'failed' ? 'Copy failed' : 'Copy as Markdown'}
                  </MenuAction>
                )}
                {onStartRename && (
                  <MenuAction icon="pencil" onClick={() => { close(); onStartRename() }}>Rename conversation</MenuAction>
                )}
                {onResetPosition && (
                  <MenuAction icon="arrow-down-right" onClick={() => { close(); onResetPosition() }}>Move to the corner</MenuAction>
                )}
                <MenuAction icon="settings" onClick={() => { close(); onOpenSettings() }}>Providers and models</MenuAction>
              </div>
            )}
          </Popover>
        )}
        <HeaderButton label="Close the assistant" icon="x" onClick={onClose} />
      </div>
    </div>
  )
}
