// Docs-as-code check for diagrams. Every docs/diagrams/*.mmd source must
// parse, and every mermaid block embedded in a Markdown document must be
// tagged with its source file and match it exactly, so a diagram cannot drift
// from its source or describe something that no longer parses.
import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join, relative } from 'node:path';
import { JSDOM } from 'jsdom';

// mermaid sanitizes labels with DOMPurify, which needs a DOM; give it one
// before mermaid (and DOMPurify) load.
const { window } = new JSDOM('');
globalThis.window = window;
globalThis.document = window.document;
const { default: mermaid } = await import('mermaid');

mermaid.initialize({ startOnLoad: false });

const root = new URL('../..', import.meta.url).pathname;
const diagramsDir = join(root, 'docs/diagrams');
const failures = [];

async function parse(source, where) {
  try {
    await mermaid.parse(source);
  } catch (err) {
    failures.push(`${where}: ${err.message.split('\n')[0]}`);
  }
}

for (const name of readdirSync(diagramsDir).filter((f) => f.endsWith('.mmd'))) {
  await parse(readFileSync(join(diagramsDir, name), 'utf8'), `docs/diagrams/${name}`);
}

function markdownFiles(dir) {
  return readdirSync(dir).flatMap((entry) => {
    const path = join(dir, entry);
    if (statSync(path).isDirectory()) return markdownFiles(path);
    return entry.endsWith('.md') ? [path] : [];
  });
}

const docs = [join(root, 'SPEC.md'), join(root, 'README.md'), ...markdownFiles(join(root, 'docs'))];
const block = /(?:<!-- diagram: (\S+) -->\n)?```mermaid\n([\s\S]*?)```/g;
for (const file of docs) {
  const rel = relative(root, file);
  for (const [, source, body] of readFileSync(file, 'utf8').matchAll(block)) {
    if (!source) {
      failures.push(`${rel}: mermaid block without a <!-- diagram: docs/diagrams/NAME.mmd --> tag`);
      continue;
    }
    let expected;
    try {
      expected = readFileSync(join(root, source), 'utf8');
    } catch {
      failures.push(`${rel}: tagged source ${source} does not exist`);
      continue;
    }
    if (expected.trim() !== body.trim()) failures.push(`${rel}: block differs from ${source}`);
  }
}

if (failures.length) {
  console.error(failures.join('\n'));
  process.exit(1);
}
console.log(`diagrams ok: ${docs.length} documents checked`);
