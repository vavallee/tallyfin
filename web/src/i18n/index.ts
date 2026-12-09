// Translations: English only for now (docs/SCOPE.md 6). Another language is
// another table with the keys of this one.
import { en } from './en';

export type Key = keyof typeof en;

export function t(key: Key, values: Record<string, string> = {}): string {
  return en[key].replace(/\{(\w+)\}/g, (written, name: string) => values[name] ?? written);
}
