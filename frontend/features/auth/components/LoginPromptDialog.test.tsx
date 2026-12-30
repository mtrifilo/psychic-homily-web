import { describe, it, expect, vi } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import { LoginPromptDialog } from './LoginPromptDialog'

describe('LoginPromptDialog', () => {
  // Each button goes where its label says: Create account to the href that
  // opens that tab, Sign in to the one that does not.
  it('puts each destination on the button that names it', () => {
    render(
      <LoginPromptDialog
        open
        onOpenChange={vi.fn()}
        hrefs={{
          signInHref: '/auth?returnTo=%2Fshows%2Fexample',
          createAccountHref: '/auth?returnTo=%2Fshows%2Fexample&intent=report',
          rememberAction: vi.fn(),
        }}
      />
    )

    expect(screen.getByRole('link', { name: 'Sign in' })).toHaveAttribute(
      'href',
      '/auth?returnTo=%2Fshows%2Fexample'
    )
    expect(screen.getByRole('link', { name: 'Create account' })).toHaveAttribute(
      'href',
      '/auth?returnTo=%2Fshows%2Fexample&intent=report'
    )
  })

  it('marks both sign-in links nofollow', () => {
    render(
      <LoginPromptDialog
        open
        onOpenChange={vi.fn()}
        hrefs={{
          signInHref: '/auth?returnTo=%2Fshows%2Fexample',
          createAccountHref: '/auth?returnTo=%2Fshows%2Fexample&intent=report',
          rememberAction: vi.fn(),
        }}
      />
    )

    expect(screen.getByRole('link', { name: 'Sign in' })).toHaveAttribute('rel', 'nofollow')
    expect(screen.getByRole('link', { name: 'Create account' })).toHaveAttribute('rel', 'nofollow')
  })

  it('remembers the action on either way in, and not on Cancel', () => {
    const rememberAction = vi.fn()
    render(
      <LoginPromptDialog
        open
        onOpenChange={vi.fn()}
        hrefs={{
          signInHref: '/auth',
          createAccountHref: '/auth?intent=report',
          rememberAction,
        }}
      />
    )

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(rememberAction).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('link', { name: 'Sign in' }))
    fireEvent.click(screen.getByRole('link', { name: 'Create account' }))
    expect(rememberAction).toHaveBeenCalledTimes(2)
  })
})
