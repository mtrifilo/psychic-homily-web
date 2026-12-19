import { defineConfig } from 'vitest/config'
import react from '@vitejs/plugin-react'
import tsconfigPaths from 'vite-tsconfig-paths'

export default defineConfig({
  plugins: [tsconfigPaths(), react()],
  resolve: {
    alias: [
      // The app's `next/dynamic` is the App Router loader; the package entry
      // is the Pages Router loader. The App Router loader calls `loading` only
      // while the module is pending and throws a failed import to the nearest
      // error boundary, so tests run on the loader the app runs.
      {
        find: /^next\/dynamic$/,
        replacement: 'next/dist/shared/lib/app-dynamic',
      },
      // Likewise the app's `next/link` is the App Router Link, and the package
      // entry is the Pages Router Link. The two decide prefetch differently.
      // test/appRouterLink.ts makes its module graph loadable.
      {
        find: /^next\/link$/,
        replacement: 'next/dist/client/app-dir/link',
      },
    ],
  },
  test: {
    environment: 'jsdom',
    env: {
      // Ensure API_BASE_URL resolves to a predictable value in tests.
      // MSW handlers in test/mocks/handlers.ts use this same base URL
      // to intercept requests at the network level.
      NEXT_PUBLIC_API_URL: 'http://localhost:8080',
      // Both hidden-feature switches (lib/featureSwitches.ts) are ON in tests,
      // so the suites keep exercising the code that production hides. A test
      // of the off state turns one off with vi.stubEnv.
      NEXT_PUBLIC_DISCUSSIONS_ENABLED: 'true',
      NEXT_PUBLIC_FIELD_NOTES_ENABLED: 'true',
    },
    setupFiles: ['./test/appRouterLink.ts', './test/setup.ts'],
    include: ['**/*.test.{ts,tsx}'],
    exclude: ['**/node_modules/**', '**/.next/**'],
    coverage: {
      provider: 'v8',
      reporter: ['text', 'html', 'lcov'],
      include: ['{lib,components,features,app}/**/*.{ts,tsx}'],
      exclude: ['**/*.test.{ts,tsx}', '**/types/**'],
    },
  },
})
