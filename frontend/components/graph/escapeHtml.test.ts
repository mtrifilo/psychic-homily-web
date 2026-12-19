import { describe, expect, it } from 'vitest'

import { escapeHtml } from './escapeHtml'

// What a browser shows once a string is written into the page as HTML, the way
// the graph library's hover tip writes it. A template parses inertly: nothing
// in it loads or runs.
function parsedAsHtml(html: string) {
  const template = document.createElement('template')
  template.innerHTML = html
  return { text: template.content.textContent, elements: template.content.children.length }
}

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
