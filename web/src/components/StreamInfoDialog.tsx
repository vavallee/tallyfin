import { useQuery } from '@tanstack/react-query';

import { client, unwrap } from '../api/client';
import { t } from '../i18n';
import { Dialog } from './Dialog';

// The stored session document, written as text: nothing in it is markup.
export function StreamInfoDialog({ play, close }: { play: string; close: () => void }) {
  const info = useQuery({
    queryKey: ['stream-info', play],
    queryFn: () => unwrap(client.GET('/api/v1/activity/{id}/stream-info', { params: { path: { id: play } } })),
  });
  return (
    <Dialog titleKey="info.title" close={close}>
      <p className="muted">{t('info.about')}</p>
      {info.isError && <p role="alert">{t('info.failed')}</p>}
      {info.data && <pre>{JSON.stringify(info.data.session, null, 2)}</pre>}
    </Dialog>
  );
}
