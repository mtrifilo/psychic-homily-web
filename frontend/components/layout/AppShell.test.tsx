import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import ts from 'typescript'
import { describe, it, expect, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import { AppShell } from './AppShell'
import {
  BOTTOM_TAB_BAR_BOX,
  COOKIE_BANNER_HEIGHT,
  XL_BOTTOM_BAND,
} from '@/test/layoutContracts'

// The shell's markup does not depend on the visitor: it takes no input but
// its children.
vi.mock('./TopBar', () => ({
  TopBar: () => <div data-testid="topbar" />,
}))
vi.mock('./CommandPalette', () => ({
  CommandPalette: () => <div data-testid="command-palette" />,
}))
vi.mock('./SideNavShell', () => ({
  SideNavShell: ({ children }: { children: React.ReactNode }) => (
    <div data-testid="side-nav-shell">{children}</div>
  ),
}))
vi.mock('./NavModeSync', () => ({
  NavModeSync: () => <div data-testid="nav-mode-sync" />,
}))
vi.mock('./nav/BottomTabBar', () => ({
  BottomTabBar: () => <div data-testid="bottom-tab-bar" />,
}))

/** Every module a source names in an import, a require or an on-demand
 *  import. Parsed, so the layout of the statement does not matter. */
function importedModules(source: string): string[] {
  const file = ts.createSourceFile(
    'source.tsx',
    source,
    ts.ScriptTarget.Latest,
    false,
    ts.ScriptKind.TSX
  )
  // A module named by anything but a string is returned as written, so it
  // fails the caller's check instead of being skipped.
  const named = (node: ts.Node | undefined) =>
    node && ts.isStringLiteralLike(node) ? node.text : (node?.getText(file) ?? '')
  const modules: string[] = []
  const visit = (node: ts.Node) => {
    if (ts.isImportDeclaration(node)) {
      modules.push(named(node.moduleSpecifier))
    } else if (
      ts.isImportEqualsDeclaration(node) &&
      ts.isExternalModuleReference(node.moduleReference)
    ) {
      modules.push(named(node.moduleReference.expression))
    } else if (
      ts.isCallExpression(node) &&
      (node.expression.kind === ts.SyntaxKind.ImportKeyword ||
        (ts.isIdentifier(node.expression) && node.expression.text === 'require'))
    ) {
      modules.push(named(node.arguments[0]))
    }
    ts.forEachChild(node, visit)
  }
  visit(file)
  return modules
}

function renderShell(children: React.ReactNode = <div>test content</div>) {
  return render(<AppShell>{children}</AppShell>)
}

describe('AppShell', () => {
  it('renders children', () => {
    renderShell(<div>test content</div>)
    expect(screen.getByText('test content')).toBeInTheDocument()
  })

  // Both desktop layouts are always in the markup: the top bar (which holds
  // PrimaryNav) and the rail's row around the page. CSS picks one from the
  // attribute on <html>; the shell itself has nothing to pick with.
  it('renders the top bar and wraps the page in the rail row for every visitor', () => {
    renderShell(<div>page</div>)
    expect(screen.getByTestId('topbar')).toBeInTheDocument()
    expect(screen.getByTestId('side-nav-shell')).toHaveTextContent('page')
  })

  // The shell's markup must not depend on the nav layout chosen, so the shell
  // may not read the request (a cookie, the account). A request read in a
  // Server Component leaves no trace in a client render, so this checks the
  // two things it would need: an import that can reach the request, and an
  // await.
  it('reads nothing from the request', () => {
    const imported = importedModules(
      readFileSync(resolve(__dirname, 'AppShell.tsx'), 'utf8')
    )
    expect(imported).toContain('./TopBar')

    // Every import is one of the shell's own client components: next/headers
    // throws in a client component, so neither it nor anything it imports can
    // read the request.
    for (const specifier of imported) {
      expect(specifier).toMatch(/^\.\//)
      const component = readFileSync(resolve(__dirname, `${specifier}.tsx`), 'utf8')
      expect(component.startsWith("'use client'"), `${specifier} is a client component`).toBe(true)
    }
    expect(AppShell.constructor.name).toBe('Function')
  })

  it.each([
    ['two on one line', "import { A } from './A'; import { cookies } from 'next/headers'", ['./A', 'next/headers']],
    ['indented', "  import { cookies } from 'next/headers'", ['next/headers']],
    ['wrapped and double-quoted', 'import {\n  A,\n} from "./A"', ['./A']],
    ['without bindings', "import './side-effect'", ['./side-effect']],
    ['loaded on demand', "const headers = await import('next/headers')", ['next/headers']],
    ['a require', "const { cookies } = require('next/headers')", ['next/headers']],
    ['only in a comment', "// import { cookies } from 'next/headers'", []],
  ])('finds an import that is %s', (_how, source, modules) => {
    expect(importedModules(source)).toEqual(modules)
  })

  it('mounts the nav mode sync so a signed-in choice is applied after load', () => {
    renderShell()
    expect(screen.getByTestId('nav-mode-sync')).toBeInTheDocument()
  })

  // The bar is the nav below `xl` in both layouts, mounted once in the shell
  // so it persists on every route. It hides itself at `xl`, where PrimaryNav
  // or the side rail takes over.
  it('mounts the BottomTabBar and pads the shell so content clears the fixed bar', () => {
    const { container } = renderShell(<div>content</div>)
    expect(screen.getByTestId('bottom-tab-bar')).toBeInTheDocument()
    // The reservation itself, not just its xl release — deleting the pb-[calc]
    // leaves every mobile footer under the fixed bar with no failing test.
    // BOTTOM_TAB_BAR_BOX is the shared copy BottomTabBar.test.tsx asserts as
    // the bar's rendered `h-[…]`; reserving and rendering must not drift.
    // The shell also reserves the cookie banner's published height (0px when
    // no banner is up): below `xl` the banner sits on the bar, so the two add;
    // at `xl` the banner's height already contains the home-indicator inset,
    // so the larger of the two is reserved.
    expect(container.firstChild).toHaveClass(
      `pb-[calc(${BOTTOM_TAB_BAR_BOX}+${COOKIE_BANNER_HEIGHT})]`,
      `xl:pb-[${XL_BOTTOM_BAND}]`
    )
  })

  // The document's scroll padding keeps focused controls and scroll targets
  // out from under the same fixed bars, so it reserves exactly what the shell
  // pads. jsdom loads no stylesheet, so this reads globals.css as text.
  it('reserves the same bottom band as the document scroll padding', () => {
    const css = readFileSync(resolve(__dirname, '../../app/globals.css'), 'utf8')

    expect(css).toContain(
      `scroll-pb-[calc(${BOTTOM_TAB_BAR_BOX}+${COOKIE_BANNER_HEIGHT})]`
    )
    expect(css).toContain(
      `xl:scroll-pb-[${XL_BOTTOM_BAND}]`
    )
  })

  // PSY-1820: viewport-fit=cover makes the landscape notch insets nonzero, and
  // the shell is where in-flow content absorbs them. It lives here rather than
  // on `body` because Radix's react-remove-scroll overwrites body padding
  // whenever an overlay opens — see the comment in AppShell.tsx.
  it('insets in-flow content from the landscape safe area', () => {
    const { container } = renderShell(<div>content</div>)
    expect(container.firstChild).toHaveClass(
      'pl-[env(safe-area-inset-left)]',
      'pr-[env(safe-area-inset-right)]'
    )
  })

  it('mounts the CommandPalette once so global ⌘K works on every route', () => {
    renderShell()
    expect(screen.getByTestId('command-palette')).toBeInTheDocument()
  })

  it('renders a skip link to #main-content as the first focusable element', () => {
    renderShell()
    const skip = screen.getByRole('link', { name: 'Skip to content' })
    expect(skip).toHaveAttribute('href', '#main-content')
    // It must come before the top bar in the document so keyboard users hit it
    // first when tabbing into the page.
    const topbar = screen.getByTestId('topbar')
    expect(
      skip.compareDocumentPosition(topbar) & Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
  })
})
