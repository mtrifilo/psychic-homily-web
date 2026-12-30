import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { SceneWindowActions } from './SceneWindowActions'

vi.mock('@/components/shared/FollowButton', () => import('@/test/mocks/followButton'))

describe('SceneWindowActions', () => {
  it('puts Follow before Share, both 44px tall on a phone and 32px from sm', () => {
    userEvent.setup() // brings the clipboard that Share needs to render
    render(
      <SceneWindowActions
        slug="chicago-il"
        city="Chicago"
        sceneName="Chicago, IL"
        sharePath="/scenes/chicago-il/2026-W53"
        shareLabel="Share this week"
      />
    )

    const buttons = screen.getAllByRole('button')
    expect(buttons.map((b) => b.getAttribute('aria-label') ?? b.textContent)).toEqual([
      'Follow Chicago',
      'Share this week',
    ])
    for (const button of buttons) expect(button).toHaveClass('h-11', 'sm:h-8')
  })
})
