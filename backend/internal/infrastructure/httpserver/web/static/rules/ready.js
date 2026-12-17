// What waits for you beyond the agents: an app update, boards and ports
// waiting to join, board firmware. Pure functions on /admin/v1/system and
// /admin/v1/update, no DOM.

import { appUpdate } from './updates.js';

export const boardsWaiting = (sys) => (sys?.boards?.pending || 0) + (sys?.ports?.new || 0);
export const updatesReady = (sys) => (appUpdate(sys?.update) ? 1 : 0) + (sys?.firmware_updates || 0);
