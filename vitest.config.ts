import { defineConfig, mergeConfig } from 'vitest/config'
import viteConfig from './vite.config.ts'

/**
 * Component tests (`npm run test:components`): React components in jsdom.
 * Pure-module tests (`*.test.ts`) stay on `node --test`.
 */
export default mergeConfig(
  viteConfig,
  defineConfig({
    test: {
      environment: 'jsdom',
      include: ['src/**/*.test.tsx'],
      setupFiles: ['src/test/setup.ts'],
      restoreMocks: true,
    },
  }),
)
