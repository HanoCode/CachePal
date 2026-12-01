/**
 * Enforces CachePal's shared visual language in frontend source.
 * Adapted from MangoDisk's style-system gate for React/TSX: components consume
 * semantic tokens, literal colors stay in the theme files, and hover states
 * never move or resize controls.
 *
 * Run: node scripts/check-style-system.mjs [--update-baseline]
 * Baseline records pre-existing native-title usages; any new violation fails.
 */
import { existsSync, readFileSync, readdirSync, writeFileSync } from 'node:fs';
import { extname, join, relative, resolve } from 'node:path';

const projectRoot = resolve(import.meta.dirname, '..');
const sourceRoot = join(projectRoot, 'frontend/src');
const baselinePath = join(projectRoot, 'scripts/style-baseline.json');
const themePrefix = 'frontend/src/styles/';
const updateBaseline = process.argv.includes('--update-baseline');
const sourceExtensions = new Set(['.tsx', '.ts', '.css']);

// Brand artwork, QR backdrops, and computed chart tints legitimately carry
// literal colors. Everywhere else must consume a semantic token.
const literalColorAllowlist = new Set([
  'frontend/src/components/BrandMark.tsx',
  'frontend/src/components/AboutModal.tsx',
  'frontend/src/components/CommunityModal.tsx',
  'frontend/src/components/SourceCard.tsx',
]);

const palette =
  'slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose';

const checks = [
  {
    id: 'palette',
    pattern: new RegExp(String.raw`\b(?:bg|text|border|ring|shadow|fill|stroke)-(?:${palette})-\d{2,3}\b`, 'gu'),
    reason: 'use a semantic theme token instead of a fixed Tailwind palette color',
    skipTheme: false,
  },
  {
    id: 'literal-color',
    pattern: /#[\da-f]{3,8}\b|(?:rgb|hsl|oklch|oklab|lab|lch)a?\s*\(/giu,
    reason: 'define literal colors in tokens.css and consume a semantic token',
    skipTheme: true,
  },
  {
    id: 'hover-move',
    pattern: /\b(?:hover|active):(?:-?translate-[^\s"'`]+|-?scale-[^\s"'`]+)/gu,
    reason: 'interactive states must not translate or scale controls',
    skipTheme: false,
  },
  {
    id: 'native-title',
    pattern: /<(?:div|span|button|a|p|li|td|th|img|section|strong|small|h[1-6])\b[^>]{0,300}?\btitle=/gu,
    reason: 'use a Tooltip instead of a native title attribute',
    skipTheme: false,
  },
];

const found = new Map();
for (const path of collectFiles(sourceRoot)) {
  const displayPath = relative(projectRoot, path).replaceAll('\\', '/');
  const inTheme = displayPath.startsWith(themePrefix);
  const content = readFileSync(path, 'utf8');
  for (const check of checks) {
    if (check.skipTheme && inTheme) continue;
    if (check.id === 'literal-color' && literalColorAllowlist.has(displayPath)) continue;
    for (const match of content.matchAll(check.pattern)) {
      const line = content.slice(0, match.index).split(/\r?\n/u).length;
      const key = `${displayPath}|${check.id}|${match[0]}`;
      const entry = found.get(key) ?? { key, count: 0, file: displayPath, line, reason: check.reason };
      entry.count += 1;
      found.set(key, entry);
    }
  }
}

const current = Object.fromEntries([...found.values()].map(entry => [entry.key, entry.count]));
if (updateBaseline) {
  writeFileSync(baselinePath, `${JSON.stringify(current, null, 2)}\n`);
  console.log(`Style baseline updated: ${found.size} known entries`);
  process.exit(0);
}

const baseline = existsSync(baselinePath) ? JSON.parse(readFileSync(baselinePath, 'utf8')) : {};
const violations = [...found.values()]
  .filter(entry => entry.count > (baseline[entry.key] ?? 0))
  .map(entry => `${entry.file}:${entry.line}: ${entry.reason} (${entry.count} found, ${baseline[entry.key] ?? 0} in baseline)`);

if (violations.length > 0) {
  console.error('Style system validation failed:');
  for (const violation of violations) console.error(`- ${violation}`);
  process.exit(1);
}
console.log(`Style system validation passed (${found.size} known entries baselined)`);

function collectFiles(directory) {
  return readdirSync(directory, { withFileTypes: true }).flatMap(entry => {
    const path = join(directory, entry.name);
    if (entry.isDirectory()) return collectFiles(path);
    return entry.isFile() && sourceExtensions.has(extname(entry.name)) ? [path] : [];
  });
}
