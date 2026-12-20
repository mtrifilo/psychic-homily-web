import { describe, expect, it } from 'vitest'

import { escapeHtml } from './escapeHtml'
import { parsedAsHtml } from './test-helpers'

describe('escapeHtml', () => {
  it('turns each of the five metacharacters into its entity', () => {
    expect(escapeHtml(`& < > " '`)).toBe('&amp; &lt; &gt; &quot; &#39;')
  })

  it('leaves a plain name unchanged', () => {
    expect(escapeHtml('Matador Records')).toBe('Matador Records')
  })

  it.each([
    '<img src=x onerror=alert(1)>',
    'Belle & Sebastian',
    'She&#x27;s Green',
    'The Carlile Family&nbsp;Band',
    `"Weird Al" Yankovic's <u>tip</u> test`,
  ])('reads back as exactly %s when parsed as HTML, with no elements', name => {
    expect(parsedAsHtml(escapeHtml(name))).toEqual({ text: name, elements: 0 })
  })
})
