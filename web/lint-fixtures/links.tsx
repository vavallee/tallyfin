export function Links({ url, label }: { url: string; label: string }) {
  return (
    <>
      <a href="https://jellyfin.org" target="_blank">
        {label}
      </a>
      <a href="https://jellyfin.org" rel="noopener">
        {label}
      </a>
      <a href={url}>{label}</a>
      <a href={url} target="_blank" rel="noreferrer">
        {label}
      </a>
    </>
  );
}

export function open(url: string) {
  window.open(url);
}
