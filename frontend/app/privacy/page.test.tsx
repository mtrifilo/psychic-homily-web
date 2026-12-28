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

  it('shows the Last Updated date of this revision beside the effective date', () => {
    render(<PrivacyPolicyPage />)
    expect(
      screen.getByText(
        `Last Updated: December 26, 2026 | Effective: ${longDate(CURRENT_PRIVACY_VERSION)}`
      )
    ).toBeInTheDocument()
  })

  it('says what a deleted account leaves behind, with a way to ask for more', () => {
    render(<PrivacyPolicyPage />)
    const link = screen.getByRole('link', { name: 'Email me' })
    expect(link).toHaveAttribute('href', 'mailto:hello@psychichomily.com')
    expect(link.closest('li')).toHaveTextContent(
      'After this grace period, your account and personal data are permanently deleted. Comments you posted stay on the site, shown as from a deleted account, and edits and other contributions stay without your name. Email me if you want your comments removed too.'
    )
  })

  it('names the label page among the uses of the approximate location', () => {
    render(<PrivacyPolicyPage />)
    expect(screen.getByText('Approximate Location:').closest('li')).toHaveTextContent(
      "to list shows near you first on a label's page when you have no favorite cities saved"
    )
    expect(screen.getByText('Personalization:').closest('li')).toHaveTextContent(
      "to list shows near you first on a label's page"
    )
  })

  it('names the Atlas among the pages and uses of the approximate location', () => {
    render(<PrivacyPolicyPage />)
    const location = screen.getByText('Approximate Location:').closest('li')
    expect(location).toHaveTextContent(
      "the knowledge-graph page, the Atlas, or a record label's page, the hosting platform (Vercel) infers"
    )
    expect(location).toHaveTextContent('to open the Atlas map near you')
    expect(screen.getByText('Personalization:').closest('li')).toHaveTextContent(
      'to open the Atlas map near you'
    )
  })

  it('says in section 4.6 what a Discord notice contains', () => {
    render(<PrivacyPolicyPage />)
    const heading = screen.getByRole('heading', { name: '4.6 Discord Notifications' })
    expect(heading.nextElementSibling?.textContent).toBe(
      "I use a Discord webhook to send myself notices about new accounts, show submissions, reports, new venues and errors the site runs into. A notice contains internal ID numbers and what was submitted (show, venue or report details). An error notice contains the error's ID in my error tracker, the part of the site it came from, its severity, how often it happened and a link to it in the tracker. It does not contain the name or email address on your account."
    )
  })

  it('says in section 2.3 what is kept about visits', () => {
    render(<PrivacyPolicyPage />)
    expect(screen.getByText('Account Activity:').closest('li')).toHaveTextContent(
      'Account Activity: When you are signed in, I record the dates you visit, one entry per day. I use this to understand how many accounts are active. It does not include which pages you viewed or where you were, and it is deleted with your account.'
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
