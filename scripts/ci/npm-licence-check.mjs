// Fails when a package of an npm lock file has a licence that is not known to
// be compatible with GPL-3.0, or names none. The npm half of licence-check.sh.
//
// Usage: node npm-licence-check.mjs <package-lock.json>
import { readFileSync } from 'node:fs';

// An allow-list, so a licence nobody has considered fails. Add one only if it
// is compatible with GPL-3.0.
const allowed = new Set([
  '0BSD', 'Apache-2.0', 'BlueOak-1.0.0', 'BSD-2-Clause', 'BSD-3-Clause', 'CC-BY-4.0', 'CC0-1.0',
  'GPL-3.0-only', 'GPL-3.0-or-later', 'ISC', 'MIT', 'MIT-0', 'MPL-2.0', 'Python-2.0', 'Unlicense', 'Zlib',
]);

// An SPDX expression passes when one side of every OR does, and both sides of
// every AND. Expressions that nest further than this fail.
function passes(expression) {
  return expression
    .replace(/^\(|\)$/g, '')
    .split(' OR ')
    .some((choice) => choice.split(' AND ').every((id) => allowed.has(id)));
}

const lock = JSON.parse(readFileSync(process.argv[2], 'utf8'));
const refused = Object.entries(lock.packages)
  .filter(([path, pkg]) => path !== '' && !pkg.link && !(typeof pkg.license === 'string' && passes(pkg.license)))
  .map(([path, pkg]) => `${path}@${pkg.version}: ${pkg.license ?? 'no licence'}`);

if (refused.length > 0) {
  console.error(`licences not on the allow-list:\n${refused.join('\n')}`);
  process.exit(1);
}
console.log('npm licences compatible with GPL-3.0');
