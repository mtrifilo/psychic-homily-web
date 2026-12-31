import { useState } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { renderToString } from 'react-dom/server'
import { render } from '@testing-library/react'
import userEvent from '@testing-library/user-event'

import { renderWithProviders, screen, waitFor, within } from '@/test/utils'
import { SOFT_KEYBOARD_VIEWPORT_QUERY } from '@/lib/hooks/common/useSoftKeyboardViewport'
import {
  PickerFieldTrigger,
  SingleSelectPicker,
  type SingleSelectPickerProps,
} from './SingleSelectPicker'

const FRUIT = [
  'Apple',
  'Banana',
  'Cherry',
  'Date',
  'Elderberry',
  'Fig',
  'Grape',
  'Honeydew',
  'Kiwi',
  'Lemon',
  'Mango',
  'Pineapple',
  'Açaí',
].map(label => ({ value: label.toLowerCase(), label }))

const originalMatchMedia = window.matchMedia

function mockPhone() {
  window.matchMedia = vi.fn(
    (query: string) =>
      ({
        matches: query === SOFT_KEYBOARD_VIEWPORT_QUERY,
        media: query,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      }) as unknown as MediaQueryList
  )
}

afterEach(() => {
  window.matchMedia = originalMatchMedia
})

function Harness({
  onChange,
  initial = null,
  ...props
}: Partial<SingleSelectPickerProps> & { initial?: string | null }) {
  const [value, setValue] = useState<string | null>(initial)
  return (
    <SingleSelectPicker
      options={FRUIT}
      value={value}
      onChange={next => {
        setValue(next)
        onChange?.(next)
      }}
      noChoiceLabel="Any fruit"
      title="Pick a fruit"
      noun={{ singular: 'fruit', plural: 'fruits' }}
      {...props}
    >
      <PickerFieldTrigger name="Fruit" choice={value ?? 'any'} />
    </SingleSelectPicker>
  )
}

const trigger = () => screen.getByRole('button', { name: /^Fruit:/ })

async function open(props: React.ComponentProps<typeof Harness> = {}) {
  const user = userEvent.setup()
  renderWithProviders(<Harness {...props} />)
  await user.click(trigger())
  const dialog = await screen.findByRole('dialog', { name: 'Pick a fruit' })
  return { user, dialog }
}

describe('SingleSelectPicker popover', () => {
  it('starts in the search field with the current choice marked and highlighted', async () => {
    await open({ initial: 'kiwi' })

    expect(screen.getByRole('combobox', { name: 'Search fruits...' })).toHaveFocus()
    const current = screen.getByRole('option', { current: true })
    expect(current).toHaveTextContent('Kiwi')
    expect(current).toHaveAttribute('aria-selected', 'true')
    expect(screen.getAllByRole('option')[0]).toHaveTextContent('Any fruit')
  })

  it('narrows by substring in list order, drops the no-choice row and picks the first match on Enter', async () => {
    const onChange = vi.fn()
    const { user } = await open({ onChange })

    await user.keyboard('apple')
    expect(screen.getAllByRole('option').map(o => o.textContent?.trim())).toEqual([
      'Apple',
      'Pineapple',
    ])
    expect(screen.getByRole('status')).toHaveTextContent('2 fruits')

    await user.keyboard('{Enter}')
    expect(onChange).toHaveBeenCalledExactlyOnceWith('apple')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(trigger()).toHaveFocus()
  })

  it.each([
    ['another option', 'ap'],
    ['the current choice', 'ki'],
  ])('puts the highlight back on the current choice when a search that matched %s is erased', async (_, query) => {
    const onChange = vi.fn()
    const { user } = await open({ initial: 'kiwi', onChange })

    await user.keyboard(`${query}{Backspace}{Backspace}`)
    expect(screen.getAllByRole('option')[0]).toHaveTextContent('Any fruit')
    expect(screen.getByRole('option', { selected: true })).toHaveTextContent('Kiwi')

    await user.keyboard('{ArrowDown}')
    expect(screen.getByRole('option', { selected: true })).toHaveTextContent('Lemon')
    await user.keyboard('{ArrowUp}{Enter}')
    expect(onChange).not.toHaveBeenCalled()
  })

  it.each(["'", '’'])('keeps the highlight on the current choice for %s alone', async mark => {
    const onChange = vi.fn()
    const { user } = await open({ initial: 'kiwi', onChange })

    await user.keyboard(mark)
    expect(screen.getByRole('option', { selected: true })).toHaveTextContent('Kiwi')
    await user.keyboard('{Enter}')
    expect(onChange).not.toHaveBeenCalled()
  })

  it('finds accented names from unaccented text', async () => {
    const { user } = await open()
    await user.keyboard('acai')
    expect(screen.getByRole('option')).toHaveTextContent('Açaí')
  })

  it('says when nothing matches, and Enter then changes nothing', async () => {
    const onChange = vi.fn()
    const { user, dialog } = await open({ onChange })
    await user.keyboard('zzz')

    expect(screen.queryByRole('option')).toBeNull()
    expect(within(dialog).getByRole('status')).toHaveTextContent('No fruits found.')
    await user.keyboard('{Enter}')
    expect(onChange).not.toHaveBeenCalled()
  })

  it.each(['{Enter}', ' '])('has no search at 12 options, and arrow keys and "%s" still pick', async key => {
    const onChange = vi.fn()
    const { user } = await open({ options: FRUIT.slice(0, 12), onChange })

    expect(screen.queryByRole('combobox')).toBeNull()
    expect(screen.getByRole('listbox', { name: 'Pick a fruit' })).toHaveFocus()
    await user.keyboard(`{ArrowDown}{ArrowDown}${key}`)
    expect(onChange).toHaveBeenCalledExactlyOnceWith('banana')
  })

  it('returns focus to the trigger on Escape', async () => {
    const { user } = await open()
    await user.keyboard('{Escape}')
    await waitFor(() => expect(trigger()).toHaveFocus())
    expect(trigger()).toHaveAttribute('aria-expanded', 'false')
  })

  it('reports null for the no-choice row and nothing for the current one', async () => {
    const onChange = vi.fn()
    const { user } = await open({ initial: 'fig', onChange })
    await user.click(screen.getByRole('option', { current: true }))
    expect(onChange).not.toHaveBeenCalled()

    await user.click(trigger())
    await user.click(await screen.findByRole('option', { name: 'Any fruit' }))
    expect(onChange).toHaveBeenCalledExactlyOnceWith(null)
  })

  it('does not open while disabled, and can still hold focus', async () => {
    const user = userEvent.setup()
    renderWithProviders(<Harness disabled />)
    await user.click(trigger())
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(trigger()).toHaveAttribute('aria-disabled', 'true')
    expect(trigger()).toHaveFocus()
  })
})

describe('SingleSelectPicker sheet', () => {
  it('opens a named sheet without focusing the search field', async () => {
    mockPhone()
    const { dialog } = await open({ initial: 'kiwi' })

    expect(dialog).toHaveFocus()
    expect(within(dialog).getByRole('textbox', { name: 'Search fruits...' })).toBeInTheDocument()
    expect(within(dialog).getByRole('button', { current: true })).toHaveTextContent('Kiwi')
  })

  it('applies a tap at once, closes, and returns focus', async () => {
    mockPhone()
    const onChange = vi.fn()
    const { user, dialog } = await open({ onChange })
    await user.click(within(dialog).getByRole('button', { name: 'Mango' }))

    expect(onChange).toHaveBeenCalledExactlyOnceWith('mango')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(trigger()).toHaveFocus()
  })

  it('filters, announces, and clears back to the full list', async () => {
    mockPhone()
    const { user, dialog } = await open()
    const sheet = within(dialog)
    const field = sheet.getByRole('textbox')

    await user.type(field, 'zzz')
    expect(sheet.getByRole('status')).toHaveTextContent('No fruits found.')
    expect(sheet.queryByRole('button', { name: 'Any fruit' })).toBeNull()

    await user.click(sheet.getByRole('button', { name: 'Clear search' }))
    expect(field).toHaveFocus()
    expect(sheet.getByRole('button', { name: 'Any fruit' })).toBeInTheDocument()
  })

  it('opens from a tap made before hydration', async () => {
    mockPhone()
    const container = document.createElement('div')
    document.body.append(container)
    container.innerHTML = renderToString(<Harness />)
    const button = container.querySelector('button')!
    window.__phClickReplay = {
      buffer: new WeakMap([
        [
          button,
          {
            target: button,
            time: performance.now(),
            events: [{ type: 'click', pointer: false, init: { bubbles: true } }],
          },
        ],
      ]),
      stop: () => {},
    }

    render(<Harness />, { container, hydrate: true })
    expect(await screen.findByRole('dialog', { name: 'Pick a fruit' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Close' })).toBeInTheDocument()
    delete window.__phClickReplay
  })

  it('has no search field at 12 options', async () => {
    mockPhone()
    const { dialog } = await open({ options: FRUIT.slice(0, 12) })
    expect(within(dialog).queryByRole('textbox')).toBeNull()
  })
})
