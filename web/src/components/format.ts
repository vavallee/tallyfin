// How numbers and times are written.

export function duration(seconds: number): string {
  const h = Math.floor(seconds / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  const two = (n: number) => String(n).padStart(2, '0');
  const rest = two(Math.floor(seconds % 60));
  return h > 0 ? `${h}:${two(m)}:${rest}` : `${m}:${rest}`;
}

export function bitrate(bitsPerSecond: number): string {
  return `${(bitsPerSecond / 1_000_000).toFixed(1)} Mbps`;
}

export function day(at: Date): string {
  return at.toLocaleDateString('en', { year: 'numeric', month: 'short', day: 'numeric' });
}

export function clock(at: Date): string {
  return at.toLocaleTimeString('en', { hour: '2-digit', minute: '2-digit' });
}
