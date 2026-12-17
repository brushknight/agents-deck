// What an agent's critter (or pet) does, from its state: its pose. Pure
// functions, no DOM; the art (art/critter.js, art/pets.js) draws the pose.
import { now } from './clock.js';
import { hungry } from './agent.js';

// status → sprite pose
export const POSE = { running: 'run', waiting: 'wait', error: 'err', idle: 'idle', starting: 'start', exited: 'exit' };
// A running agent's pose follows its tool; a just-finished one hops for a bit.
export const CELEBRATE_MS = 6000;
export const TOOL_POSE = {
  read: 'read', grep: 'read', glob: 'read', ls: 'read',
  edit: 'write', write: 'write', multiedit: 'write', notebookedit: 'write',
  bash: 'bash', bashoutput: 'bash', killshell: 'bash', killbash: 'bash',
  webfetch: 'web', websearch: 'web', todowrite: 'plan', task: 'delegate', agent: 'delegate', compact: 'compact',
};
export const poseOf = (a) => {
  if (a.status === 'running') {
    const tool = (a.activity?.tool || '').toLowerCase();
    return tool ? TOOL_POSE[tool] || 'run' : 'think';
  }
  if (a.status === 'idle' && a.statusSince && now() - Date.parse(a.statusSince) < CELEBRATE_MS) return 'celebrate';
  if (hungry(a)) return 'hungry';
  return POSE[a.status] || 'idle';
};

// tileClass: the look of an agent's tile on the deck (and the map): wait,
// err, hungry, idle or run.
export function tileClass(a) {
  if (a.status === 'waiting') return 'wait';
  if (a.status === 'error') return 'err';
  if (hungry(a)) return 'hungry';
  if (['idle', 'starting', 'exited'].includes(a.status)) return 'idle';
  return 'run';
}
