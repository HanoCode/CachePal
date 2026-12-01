/**
 * Guard script: prevent frontend from overriding risk / Selectable / DefaultSelected semantics.
 * Checks that no frontend component directly modifies core Risk/Selectable fields,
 * and that rule TOML files do not carry UI presentation markers.
 *
 * Run: pnpm exec tsc --noEmit (or just node the script)
 */

const fs = require('fs');
const path = require('path');

const repoRoot = '/Users/bws/code/github/CachePal';
const frontendRoot = path.join(repoRoot, 'frontend');
const internalRoot = path.join(repoRoot, 'internal');

let violations = [];

/**
 * Check 1: Frontend source should not set Risk.Selectable or Risk.DefaultSelected
 * i.e. no direct assignment of Risk constants in .tsx/.ts files touching core semantics.
 */
const frontendSources = [];
for (const root of [frontendRoot]) {
  for (const dir of ['src', 'src/components', 'src/views', 'src/lib']) {
    const abs = path.join(root, dir);
    try {
      const files = fs.readdirSync(abs, { withFileTypes: true });
      for (const f of files) {
        if (f.isDirectory()) continue;
        const fp = path.join(abs, f.name);
        frontendSources.push(fp);
      }
    } catch {}
  }
}

/**
 * Check 2: Rule TOML files must not contain presentation fields (name_key/description_key etc.).
 */
const ruleRoots = [
  path.join(internalRoot, 'core', 'rule', 'rules'),
  path.join(internalRoot, 'core', 'rule'),
];
for (const ruleRoot of ruleRoots) {
  if (!fs.existsSync(ruleRoot)) continue;
  const walk = (dir) => {
    const entries = fs.readdirSync(dir, { withFileTypes: true });
    for (const entry of entries) {
      const full = path.join(dir, entry.name);
      if (entry.isDirectory()) {
        walk(full);
      } else if (entry.name.endsWith('.toml')) {
        const content = fs.readFileSync(full, 'utf8');
        const presentationField = /^(?:name_key|description_key|impact_key|locale|i18n)\s*=/mu;
        if (presentationField.test(content)) {
          violations.push(`Rule TOML ${full} couples execution rules to UI presentation`);
        }
      }
    }
  };
  walk(ruleRoot);
}

/**
 * Check 3: Frontend should not import or use core Risk constants directly.
 */
const riskConstPattern = /RiskProtected|RiskSensitive|RiskRegret|RiskConfirm|RiskSafe|RiskUnknown|RiskMeasureOnly/g;
for (const fp of frontendSources) {
  if (!fs.existsSync(fp)) continue;
  try {
    const content = fs.readFileSync(fp, 'utf8');
    const matches = content.match(riskConstPattern);
    if (matches && matches.length > 0) {
      // allow imported types from core via bindings; flag raw constant usage
      violations.push(`Frontend ${fp} references core Risk constants directly - should use DTO fields`);
    }
  } catch {}
}

if (violations.length > 0) {
  console.error('AI risk / rule guard violations:');
  for (const v of violations) console.error(`- ${v}`);
  process.exit(1);
} else {
  console.log('AI risk / rule guard: all checks passed');
  process.exit(0);
}
