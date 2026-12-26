// The demo deck for the screenshot tests: `agentctl serve --demo --still` in
// a folder of its own, started and stopped by the tests themselves.
//
// It never reaches the deck you use: its own data folder (AGENTSTERM_HOME),
// HOME, TMPDIR and TMUX_TMPDIR, all under one run folder; its own tmux server
// name and a tmux that always fails first in PATH; no device listener, so no
// certificate authority key and no Keychain; AGENTSTERM_TEST_GUARD set, so a
// path that would still reach the Keychain or the deck's tmux server panics
// instead; and the dashboard on 127.0.0.1 on a free port.

import { spawn } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import http from 'node:http';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
export const runRoot = path.join(here, '..', '.run');
export const backend = path.join(here, '..', '..', '..', 'backend');

// Where the decks' folders go: E2E_DIR when set (a short path: the daemon's
// socket path has to stay under 100 bytes), else the system's temp folder.
const base = () => process.env.E2E_DIR || os.tmpdir();

// The agentctl to test: AGENTCTL when set, else the one global-setup built.
export const agentctl = () => process.env.AGENTCTL || path.join(runRoot, 'agentctl');

function freePort() {
  return new Promise((resolve, reject) => {
    const s = net.createServer();
    s.unref();
    s.on('error', reject);
    s.listen(0, '127.0.0.1', () => {
      const { port } = s.address();
      s.close(() => resolve(port));
    });
  });
}

// A request to the daemon over its unix socket, as the agentctl CLI does.
function local(sock, method, p) {
  return new Promise((resolve, reject) => {
    const req = http.request({ socketPath: sock, method, path: p, headers: { 'Content-Type': 'application/json' } }, (res) => {
      let body = '';
      res.on('data', (c) => { body += c; });
      res.on('end', () => {
        if (res.statusCode >= 300) return reject(new Error(`${method} ${p}: ${res.statusCode} ${body}`));
        try { resolve(body ? JSON.parse(body) : null); } catch (e) { reject(e); }
      });
    });
    req.on('error', reject);
    req.end();
  });
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// startDeck starts a demo deck and waits until its dashboard answers. Stop it
// with deck.stop().
export async function startDeck() {
  const dir = mkdtempSync(path.join(base(), 'deck-'));
  const data = path.join(dir, 'data'), home = path.join(dir, 'home'), bin = path.join(dir, 'bin');
  const tmp = path.join(dir, 'tmp'), tmuxTmp = path.join(dir, 'tmux');
  for (const d of [data, home, bin, tmp, tmuxTmp]) mkdirSync(d, { recursive: true, mode: 0o700 });
  writeFileSync(path.join(bin, 'tmux'), "#!/bin/sh\necho 'test deck: no tmux here' >&2\nexit 1\n", { mode: 0o700 });
  const port = await freePort();
  const addr = `127.0.0.1:${port}`;
  const tmuxName = `agentsdeck-e2e-${process.pid}-${port}`;
  writeFileSync(path.join(data, 'config.json'), JSON.stringify({ deviceAddr: '', localAddr: addr, tmuxSocket: tmuxName }), { mode: 0o600 });

  const drop = new Set(['AGENTSTERM_HOME', 'AGENTSTERM_SOCK', 'AGENTSTERM_ID', 'AGENTSTERM_TMUX_SOCKET', 'AGENTSTERM_LOCAL_ADDR',
    'HOME', 'PATH', 'TMPDIR', 'TMUX', 'TMUX_PANE', 'TMUX_TMPDIR', 'CLAUDE_CONFIG_DIR', 'CODEX_HOME', 'ZDOTDIR',
    'XDG_CONFIG_HOME', 'XDG_DATA_HOME', 'XDG_STATE_HOME', 'XDG_CACHE_HOME', 'XDG_RUNTIME_DIR']);
  const env = Object.fromEntries(Object.entries(process.env).filter(([k]) => !drop.has(k)));
  Object.assign(env, {
    AGENTSTERM_HOME: data, HOME: home, TMPDIR: tmp, TMUX_TMPDIR: tmuxTmp,
    // Only the system's own tools: nothing from where you installed agentctl
    // or anything else, so what the pages say doesn't depend on the machine.
    PATH: [bin, '/usr/bin', '/bin', '/usr/sbin', '/sbin'].join(path.delimiter),
    AGENTSTERM_TMUX_SOCKET: tmuxName, AGENTSTERM_LOCAL_ADDR: addr, AGENTSTERM_TEST_GUARD: '1',
    TZ: 'UTC', LANG: 'en_US.UTF-8',
  });
  const log = path.join(data, 'agentd.log');
  const proc = spawn(agentctl(), ['serve', '--demo', '--still', '--log', log], { env, stdio: 'ignore' });
  let exited = null;
  proc.on('exit', (code, sig) => { exited = sig || code; });

  const sock = sockPath(data);
  const url = `http://${addr}`;
  for (let i = 0; ; i++) {
    if (exited !== null) throw new Error(`the demo deck exited (${exited}):\n${tail(log)}`);
    // Up: the dashboard answers and the daemon's socket is there.
    const up = await fetch(`${url}/settings`).then((r) => r.ok, () => false);
    if (up && existsSync(sock)) break;
    if (i === 200) { proc.kill('SIGKILL'); throw new Error(`the demo deck didn't come up:\n${tail(log)}`); }
    await sleep(100);
  }

  return {
    url, dir,
    // loginURL is a one-time link that signs the browser in, as `agentctl web` makes.
    async loginURL() {
      // The socket file appears a moment before the daemon answers on it.
      for (let i = 0; ; i++) {
        try {
          const r = await local(sock, 'POST', '/local/login-code');
          return `${url}/login?code=${encodeURIComponent(r.code)}`;
        } catch (e) {
          if (i === 50 || exited !== null) throw e;
          await sleep(100);
        }
      }
    },
    async stop() {
      if (exited === null) {
        const gone = new Promise((r) => proc.once('exit', r));
        proc.kill('SIGTERM');
        await Promise.race([gone, sleep(5000)]);
        if (exited === null) { proc.kill('SIGKILL'); await gone; }
      }
      rmSync(dir, { recursive: true, force: true });
    },
  };
}

// sockPath is paths.Socket in the daemon: the data folder, or the temp folder
// with a hashed name when the path is too long for a unix socket.
function sockPath(data) {
  const p = path.join(data, 'agentd.sock');
  if (p.length < 100) return p;
  throw new Error(`the deck's folder is too deep for its socket (${p.length} bytes): set E2E_DIR to a shorter folder`);
}

function tail(file) {
  try { return readFileSync(file, 'utf8').split('\n').slice(-30).join('\n'); } catch { return '(no log)'; }
}
