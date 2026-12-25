#!/usr/bin/env node
// Copies the built web app to where `go build -tags embedfrontend` picks it up.
import { cp, rm } from 'node:fs/promises'
import { resolve } from 'node:path'

const root = resolve(import.meta.dirname, '..')
const from = resolve(root, 'frontend', 'dist')
const to = resolve(root, 'backend', 'internal', 'webui', 'dist')

await rm(to, { recursive: true, force: true })
await cp(from, to, { recursive: true })
