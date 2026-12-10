// An icon for the kind of player, worked out from the client's name: Jellyfin
// reports no platform.
import { t, type Key } from '../i18n';

const KINDS: [RegExp, Key, string][] = [
  [/web/i, 'platform.web', 'M3 5h18v14H3zM3 9h18'],
  [/android tv|tv|roku|kodi|chromecast|webos|tizen/i, 'platform.tv', 'M3 5h18v12H3zM8 21h8'],
  [/android|ios|mobile|swiftfin|findroid|finamp/i, 'platform.mobile', 'M7 3h10v18H7zM11 18h2'],
];

export function Platform({ client }: { client: string }) {
  const [, name, path] = KINDS.find(([pattern]) => pattern.test(client)) ?? [null, 'platform.other', 'M8 5l11 7-11 7z'];
  return (
    <svg className="platform" viewBox="0 0 24 24" role="img" aria-label={t(name)}>
      <path d={path} />
    </svg>
  );
}
