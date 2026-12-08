import { useEffect, useRef, useState, type FormEvent } from 'react'
import { Icon } from '../vael/icon'
import { MAX_SESSION_TITLE_LENGTH, normalizeSessionTitle } from '../../lib/assistant-sessions'

/**
 * Inline title editor for a saved conversation. Enter or the check saves,
 * Escape or the cross cancels; the field stays open with the reason when the
 * server refuses the new title.
 */
export function AssistantRenameField({
  title,
  onSubmit,
  onCancel,
}: {
  title: string
  /** Resolves to an error message, or null once the title is stored. */
  onSubmit: (title: string) => Promise<string | null>
  onCancel: () => void
}) {
  const [value, setValue] = useState(title)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const inputRef = useRef<HTMLInputElement>(null)
  const mountedRef = useRef(true)

  useEffect(() => {
    mountedRef.current = true
    const input = inputRef.current
    input?.focus()
    input?.select()
    return () => {
      mountedRef.current = false
    }
  }, [])

  const normalized = normalizeSessionTitle(value)

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (saving) return
    if (!normalized) {
      setError('Give the conversation a name.')
      return
    }
    if (normalized === title) {
      onCancel()
      return
    }
    setSaving(true)
    setError(null)
    void onSubmit(normalized).then((failure) => {
      if (!mountedRef.current) return
      setSaving(false)
      if (failure) setError(failure)
      else onCancel()
    })
  }

  return (
    <form className="analytics-assistant-rename" onSubmit={submit}>
      <div className="analytics-assistant-rename-row">
        <input
          ref={inputRef}
          type="text"
          value={value}
          maxLength={MAX_SESSION_TITLE_LENGTH * 2}
          aria-label="Conversation name"
          aria-invalid={error ? true : undefined}
          disabled={saving}
          onChange={(event) => {
            setValue(event.target.value)
            setError(null)
          }}
          onKeyDown={(event) => {
            if (event.key !== 'Escape') return
            // Consumed here so the press cancels the rename and nothing above it.
            event.preventDefault()
            event.stopPropagation()
            onCancel()
          }}
        />
        <button type="submit" aria-label="Save name" title="Save name" disabled={saving}>
          <Icon name="check" size={14} />
        </button>
        <button type="button" aria-label="Cancel rename" title="Cancel" disabled={saving} onClick={onCancel}>
          <Icon name="x" size={14} />
        </button>
      </div>
      {error && <p role="alert">{error}</p>}
    </form>
  )
}
