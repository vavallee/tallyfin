export function Allowed({ url, label }: { url: string; label: string }) {
  return (
    <div className="box" title={label}>
      <a href="#main">{label}</a>
      <a href={url} target="_blank" rel="noreferrer noopener">
        {label}
      </a>
      <img src={url} alt="" />
      {' · '}
    </div>
  );
}
