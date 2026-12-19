import { describe, it, expect } from 'vitest'
import {
  EDGE_TYPES,
  FALLBACK_EDGE_COLORS,
  buildLinkLabel,
  buildLinkLabelText,
  edgeColorCSS,
  edgeLineDash,
  edgeTypeLabel,
  edgeWidth,
  orderEdgeTypes,
} from './edgeGrammar'

// PSY-362 (moved here from features/artists in PSY-1083): tooltip strings are
// the user-facing surface of the underlying signal. These tests pin the
// format per edge type so future detail-shape changes don't silently drop
// information from the tooltip.
describe('buildLinkLabel (PSY-362 edge tooltip text)', () => {
  describe('similar', () => {
    it('formats score as percent with vote totals when votes exist', () => {
      expect(
        buildLinkLabel({
          type: 'similar',
          score: 0.85,
          votes_up: 8,
          votes_down: 2,
          detail: undefined,
        })
      ).toBe('Similar: 85% (8 up / 2 down)')
    })

    it('omits vote totals when there are no votes (auto-derived only)', () => {
      expect(
        buildLinkLabel({
          type: 'similar',
          score: 0.5,
          votes_up: 0,
          votes_down: 0,
          detail: undefined,
        })
      ).toBe('Similar: 50%')
    })

    it('rounds non-integer score percentages', () => {
      expect(
        buildLinkLabel({
          type: 'similar',
          score: 0.6789,
          votes_up: 0,
          votes_down: 0,
          detail: undefined,
        })
      ).toBe('Similar: 68%')
    })
  })

  describe('shared_bills', () => {
    it('reports count + last-shared date when both are in detail', () => {
      expect(
        buildLinkLabel({
          type: 'shared_bills',
          score: 0.4,
          votes_up: 0,
          votes_down: 0,
          detail: { shared_count: 7, last_shared: '2026-03-01' },
        })
      ).toBe('7 shared shows (last: 2026-03-01)')
    })

    it('singularizes when count is 1', () => {
      expect(
        buildLinkLabel({
          type: 'shared_bills',
          score: 0.1,
          votes_up: 0,
          votes_down: 0,
          detail: { shared_count: 1, last_shared: '2026-03-01' },
        })
      ).toBe('1 shared show (last: 2026-03-01)')
    })

    it('omits date when missing from detail', () => {
      expect(
        buildLinkLabel({
          type: 'shared_bills',
          score: 0.4,
          votes_up: 0,
          votes_down: 0,
          detail: { shared_count: 4 },
        })
      ).toBe('4 shared shows')
    })

    it('falls back when detail is missing entirely', () => {
      expect(
        buildLinkLabel({
          type: 'shared_bills',
          score: 0,
          votes_up: 0,
          votes_down: 0,
          detail: undefined,
        })
      ).toBe('Shared bills')
    })
  })

  describe('shared_label', () => {
    it('shows "Both on {label}" for a single shared label', () => {
      expect(
        buildLinkLabel({
          type: 'shared_label',
          score: 0.2,
          votes_up: 0,
          votes_down: 0,
          detail: { shared_count: 1, label_names: 'Closed Casket Activities' },
        })
      ).toBe('Both on Closed Casket Activities')
    })

    it('lists labels when multiple are shared', () => {
      expect(
        buildLinkLabel({
          type: 'shared_label',
          score: 0.4,
          votes_up: 0,
          votes_down: 0,
          detail: {
            shared_count: 2,
            label_names: 'Closed Casket Activities, Profound Lore',
          },
        })
      ).toBe('2 shared labels: Closed Casket Activities, Profound Lore')
    })

    it('falls back to count-only when label names absent', () => {
      expect(
        buildLinkLabel({
          type: 'shared_label',
          score: 0.4,
          votes_up: 0,
          votes_down: 0,
          detail: { shared_count: 3 },
        })
      ).toBe('3 shared labels')
    })

    it('uses generic fallback when detail is empty', () => {
      expect(
        buildLinkLabel({
          type: 'shared_label',
          score: 0,
          votes_up: 0,
          votes_down: 0,
          detail: undefined,
        })
      ).toBe('Shared label')
    })
  })

  describe('radio_cooccurrence', () => {
    it('reports count and station breakdown when stations > 1', () => {
      expect(
        buildLinkLabel({
          type: 'radio_cooccurrence',
          score: 0.6,
          votes_up: 0,
          votes_down: 0,
          detail: { co_occurrence_count: 14, station_count: 3, show_count: 9 },
        })
      ).toBe('Played together on 14 radio shows across 3 stations')
    })

    it('omits station breakdown when only 1 station', () => {
      expect(
        buildLinkLabel({
          type: 'radio_cooccurrence',
          score: 0.3,
          votes_up: 0,
          votes_down: 0,
          detail: { co_occurrence_count: 5, station_count: 1 },
        })
      ).toBe('Played together on 5 radio shows')
    })

    it('singularizes when count is 1', () => {
      expect(
        buildLinkLabel({
          type: 'radio_cooccurrence',
          score: 0.1,
          votes_up: 0,
          votes_down: 0,
          detail: { co_occurrence_count: 1, station_count: 1 },
        })
      ).toBe('Played together on 1 radio show')
    })

    it('falls back when detail is missing', () => {
      expect(
        buildLinkLabel({
          type: 'radio_cooccurrence',
          score: 0,
          votes_up: 0,
          votes_down: 0,
          detail: undefined,
        })
      ).toBe('Radio co-occurrence')
    })
  })

  describe('side_project / member_of (binary facts)', () => {
    it('side_project tooltip is descriptive without magnitude', () => {
      expect(
        buildLinkLabel({
          type: 'side_project',
          score: 0,
          votes_up: 0,
          votes_down: 0,
          detail: undefined,
        })
      ).toBe('Side project')
    })

    it('member_of tooltip is descriptive without magnitude', () => {
      expect(
        buildLinkLabel({
          type: 'member_of',
          score: 0,
          votes_up: 0,
          votes_down: 0,
          detail: undefined,
        })
      ).toBe('Member of')
    })
  })

  describe('unknown edge types', () => {
    // PSY-1083: unknown types (collection-derived edges etc.) now humanize
    // the snake_case identifier instead of echoing it raw — same copy the
    // legend row shows.
    it('falls back to the humanized type label when not recognised', () => {
      expect(
        buildLinkLabel({
          type: 'totally_made_up',
          score: 0,
          votes_up: 0,
          votes_down: 0,
          detail: undefined,
        })
      ).toBe('Totally made up')
    })

    it('degrades gracefully when score and votes are absent (scene/venue payload shape)', () => {
      expect(buildLinkLabel({ type: 'similar' })).toBe('Similar: 0%')
      expect(buildLinkLabel({ type: 'shared_bills' })).toBe('Shared bills')
    })
  })

  describe('HTML escaping (force-graph renders labels via innerHTML)', () => {
    it('escapes HTML metacharacters in community-contributed names', () => {
      expect(
        buildLinkLabel({
          type: 'shared_label',
          detail: { shared_count: 1, label_names: '<img src=x onerror=alert(1)>' },
        })
      ).toBe('Both on &lt;img src=x onerror=alert(1)&gt;')
    })

    it('escapes ampersands so "Florence & The Machine"-style names render correctly', () => {
      expect(
        buildLinkLabel({
          type: 'festival_cobill',
          detail: { count: 1, festival_names: 'Rock & Roll Fest' },
        })
      ).toBe('1 shared festival: Rock &amp; Roll Fest')
    })

    // Each metacharacter is escaped exactly once: an entity-looking name is
    // escaped as typed rather than passed through or escaped twice.
    it('escapes every metacharacter in a label name exactly once', () => {
      expect(
        buildLinkLabel({
          type: 'shared_label',
          detail: { shared_count: 1, label_names: `Belle & Sebastian's "Jeepster" She&#x27;s` },
        })
      ).toBe('Both on Belle &amp; Sebastian&#39;s &quot;Jeepster&quot; She&amp;#x27;s')
    })
  })
})

// PSY-363: festival_cobill tooltip variants. The helper needs to gracefully
// degrade as fields drop out of the loosely-typed `detail` JSONB.
describe('buildLinkLabel — festival_cobill (PSY-363)', () => {
  it('shows count, names, and last year when all fields populate', () => {
    expect(
      buildLinkLabel({
        type: 'festival_cobill',
        score: 0,
        votes_up: 0,
        votes_down: 0,
        detail: {
          festival_names: 'ACL, Coachella, Lollapalooza',
          count: 3,
          most_recent_year: 2025,
        },
      })
    ).toBe('3 shared festivals: ACL, Coachella, Lollapalooza (last: 2025)')
  })

  it('falls back to count + last year when names are sparse', () => {
    expect(
      buildLinkLabel({
        type: 'festival_cobill',
        score: 0,
        votes_up: 0,
        votes_down: 0,
        detail: {
          festival_names: '',
          count: 3,
          most_recent_year: 2025,
        },
      })
    ).toBe('3 shared festivals (last: 2025)')
  })

  it('falls back to count only when both names and year are missing', () => {
    expect(
      buildLinkLabel({
        type: 'festival_cobill',
        score: 0,
        votes_up: 0,
        votes_down: 0,
        detail: { count: 3 },
      })
    ).toBe('3 shared festivals')
  })

  it('uses singular noun when count is 1', () => {
    expect(
      buildLinkLabel({
        type: 'festival_cobill',
        score: 0,
        votes_up: 0,
        votes_down: 0,
        detail: {
          festival_names: 'Coachella',
          count: 1,
          most_recent_year: 2025,
        },
      })
    ).toBe('1 shared festival: Coachella (last: 2025)')
  })

  it('falls back to the static label when detail is missing entirely', () => {
    expect(
      buildLinkLabel({
        type: 'festival_cobill',
        score: 0,
        votes_up: 0,
        votes_down: 0,
        detail: undefined,
      })
    ).toBe('Festival co-lineup')
  })

  it('falls back to the static label when count is missing', () => {
    expect(
      buildLinkLabel({
        type: 'festival_cobill',
        score: 0,
        votes_up: 0,
        votes_down: 0,
        detail: { festival_names: 'Coachella' },
      })
    ).toBe('Festival co-lineup')
  })

  it('coerces a string count to a number', () => {
    expect(
      buildLinkLabel({
        type: 'festival_cobill',
        score: 0,
        votes_up: 0,
        votes_down: 0,
        detail: { festival_names: 'Coachella', count: '2', most_recent_year: '2024' },
      })
    ).toBe('2 shared festivals: Coachella (last: 2024)')
  })
})

// ───────────────────────────────────────────────────────────────────────────
// PSY-1083: grammar mappings (style-per-type, unknown-type fallback, legend
// helpers). These pin the extracted grammar so the five consuming surfaces
// can't drift apart.
// ───────────────────────────────────────────────────────────────────────────

describe('edgeLineDash (PSY-1083 shared grammar)', () => {
  it('maps each canonical type to its audited dash pattern', () => {
    expect(edgeLineDash('similar')).toEqual([])
    expect(edgeLineDash('shared_bills')).toEqual([])
    expect(edgeLineDash('shared_label')).toEqual([5, 5])
    expect(edgeLineDash('side_project')).toEqual([2, 4])
    expect(edgeLineDash('member_of')).toEqual([2, 4])
    expect(edgeLineDash('radio_cooccurrence')).toEqual([8, 3])
    expect(edgeLineDash('festival_cobill')).toEqual([10, 4])
  })

  it('renders unknown and untyped edges solid', () => {
    expect(edgeLineDash('played_at')).toEqual([])
    expect(edgeLineDash('')).toEqual([])
  })
})

describe('edgeWidth (PSY-362 weight encoding)', () => {
  it('scales magnitude types by score with a 1px floor', () => {
    for (const type of ['similar', 'shared_bills', 'shared_label', 'radio_cooccurrence', 'festival_cobill']) {
      expect(edgeWidth(type, 1)).toBe(3)
      expect(edgeWidth(type, 0.5)).toBe(1.5)
      expect(edgeWidth(type, 0.1)).toBe(1) // floor
    }
  })

  it('keeps binary fact types at a uniform 1px regardless of score', () => {
    expect(edgeWidth('side_project', 0.9)).toBe(1)
    expect(edgeWidth('member_of', 0.9)).toBe(1)
  })

  it('treats a missing score as 0 (floor width)', () => {
    expect(edgeWidth('shared_bills')).toBe(1)
  })

  it('gives unknown types the uniform thin stroke', () => {
    expect(edgeWidth('show_venue', 0.9)).toBe(1)
  })
})

describe('edgeTypeLabel', () => {
  it('uses the canonical PSY-362 copy for grammar types', () => {
    expect(edgeTypeLabel('similar')).toBe('Similar')
    expect(edgeTypeLabel('shared_bills')).toBe('Shared Bills')
    expect(edgeTypeLabel('radio_cooccurrence')).toBe('Radio Co-occurrence')
    expect(edgeTypeLabel('festival_cobill')).toBe('Festival co-lineup')
  })

  it('humanizes unknown snake_case types (collection-derived edges)', () => {
    expect(edgeTypeLabel('played_at')).toBe('Played at')
    expect(edgeTypeLabel('show_lineup')).toBe('Show lineup')
  })

  it('echoes degenerate inputs unchanged', () => {
    expect(edgeTypeLabel('_')).toBe('_')
  })
})

describe('edgeColorCSS', () => {
  it('returns a theme var() expression with the dark fallback embedded', () => {
    expect(edgeColorCSS('shared_bills')).toBe('var(--edge-shared-bills, #60a5fa)')
  })

  it('routes unknown types to the neutral fallback token', () => {
    expect(edgeColorCSS('played_at')).toBe('var(--edge-unknown, #71717a)')
  })

  it('has a dark fallback hex for every canonical type', () => {
    for (const type of EDGE_TYPES) {
      expect(FALLBACK_EDGE_COLORS[type]).toMatch(/^#[0-9A-Fa-f]{6}$/)
    }
  })
})

describe('orderEdgeTypes', () => {
  it('sorts canonical types into grammar order', () => {
    expect(orderEdgeTypes(['member_of', 'similar', 'shared_label'])).toEqual([
      'similar',
      'shared_label',
      'member_of',
    ])
  })

  it('appends unknown types alphabetically after the canonical set', () => {
    expect(orderEdgeTypes(['show_venue', 'similar', 'played_at', 'member_of'])).toEqual([
      'similar',
      'member_of',
      'played_at',
      'show_venue',
    ])
  })

  it('does not mutate its input', () => {
    const input = ['member_of', 'similar']
    orderEdgeTypes(input)
    expect(input).toEqual(['member_of', 'similar'])
  })
})

describe('on_label — label hub membership (PSY-1530)', () => {
  it('shares the label-family color token with shared_label', () => {
    // A spoke states the same label relationship the pairwise edge did, just
    // hub-shaped; different hues would read as different facts.
    expect(edgeColorCSS('on_label')).toBe(edgeColorCSS('shared_label'))
  })

  it('shares the shared_label dash pattern', () => {
    expect(edgeLineDash('on_label')).toEqual(edgeLineDash('shared_label'))
  })

  it('draws a uniform stroke regardless of score', () => {
    // Membership is binary — a scaled stroke would imply a magnitude that
    // does not exist (unlike shared_label's roster-normalized weight).
    expect(edgeWidth('on_label', 0.02)).toBe(edgeWidth('on_label', 1))
    expect(edgeWidth('on_label', 1)).toBe(1)
  })

  it('is a canonical type with a readable legend label', () => {
    expect(edgeTypeLabel('on_label')).toBe('On Label')
    // Canonical types sort ahead of unknown ones in the legend.
    expect(orderEdgeTypes(['played_at', 'on_label'])).toEqual([
      'on_label',
      'played_at',
    ])
  })
})

describe('on_label tooltip (PSY-1530)', () => {
  it('names the label, preserving what the replaced pairwise edge said', () => {
    expect(
      buildLinkLabelText({ type: 'on_label', detail: { label_name: '12XU' } }),
    ).toBe('On 12XU')
  })

  it('falls back to the bare type when the label name is missing', () => {
    expect(buildLinkLabelText({ type: 'on_label' })).toBe('On label')
  })

  // buildLinkLabelText is the raw copy (React escapes it in the panel);
  // buildLinkLabel is the canvas tooltip's trust boundary, since force-graph
  // renders string labels as HTML. A community-contributed label name reaches
  // both, so pin the escaping one.
  it('escapes a hostile label name at the canvas tooltip sink', () => {
    const out = buildLinkLabel({
      type: 'on_label',
      detail: { label_name: '<img onerror=alert(1)>' },
    })
    expect(out).not.toContain('<img')
    expect(out).toContain('&lt;img')
  })
})
