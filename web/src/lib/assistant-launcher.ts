/**
 * Where the assistant's launcher is rendered. The top bar owns the element;
 * the assistant, which loads lazily after the first view, portals its button
 * into it. Sharing only an id keeps the top bar free of the assistant's code
 * and state.
 */
export const ASSISTANT_LAUNCHER_SLOT_ID = 'analytics-assistant-launcher-slot'
