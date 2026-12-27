// The event streams: the only place the dashboard opens an EventSource.
// Pages subscribe to an event by name and get its data, parsed; a message
// that isn't JSON is dropped. A stream the browser gave up on opens again
// after 3 seconds.
//
//   deckEvents   /v1/events: state (the whole deck, on every change),
//                traffic (one message between agents), map (links or
//                positions changed), machines (a machine of the workspace
//                came, went or has calls waiting: {machines})
//   adminEvents  /admin/v1/events: system, telegram (a chat asked, was
//                approved or denied: no data), job (a job's progress)

// stream: one EventSource and its subscribers. kinds maps each event to
// 'json' (parsed) or 'signal' (called with nothing).
function stream(path, kinds) {
  const subs = new Map(Object.keys(kinds).map((k) => [k, []]));
  let es = null;
  function open() {
    if (es) es.close();
    es = new EventSource(path);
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
