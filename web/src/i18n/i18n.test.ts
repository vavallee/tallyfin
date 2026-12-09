import { describe, expect, it } from 'vitest';

import { t } from './index';

describe('t', () => {
  it('returns the English string of the key', () => {
    expect(t('app.name')).toBe('Tallyfin');
  });

  it('puts values where the string names them', () => {
    expect(t('error.reference', { id: 'abc' })).toBe('Reference: abc');
  });

  it('leaves a name with no value as written', () => {
    expect(t('error.reference')).toBe('Reference: {id}');
  });
});
