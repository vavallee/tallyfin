import react from '@vitejs/plugin-react';
import { defineConfig } from 'vitest/config';

export default defineConfig({
  plugins: [react()],
  build: {
    // Embedded in the binary (internal/webui).
    outDir: '../internal/webui/dist',
    emptyOutDir: true,
    // The Content-Security-Policy allows no inline script or style, so nothing
    // is inlined into the page.
    assetsInlineLimit: 0,
    modulePreload: { polyfill: false },
  },
  server: {
    port: 5173,
    fs: { allow: ['..'] }, // the logos live in ../docs/assets
    proxy: { '/api': 'http://localhost:8080' },
  },
  test: {
    environment: 'jsdom',
    environmentOptions: { jsdom: { url: 'http://tallyfin.test/' } },
    setupFiles: ['./src/test/setup.ts'],
    include: ['src/**/*.test.{ts,tsx}', 'eslint-rules/**/*.test.ts'],
    restoreMocks: true,
    coverage: {
      provider: 'v8',
      // Paths from the repository root, which is what Codecov matches.
      reporter: ['text', ['lcov', { projectRoot: '..' }]],
      include: ['src/**/*.{ts,tsx}'],
      exclude: ['src/test/**', 'src/**/*.test.{ts,tsx}', 'src/api/schema.gen.ts', 'src/main.tsx'],
    },
  },
});
