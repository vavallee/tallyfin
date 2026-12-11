import { useState } from 'react';

// The picture of an item, left out when there is none.
export function Artwork({ server, item }: { server: number; item: string }) {
  const [missing, setMissing] = useState(false);
  if (missing) return null;
  const src = `/api/v1/images/${server}/${encodeURIComponent(item)}/Primary?maxWidth=200`;
  return <img className="art" src={src} alt="" onError={() => setMissing(true)} />;
}
