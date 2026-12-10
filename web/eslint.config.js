import js from '@eslint/js';
import reactHooks from 'eslint-plugin-react-hooks';
import globals from 'globals';
import tseslint from 'typescript-eslint';

import tallyfin from './eslint-rules/index.js';

export default tseslint.config(
  // lint-fixtures must fail: eslint-rules/config.test.ts lints them.
  { ignores: ['coverage', 'test-results', 'playwright-report', 'lint-fixtures', 'src/api/schema.gen.ts'] },
  js.configs.recommended,
  tseslint.configs.recommendedTypeChecked,
  {
    languageOptions: { parserOptions: { projectService: true, tsconfigRootDir: import.meta.dirname } },
  },
  {
    files: ['**/*.{ts,tsx}'],
    languageOptions: { globals: globals.browser },
    plugins: { 'react-hooks': reactHooks, tallyfin },
    rules: {
      ...reactHooks.configs.recommended.rules,
      'tallyfin/no-raw-html': 'error',
      'tallyfin/safe-links': 'error',
      'tallyfin/no-inline-style': 'error',
      'tallyfin/no-literal-text': 'error',
      'no-restricted-properties': [
        'error',
        { object: 'window', property: 'open', message: 'Use a link with rel="noreferrer noopener".' },
      ],
    },
  },
  // Tests write the text they look for.
  { files: ['src/**/*.test.tsx', 'src/test/**'], rules: { 'tallyfin/no-literal-text': 'off' } },
  { files: ['**/*.js'], extends: [tseslint.configs.disableTypeChecked], languageOptions: { globals: globals.node } },
);
