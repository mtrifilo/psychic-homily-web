import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render } from '@testing-library/react'
import { INTERNAL_FLAG_KEY } from '@/lib/analytics/internalTraffic'
import InternalTrafficSpeedInsights from './InternalTrafficSpeedInsights'

type Vital = { type: 'vital'; url: string }
let beforeSend: ((event: Vital) => Vital | null) | undefined

vi.mock('@vercel/speed-insights/next', () => ({
  SpeedInsights: (props: { beforeSend?: typeof beforeSend }) => {
    beforeSend = props.beforeSend
    return null
  },
}))

const vital: Vital = { type: 'vital', url: '/shows' }

describe('InternalTrafficSpeedInsights', () => {
  beforeEach(() => {
    window.localStorage.clear()
    beforeSend = undefined
    render(<InternalTrafficSpeedInsights />)
  })

  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })

  it("sends an ordinary visitor's vitals unchanged", () => {
    expect(beforeSend!(vital)).toBe(vital)
  })

  it('drops the vitals of a browser marked internal after it mounted', () => {
    window.localStorage.setItem(INTERNAL_FLAG_KEY, '1')
    expect(beforeSend!(vital)).toBeNull()
  })

  it('drops the vitals of an automated browser', () => {
    vi.stubGlobal('navigator', { webdriver: true })
    expect(beforeSend!(vital)).toBeNull()
  })

  it('sends vitals when storage cannot be read', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('storage disabled')
    })
    expect(beforeSend!(vital)).toBe(vital)
  })
})
