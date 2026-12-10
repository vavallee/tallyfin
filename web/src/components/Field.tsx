import type { InputHTMLAttributes } from 'react';

import { t, type Key } from '../i18n';

// A labelled input of a form, read back by its name.
export function Field({ labelKey, ...input }: { labelKey: Key } & InputHTMLAttributes<HTMLInputElement>) {
  return (
    <label>
      {t(labelKey)}
      <input required {...input} />
    </label>
  );
}
