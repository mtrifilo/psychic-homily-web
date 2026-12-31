import { test } from '../fixtures/error-detection'
import { expect, type Page } from '@playwright/test'
import { runE2ESql } from '../e2e-db'
import { fillDateOfBirth } from '../helpers/date-of-birth'
import { createSessionToken } from '../helpers/jwt'

// Every account here is made by its own test, so nothing touches the seeded users.

async function addPlatformAuthenticator(page: Page) {
  const cdp = await page.context().newCDPSession(page)
  await cdp.send('WebAuthn.enable')
  await cdp.send('WebAuthn.addVirtualAuthenticator', {
    options: {
      protocol: 'ctap2',
      transport: 'internal',
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
      automaticPresenceSimulation: true,
    },
  })
}

async function signUpWithPasskey(page: Page, email: string) {
  await page.goto('/auth')
  await page.getByRole('tab', { name: 'Create account' }).click()
  await page.getByRole('button', { name: /sign up with passkey/i }).click()
  await page.locator('#passkey-email').fill(email)
  await page.locator('#passkey-terms').check()
  await fillDateOfBirth(page, 'passkey-dob')
  await page.getByRole('button', { name: /continue with passkey/i }).click()
  await page
    .getByRole('dialog', { name: 'Add a backup sign-in method' })
    .getByRole('button', { name: "I'll do this later" })
    .click({ timeout: 15_000 })
  await expect(page.getByRole('heading', { name: 'Check your inbox.' })).toBeVisible()
}

/** Puts a session that last signed in an hour ago in the auth cookie. */
async function ageTheSignIn(page: Page, userId: number, email: string) {
  const cookie = (await page.context().cookies()).find(({ name }) => name === 'auth_token')
  expect(cookie, 'the sign-up should have left a session').toBeTruthy()
  const value = await createSessionToken(userId, email, new Date(Date.now() - 60 * 60 * 1000))
  await page.context().addCookies([{ ...cookie!, value }])
}

/**
 * The backend deletes an account without a password only for a request from our
 * own site. On production it knows both addresses of the site
 * (backend/internal/config/backend_origin.go, checked by the Go tests); here it
 * knows only its FRONTEND_URL, so the request names that one. A stack that
 * global setup did not start gets the browser's own request.
 */
async function deleteFromTheBackendsAddress(page: Page) {
  const origin = process.env.E2E_BACKEND_FRONTEND_URL
  if (!origin) return
  // Sent from here, because the browser puts back its own Origin on `continue`.
  await page.route('**/auth/account/delete', async route => {
    // The backend refuses a request that names no origin.
    expect(await route.request().headerValue('origin')).toBe(
      new URL(page.url()).origin
    )
    const response = await route.fetch({
      headers: { ...route.request().headers(), origin },
    })
    await route.fulfill({ response })
  })
}

test('an account with no password signs in again and deletes itself', async ({ page }) => {
  const email = `e2e-delete-${Date.now()}-${Math.random().toString(36).slice(2, 8)}@test.local`
  await addPlatformAuthenticator(page)
  await deleteFromTheBackendsAddress(page)
  await signUpWithPasskey(page, email)
  const userId = Number(runE2ESql(`SELECT id FROM users WHERE email = '${email}'`))
  const isOpen = () => runE2ESql(`SELECT is_active AND deleted_at IS NULL FROM users WHERE id = ${userId}`)
  await ageTheSignIn(page, userId, email)

  await page.goto('/profile?tab=settings')
  await page.getByRole('button', { name: 'Delete account' }).click({ timeout: 15_000 })
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: 'Continue' }).click()
  await expect(dialog.getByText('For security, sign in again before making this change.')).toBeVisible()
  await expect(dialog.getByRole('button', { name: 'Delete My Account' })).toHaveCount(0)

  await dialog.getByRole('link', { name: 'Sign in again' }).click()
  await expect(page.getByRole('heading', { name: "Confirm it's you" })).toBeVisible({ timeout: 15_000 })
  await page.getByRole('button', { name: /sign in with passkey/i }).click()

  // Back at the confirm step, with the confirmation still to give.
  await expect(dialog.getByText("You're signed in again.")).toBeVisible({ timeout: 15_000 })
  await expect(dialog.getByText(`Confirm that you want to delete the account for ${email}.`)).toBeVisible()
  await expect(page.getByText('Danger zone')).toBeInViewport()
  const confirm = dialog.getByRole('checkbox')
  await expect(confirm).not.toBeChecked()
  const deleteButton = dialog.getByRole('button', { name: 'Delete My Account' })
  await expect(deleteButton).toBeDisabled()
  expect(isOpen()).toBe('t')

  await confirm.click()
  await deleteButton.click()
  await expect(dialog.getByText('Account Scheduled for Deletion')).toBeVisible({ timeout: 15_000 })
  expect(isOpen()).toBe('f')

  await page.waitForURL('/', { timeout: 15_000 })
  // Without a reload: the tab itself stops showing the closed account.
  await expect(page.getByRole('link', { name: /login/i })).toBeVisible({ timeout: 15_000 })
  await expect(page.getByRole('button', { name: 'User menu' })).toHaveCount(0)
  await expect(page).toHaveURL('/')
  const sessions = (await page.context().cookies()).filter(({ name, value }) => name === 'auth_token' && value !== '')
  expect(sessions).toEqual([])
})

test('signing in again as another account asks about that account from the start', async ({ page }) => {
  const id = `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`
  const [first, second] = [`e2e-delete-first-${id}@test.local`, `e2e-delete-second-${id}@test.local`]
  runE2ESql(`INSERT INTO users (email, is_active, email_verified, created_at, updated_at) VALUES ('${first}', true, true, NOW(), NOW()), ('${second}', true, true, NOW(), NOW())`)
  const idOf = (email: string) => Number(runE2ESql(`SELECT id FROM users WHERE email = '${email}'`))
  const signInAs = async (email: string, at: Date) =>
    page.context().addCookies([
      { name: 'auth_token', value: await createSessionToken(idOf(email), email, at), url: new URL(page.url()).origin, httpOnly: true, sameSite: 'Lax' },
    ])
  await page.goto('/')
  await signInAs(first, new Date(Date.now() - 60 * 60 * 1000))

  await page.goto('/profile?tab=settings')
  const openDialog = page.getByRole('button', { name: 'Delete account' })
  await openDialog.click({ timeout: 15_000 })
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  await expect(openDialog).toBeFocused()
  await openDialog.click()
  await dialog.getByRole('button', { name: 'Continue' }).click()
  await expect(dialog.getByText(`Confirm that you want to delete the account for ${first}.`)).toBeVisible()
  await dialog.getByRole('link', { name: 'Sign in again' }).click()
  await expect(page.getByRole('heading', { name: "Confirm it's you" })).toBeVisible({ timeout: 15_000 })

  await signInAs(second, new Date())
  await page.goto('/profile?tab=settings&reopen=delete-account')
  await expect(dialog.getByText('The following data will be affected:')).toBeVisible({ timeout: 15_000 })
  await expect(dialog.getByRole('checkbox')).toHaveCount(0)
  await dialog.getByRole('button', { name: 'Continue' }).click()
  await expect(dialog.getByText(`Confirm that you want to delete the account for ${second}.`)).toBeVisible()
  await expect(dialog.getByRole('checkbox')).not.toBeChecked()
  await page.keyboard.press('Escape')
  await expect(dialog.getByRole('button', { name: 'Delete My Account' })).toHaveCount(0)
  await expect(openDialog).toBeFocused()
})
