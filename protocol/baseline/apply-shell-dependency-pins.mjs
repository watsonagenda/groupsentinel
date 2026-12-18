import fs from 'node:fs';

const [versionsPath, packagePath] = process.argv.slice(2);
if (!versionsPath || !packagePath) {
  throw new Error('Usage: node apply-shell-dependency-pins.mjs <versions.json> <package.json>');
}

const versions = JSON.parse(fs.readFileSync(versionsPath, 'utf8'));
const pkg = JSON.parse(fs.readFileSync(packagePath, 'utf8'));
const dependencies = pkg.dependencies ?? {};
if (Object.keys(dependencies).length === 0) {
  throw new Error('Release package has no production dependencies');
}
if (pkg.overrides !== undefined) {
  throw new Error('Release package already defines overrides; reconcile them upstream first');
}

const remainingPins = new Map(Object.entries(versions));
for (const [name, version] of remainingPins) {
  if (!/^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/.test(version)) {
    throw new Error(`${name} baseline version is not exact: ${version}`);
  }
}

for (const name of Object.keys(dependencies)) {
  const version = remainingPins.get(name);
  if (!version) {
    throw new Error(`Missing baseline pin for direct dependency: ${name}`);
  }
  dependencies[name] = version;
  remainingPins.delete(name);
}

pkg.dependencies = dependencies;
pkg.overrides = Object.fromEntries(remainingPins);
fs.writeFileSync(packagePath, `${JSON.stringify(pkg, null, 2)}\n`);
