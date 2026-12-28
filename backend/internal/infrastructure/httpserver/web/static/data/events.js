// The event streams: the only place the dashboard opens an EventSource.
// Pages subscribe to an event by name and get its data, parsed; a message
// that isn't JSON is dropped. A stream the browser gave up on opens again
// after 3 seconds.
//
// The browser opens an EventSource without the page's headers, so a stream
// can't carry the page key. It carries a one-time ticket instead, asked for
// with the key just before (POST /session/ticket). The browser's own retry
// sends the spent ticket again and is refused, which closes the stream:
// the 3 seconds' reopening then asks for a new one.
//
//   deckEvents   /v1/events: state (the whole deck, on every change),
//                traffic (one message between agents), map (links or
//                positions changed), machines (a machine of the workspace
//                came, went or has calls waiting: {machines})
//   adminEvents  /admin/v1/events: system, telegram (a chat asked, was
//                approved or denied: no data), job (a job's progress)

import { api } from './client.js';

// stream: one EventSource and its subscribers. kinds maps each event to
// 'json' (parsed) or 'signal' (called with nothing).
function stream(path, kinds) {
  const subs = new Map(Object.keys(kinds).map((k) => [k, []]));
  let es = null;
  async function open() {
    if (es) es.close();
    let pass;
    try {
      pass = (await api('POST', '/session/ticket')).ticket;
    } catch (e) {
      if (e.status !== 401) setTimeout(open, 3000); // the session ended: the page says so, nothing to retry
      return;
    }
    es = new EventSource(`${path}?ticket=${encodeURIComponent(pass)}`);
    for (const [name, kind] of Object.entries(kinds)) {
      es.addEventListener(name, (e) => {
        let data;
        if (kind === 'json') { try { data = JSON.parse(e.data); } catch (x) { return; } }
        for (const fn of subs.get(name)) fn(data);
      });
    }
    es.onerror = () => { if (es.readyState === EventSource.CLOSED) setTimeout(open, 3000); };
  }
  // on: fn(data) runs for every event of that name.
  const on = (name, fn) => { subs.get(name).push(fn); };
  return { on, open };
}

export const deckEvents = stream('/v1/events', { state: 'json', traffic: 'json', map: 'json', machines: 'json' });
export const adminEvents = stream('/admin/v1/events', { system: 'json', telegram: 'signal', job: 'json' });
