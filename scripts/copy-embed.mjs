#!/usr/bin/env node
// Copies the built frontend SPA (frontend/dist) into the Go embed source tree
// (backend/internal/webui/dist) so it can be compiled into the binary with
// `go build -tags embedfrontend`. Uses only Node's built-in fs so it works on
// Windows, macOS and Linux without extra dependencies.
import { cp, rm } from 'node:fs/promises';
import { resolve } from 'node:path';

const ROOT = resolve(import.meta.dirname, '..');
const SRC = resolve(ROOT, 'frontend', 'dist');
const DST = resolve(ROOT, 'backend', 'internal', 'webui', 'dist');

async function main() {
  await rm(DST, { recursive: true, force: true });
  await cp(SRC, DST, { recursive: true });
  // eslint-disable-next-line no-console
  console.log(`✓ Copied ${SRC} → ${DST}`);
}

await main().catch(err => {
  // eslint-disable-next-line no-console
  console.error('✗ copy-embed failed:', err);
  process.exit(1);
});
