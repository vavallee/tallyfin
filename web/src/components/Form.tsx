import { useMutation } from '@tanstack/react-query';
import type { FormEvent, ReactNode } from 'react';

import { t, type Key } from '../i18n';

interface Props {
  send: (value: (name: string) => string) => Promise<unknown>;
  button: Key;
  // What to say when sending failed.
  failure: (error: unknown) => string;
  children: ReactNode;
}

// A form whose fields are sent together, once at a time.
export function Form({ send, button, failure, children }: Props) {
  const sent = useMutation({ mutationFn: send });
  const submit = (e: FormEvent<HTMLFormElement>) => {
    e.preventDefault();
    const fields = new FormData(e.currentTarget);
    sent.mutate((name) => {
      const value = fields.get(name);
      return typeof value === 'string' ? value : '';
    });
  };
  return (
    <form className="form" onSubmit={submit}>
      {children}
      {sent.isError && <p role="alert">{failure(sent.error)}</p>}
      <button type="submit" disabled={sent.isPending}>
        {t(button)}
      </button>
    </form>
  );
}
