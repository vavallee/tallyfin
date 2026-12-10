import { useEffect, useId, useRef, type ReactNode } from 'react';

import { t, type Key } from '../i18n';

// A modal dialog, closed by its button or Escape.
export function Dialog({ titleKey, close, children }: { titleKey: Key; close: () => void; children: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null);
  const heading = useId();
  useEffect(() => {
    if (!ref.current?.open) ref.current?.showModal();
  }, []);
  return (
    <dialog ref={ref} aria-labelledby={heading} onClose={close}>
      <h2 id={heading}>{t(titleKey)}</h2>
      {children}
      <button type="button" onClick={close}>
        {t('dialog.close')}
      </button>
    </dialog>
  );
}
