import assert from 'node:assert/strict'
import test from 'node:test'
import {
  CONFIG_SECTION_ORDER,
  configPanelId,
  configSectionFromHash,
  configSectionUsesSource,
} from './config-sections.ts'

test('a hash selects its section and anything else falls back to the first', () => {
  assert.equal(configSectionFromHash('#assistant-providers'), 'assistant-providers')
  assert.equal(configSectionFromHash('pricing-aliases'), 'pricing-aliases')
  assert.equal(configSectionFromHash(''), 'data-sources')
  assert.equal(configSectionFromHash('#'), 'data-sources')
  assert.equal(configSectionFromHash('#nope'), 'data-sources')
})

test('only the per-source sections ask for a source', () => {
  assert.deepEqual(
    CONFIG_SECTION_ORDER.filter(configSectionUsesSource),
    ['source-config', 'pricing-aliases'],
  )
})

test('no panel id equals a section hash, so a deep link never anchor-scrolls', () => {
  for (const section of CONFIG_SECTION_ORDER) {
    assert.notEqual(configPanelId(section), section)
    assert.equal(CONFIG_SECTION_ORDER.includes(configPanelId(section) as never), false)
  }
})
