// The one HTTP client: every request the dashboard makes to the service goes
// through here (queries.js reads, commands.js writes). It draws nothing: the
// page says how to show a lost connection and an ended session (onClient).

export class ApiError extends Error {
  constructor(status, msg, data) { super(msg); this.status = status; this.data = data || {}; }
}

// What the page does when the service stops or starts answering, and when
// the session ends (401); and where the page key is kept. Until the page
// sets them, nothing, and no key.
const hooks = { connection: () => {}, expired: () => {}, key: () => '', keep: () => {} };

// onClient: the page's handlers: connection(ok) and expired(); key() and
// keep(key), which read and keep the page key in what this browser
// remembers for this address.
export function onClient({ connection, expired, key, keep }) {
  if (connection) hooks.connection = connection;
  if (expired) hooks.expired = expired;
  if (key) hooks.key = key;
  if (keep) hooks.keep = keep;
}

// The page key: the half of the session only this address can read. The
// browser sends the session cookie to every port of 127.0.0.1, so the cookie
// alone opens nothing; each request also carries this key, which the browser
// keeps for the dashboard's own address, port included.
const withKey = (headers) => ({ ...headers, 'X-Deck-Key': hooks.key() || '' });

// A login under way: every other request waits for it, so none goes out
// without the key it is about to get.
let signing = null;

// login trades the one-time code of a login link for a session: the cookie
// comes in the answer's headers, the page key in its body. It resolves to
// where the page goes next, always a path on this dashboard; with a code
// that no longer works that is the same place, which opens while an
// earlier session does.
export function login(code, next) {
  signing = (async () => {
    let d = {};
    try {
      const r = await fetch('/session', {
        method: 'POST', credentials: 'same-origin', cache: 'no-store',
        headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ code, next }),
      });
      d = await r.json().catch(() => ({}));
      if (r.ok && typeof d.key === 'string' && d.key) hooks.keep(d.key);
    } catch (e) { /* the service isn't answering: the page says so itself */ }
    return typeof d.next === 'string' && d.next.startsWith('/') && !d.next.startsWith('//') ? d.next : '/';
  })();
  return signing;
}

// While the page shows another machine (a view), it changes nothing: every
// request but a read is refused here, before it is sent, so a control that
// was left on by mistake can't act on this machine with the other one's
// data on screen. Opening and leaving a view are the two calls let through,
// and a ticket for this page's own event streams (data/events.js), which
// changes nothing on the deck: without it a stream that dropped during a
// view would stay closed until the view is left.
let viewOnly = false;
export function setViewOnly(on) { viewOnly = !!on; }
const VIEW_CALL = /^(\/admin\/v1\/machines\/[^/]+\/view(\/leave)?|\/session\/ticket)$/;
// VIEW_ONLY: the status of a request refused that way (never the service's).
export const VIEW_ONLY = 'view-only';
const refused = () => new ApiError(VIEW_ONLY, 'Read-only: leave the view to act.');

// api sends one request and resolves to the JSON answer (null when empty).
// A failure is an ApiError: status 0 when the service isn't answering, the
// service's own error message otherwise.
export async function api(method, path, body) {
  if (viewOnly && method !== 'GET' && !VIEW_CALL.test(path)) throw refused();
  if (signing) await signing;
  let r;
  try {
    r = await fetch(path, {
      method, credentials: 'same-origin', cache: 'no-store',
      headers: withKey(body !== undefined ? { 'Content-Type': 'application/json' } : {}),
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });
  } catch (e) {
    hooks.connection(false);
    throw new ApiError(0, "The service isn't answering. It may be restarting.");
  }
  if (r.status === 401) { hooks.expired(); throw new ApiError(401, 'Your session ended.'); }
  hooks.connection(true);
  const text = await r.text();
  let data = null;
  if (text) { try { data = JSON.parse(text); } catch (e) { data = null; } }
  if (!r.ok) {
    let msg = (data && data.error) || r.statusText || 'Something went wrong';
    if (r.status === 404 && path.startsWith('/admin/') && !(data && data.error)) msg = 'This service is too old for Settings: update agents deck.';
    throw new ApiError(r.status, msg, data);
  }
  return data;
}

// upload sends a file as it is (a firmware image) and resolves to the JSON
// answer, or to undefined when the session ended. A network failure rejects with
// the browser's TypeError; a refusal with an Error that has the service's
// message.
export async function upload(path, file) {
  if (viewOnly) throw refused();
  if (signing) await signing;
  const r = await fetch(path, {
    method: 'POST', credentials: 'same-origin', cache: 'no-store',
    headers: withKey({ 'Content-Type': 'application/octet-stream', 'X-File-Name': encodeURIComponent(file.name) }), body: file,
  });
  if (r.status === 401) { hooks.expired(); return undefined; }
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(data.error || r.statusText);
  return data;
}
