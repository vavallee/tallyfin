import { useMutation } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';

import { ApiError, client, unwrap } from '../api/client';
import { t } from '../i18n';
import { Dialog } from './Dialog';

interface Props {
  play: string;
  close: () => void;
  requested: () => void;
}

export function StopDialog({ play, close, requested }: Props) {
  const [message, setMessage] = useState('');
  const stop = useMutation({
    mutationFn: () =>
      unwrap(
        client.POST('/api/v1/activity/{id}/stop', {
          params: { path: { id: play } },
          body: message ? { message } : {},
        }),
      ),
    onSuccess: requested,
  });
  const send = (e: FormEvent) => {
    e.preventDefault();
    stop.mutate();
  };
  return (
    <Dialog titleKey="stop.title" close={close}>
      {stop.isSuccess ? (
        <p role="status">{t('stop.waiting')}</p>
      ) : (
        <form onSubmit={send}>
          <p className="muted">{t('stop.about')}</p>
          <label>
            {t('stop.message')}
            <input value={message} maxLength={500} onChange={(e) => setMessage(e.target.value)} />
          </label>
          {stop.isError && (
            <p role="alert">{(stop.error instanceof ApiError && stop.error.detail) || t('stop.failed')}</p>
          )}
          <button type="submit" disabled={stop.isPending}>
            {t('stop.send')}
          </button>
        </form>
      )}
    </Dialog>
  );
}
