// Builds agentctl for the tests, unless AGENTCTL names one already built.
import { execFileSync } from 'node:child_process';
import { mkdirSync } from 'node:fs';
import { agentctl, backend, runRoot } from './deck.mjs';

export default function globalSetup() {
  if (process.env.AGENTCTL) return;
  mkdirSync(runRoot, { recursive: true });
  execFileSync('go', ['build', '-o', agentctl(), './cmd/agentctl'], { cwd: backend, stdio: 'inherit', env: { ...process.env, CGO_ENABLED: '0' } });
}
