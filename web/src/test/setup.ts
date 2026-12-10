import '@testing-library/jest-dom/vitest';

import { cleanup } from '@testing-library/react';
import { afterAll, afterEach, beforeAll } from 'vitest';

import { resetCsrfToken } from '../api/client';
import { FakeEventSource } from './events';
import { server } from './server';

Object.assign(globalThis, { EventSource: FakeEventSource });
// jsdom opens no dialog.
HTMLDialogElement.prototype.showModal = function showModal(this: HTMLDialogElement) {
  this.open = true;
};

// A request no test expects is a failure, not a silent rejection.
beforeAll(() => server.listen({ onUnhandledFrame: 'error' }));
afterEach(() => {
  server.resetHandlers();
  cleanup();
  resetCsrfToken();
  FakeEventSource.instances = [];
  document.title = '';
});
afterAll(() => server.close());
