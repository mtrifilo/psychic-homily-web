import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { visitorActionAttr } from '@/lib/analytics/visitorActions'
import VisitorActionLinks from './VisitorActionLinks'

const sendBeacon = vi.fn()

/** The action each beacon named, in order. */
const counted = () =>
  sendBeacon.mock.calls.map(([url]) => new URL(url).searchParams.get('action'))

beforeEach(() => {
  sendBeacon.mockReset().mockReturnValue(true)
  Object.defineProperty(navigator, 'sendBeacon', {
    value: sendBeacon,
    configurable: true,
    writable: true,
  })
})

function renderLink(link: React.ReactElement) {
  // jsdom cannot navigate, so the page's own handler stops each link; it also
  // stops propagation, which must not hide the click from the counter.
  render(
    <>
      <VisitorActionLinks />
      <div
        onClick={event => {
          event.preventDefault()
          event.stopPropagation()
        }}
      >
        {link}
      </div>
    </>
  )
  return screen.getByText('label')
}

describe('VisitorActionLinks', () => {
  it('counts a marked link once per click, from anything inside it', () => {
    const label = renderLink(
      <a href="https://tix.example/1" {...visitorActionAttr('ticket_click')}>
        <span>label</span>
      </a>
    )
    fireEvent.click(label)
    expect(counted()).toEqual(['ticket_click'])
  })

  it('counts a middle click and not a right click', () => {
    const label = renderLink(
      <a href="https://tix.example/1" {...visitorActionAttr('ticket_click')}>
        label
      </a>
    )
    fireEvent(label, new MouseEvent('auxclick', { bubbles: true, button: 2 }))
    expect(counted()).toEqual([])
    fireEvent(label, new MouseEvent('auxclick', { bubbles: true, button: 1 }))
    expect(counted()).toEqual(['ticket_click'])
  })

  it.each([
    ['https://someband.bandcamp.com/album/x', ['listen_link_click']],
    ['https://open.spotify.com/artist/1', ['listen_link_click']],
    ['https://notbandcamp.com/x', []],
    ['https://bandcamp.com/privacy', []],
    ['https://www.spotify.com/legal/privacy-policy/', []],
    ['https://www.instagram.com/someband', []],
    ['/artists/someband', []],
  ])('an unmarked link to %s counts %j', (href, actions) => {
    fireEvent.click(renderLink(<a href={href}>label</a>))
    expect(counted()).toEqual(actions)
  })

  it('counts a ticket sold on Bandcamp as a ticket click only', () => {
    const label = renderLink(
      <a
        href="https://someband.bandcamp.com/merch/ticket"
        {...visitorActionAttr('ticket_click')}
      >
        label
      </a>
    )
    fireEvent.click(label)
    expect(counted()).toEqual(['ticket_click'])
  })
})
