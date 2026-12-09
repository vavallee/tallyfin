import '@testing-library/jest-dom/vitest';

import { cleanup } from '@testing-library/react';
import { afterAll, afterEach, beforeAll } from 'vitest';

import { resetCsrfToken } from '../api/client';
import { server } from './server';

// A request no test expects is a failure, not a silent rejection.
beforeAll(() => server.listen({ onUnhandledRequest: 'error' }));
afterEach(() => {
  server.resetHandlers();
  cleanup();
  resetCsrfToken();
});
afterAll(() => server.close());
