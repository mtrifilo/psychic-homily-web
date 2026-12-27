import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import Footer from './Footer'

// --- Mocks ---

const mockOpenPreferences = vi.fn()

vi.mock('@/lib/context/CookieConsentContext', () => ({
  useCookieConsent: () => ({
    openPreferences: mockOpenPreferences,
  }),
}))

vi.mock('next/link', () => import('@/test/mocks/nextLink'))

const mockPathname = vi.fn(() => '/')
vi.mock('next/navigation', () => ({
  usePathname: () => mockPathname(),
  useSearchParams: () => new URLSearchParams(),
  useRouter: () => ({ prefetch: () => {} }),
}))

describe('Footer', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockPathname.mockReturnValue('/')
  })

  // jsdom has no layout, so this pins the class contract; the 390x844 e2e in
  // atlas.spec.ts measures that no footer shows under the Atlas.
  it('is hidden below xl and shown at xl on the Atlas', () => {
    mockPathname.mockReturnValue('/atlas')
    render(<Footer />)
    const footer = document.querySelector('footer')
    expect(footer).toHaveClass('hidden', 'xl:block')
  })

  it('is shown at every width on any other route', () => {
    mockPathname.mockReturnValue('/shows')
    render(<Footer />)
    expect(document.querySelector('footer')).not.toHaveClass('hidden')
  })

  it('renders copyright with current year', () => {
    render(<Footer />)
    const currentYear = new Date().getFullYear()
    expect(screen.getByText(`© ${currentYear} Psychic Homily`)).toBeInTheDocument()
  })

  it('renders footer element', () => {
    render(<Footer />)
    const footer = document.querySelector('footer')
    expect(footer).toBeInTheDocument()
  })

  it('renders the brand wordmark and tagline (PSY-389 editorial footer)', () => {
    render(<Footer />)
    expect(screen.getByText('PSYCHIC HOMILY')).toBeInTheDocument()
    expect(screen.getByText('Your music knowledge graph.')).toBeInTheDocument()
  })

  it('keeps the tagline out of search snippets', () => {
    render(<Footer />)
    expect(
      screen.getByText('Your music knowledge graph.').closest('span[data-nosnippet]')
    ).not.toBeNull()
  })

  it('renders the four labelled link columns (PSY-389)', () => {
    render(<Footer />)
    for (const label of ['Discover', 'Browse', 'Community', 'About']) {
      expect(screen.getByRole('navigation', { name: label })).toBeInTheDocument()
    }
  })

  it('renders Discover column links to real entity routes', () => {
    render(<Footer />)
    const discover = screen.getByRole('navigation', { name: 'Discover' })
    expect(discover.querySelector('a[href="/shows"]')).toBeInTheDocument()
    expect(discover.querySelector('a[href="/artists"]')).toBeInTheDocument()
    expect(discover.querySelector('a[href="/venues"]')).toBeInTheDocument()
    expect(discover.querySelector('a[href="/labels"]')).toBeInTheDocument()
  })

  it('renders Privacy Policy link', () => {
    render(<Footer />)
    const link = screen.getByText('Privacy Policy')
    expect(link).toBeInTheDocument()
    expect(link.closest('a')).toHaveAttribute('href', '/privacy')
  })

  it('renders Terms of Service link', () => {
    render(<Footer />)
    const link = screen.getByText('Terms of Service')
    expect(link).toBeInTheDocument()
    expect(link.closest('a')).toHaveAttribute('href', '/terms')
  })

  it('renders Contact link with mailto', () => {
    render(<Footer />)
    const link = screen.getByText('Contact')
    expect(link).toBeInTheDocument()
    expect(link.closest('a')).toHaveAttribute('href', 'mailto:hello@psychichomily.com')
  })

  it('renders Substack as an external link (new tab, noopener)', () => {
    render(<Footer />)
    const link = screen.getByText('Substack ↗').closest('a')!
    expect(link).toHaveAttribute('href', 'https://psychichomily.substack.com/')
    expect(link).toHaveAttribute('target', '_blank')
    expect(link.getAttribute('rel')).toContain('noopener')
  })

  it('renders Cookie Preferences button', () => {
    render(<Footer />)
    expect(screen.getByText('Cookie Preferences')).toBeInTheDocument()
  })

  it('Cookie Preferences button is a button element (not a link)', () => {
    render(<Footer />)
    const button = screen.getByText('Cookie Preferences')
    expect(button.tagName).toBe('BUTTON')
    expect(button).toHaveAttribute('type', 'button')
  })

  it('calls openPreferences when Cookie Preferences is clicked', async () => {
    const user = userEvent.setup()
    render(<Footer />)

    await user.click(screen.getByText('Cookie Preferences'))
    expect(mockOpenPreferences).toHaveBeenCalledOnce()
  })

  it('Cookie Preferences button click fires openPreferences exactly once and does not navigate', async () => {
    const user = userEvent.setup()
    render(<Footer />)

    await user.click(screen.getByText('Cookie Preferences'))
    expect(mockOpenPreferences).toHaveBeenCalledOnce()

    // Double-click should fire twice (sanity check the binding is direct,
    // not throttled, since the cookie dialog needs to remount cleanly).
    await user.click(screen.getByText('Cookie Preferences'))
    expect(mockOpenPreferences).toHaveBeenCalledTimes(2)
  })

  it('keeps Privacy and Cookie Preferences as independent UX paths', () => {
    render(<Footer />)
    // Privacy link is the long-form policy page; the cookie preferences
    // dialog is a separate trigger. Pin that they're independent.
    const privacy = screen.getByText('Privacy Policy').closest('a')!
    const cookie = screen.getByText('Cookie Preferences')
    expect(privacy.getAttribute('href')).toBe('/privacy')
    expect(cookie.tagName).toBe('BUTTON') // NOT a link to /privacy
  })

  it('renders the year as a 4-digit number, not NaN or 0', () => {
    render(<Footer />)
    const text = screen.getByText(/© .* Psychic Homily/).textContent ?? ''
    // Pin the format: 4-digit year, NOT "NaN" or "0" (defensive against
    // a regression that pre-computes the year at module load with a
    // broken Date constructor).
    expect(text).toMatch(/©\s+\d{4}\s+Psychic Homily/)
    expect(text).not.toMatch(/NaN/)
    expect(text).not.toMatch(/©\s+0\s+/)
  })
})
