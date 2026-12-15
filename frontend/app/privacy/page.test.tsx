import { describe, it, expect } from 'vitest'
import { render, screen } from '@testing-library/react'
import { CURRENT_PRIVACY_VERSION } from '@/lib/legal'
import { formatInTimezone } from '@/lib/utils/timeUtils'
import PrivacyPolicyPage from './page'

// The version every sign-up records stands for the text this page shows, so
// the page's effective date is the pinned privacy version.
function longDate(isoDate: string): string {
  return formatInTimezone(`${isoDate}T00:00:00Z`, 'UTC', {
    month: 'long',
    day: 'numeric',
    year: 'numeric',
  })
}

describe('PrivacyPolicyPage (app/privacy)', () => {
  it('shows the pinned privacy version as its effective date', () => {
    render(<PrivacyPolicyPage />)
    expect(
      screen.getByText(`Effective: ${longDate(CURRENT_PRIVACY_VERSION)}`, {
        exact: false,
      })
    ).toBeInTheDocument()
  })

  it('dates its last change and keeps the effective date', () => {
    render(<PrivacyPolicyPage />)
    expect(longDate(CURRENT_PRIVACY_VERSION)).toBe('October 24, 2026')
    expect(
      screen.getByText('Last Updated: December 15, 2026 | Effective: October 24, 2026')
    ).toBeInTheDocument()
  })

  it('says in section 4.6 what a Discord notice contains', () => {
    render(<PrivacyPolicyPage />)
    const heading = screen.getByRole('heading', { name: '4.6 Discord Notifications' })
    expect(heading.nextElementSibling?.textContent).toBe(
      'I use a Discord webhook to send myself notices about new accounts, show submissions, reports and new venues. A notice contains internal ID numbers and what was submitted (show, venue or report details). It does not contain the name or email address on your account.'
    )
  })

  it('names the date of birth, its purpose and that it is never shown', () => {
    render(<PrivacyPolicyPage />)
    const item = screen.getByText('Date of Birth:').closest('li')
    expect(item).toHaveTextContent(
      'Date of Birth: Asked for when you create an account and used only to confirm you are at least 16. It is stored with your account, never shown on your profile or to other users, and included when you export your data.'
    )
  })
})
