import { describe, it, expect, afterEach } from 'vitest'
import { keepFocusTakenElsewhere } from './closeAutoFocus'

const closeAutoFocusEvent = () => new Event('closeAutoFocus', { cancelable: true })

afterEach(() => {
  document.body.replaceChildren()
})

describe('keepFocusTakenElsewhere', () => {
  it('lets the surface hand focus back when nothing holds it', () => {
    const event = closeAutoFocusEvent()
    keepFocusTakenElsewhere(event)
    expect(document.activeElement).toBe(document.body)
    expect(event.defaultPrevented).toBe(false)
  })

  it('holds the hand-back when something has taken focus', () => {
    const destination = document.createElement('div')
    destination.tabIndex = -1
    document.body.append(destination)
    destination.focus()

    const event = closeAutoFocusEvent()
    keepFocusTakenElsewhere(event)
    expect(event.defaultPrevented).toBe(true)
  })
})
