// What the Boards pages' buttons do, and what each of those pages reads
// (pages/BoardsPage.js, BoardPage.js, NewBoardPage.js, FlashPage.js; a
// board's Wi-Fi on Network too). They toast, redraw and move to another
// address, so they live here and go in as commands; so does the state the
// pages share: the open Wi-Fi form, a file on its way (store.file), the
// Bluetooth adds and the new-board flow (store.nb).
//
// BoardActions(ctx):
//   store      the page's state (S in pages/app.js)
//   busy(button, fn, done), toast(msg, bad), load(what), loadAll(...names)
//   showSystem(system)   the menu's counts follow
//   draw(force)          draws the open page again
//   go(address)          opens another address (the page has the browser)
//   patch(body, button)  PATCH /admin/v1/settings (the magic trick's corners)
//   putJob(job)          keeps the newest news of a job
// It returns the commands (wifiForm, deviceAction, updateDevice, btPoll...)
// and each page's props: boardsProps, boardProps, newBoardProps, flashProps.

import { WifiForm } from '../molecules/WifiForm.js';
import { MAX_FILE, firmwareOffers } from '../rules/firmware.js';
import * as queries from '../data/queries.js';
import * as commands from '../data/commands.js';

export function BoardActions(ctx) {
  const { store: S, busy, toast, load, loadAll, showSystem, draw, go, patch, putJob } = ctx;

  async function deviceAction(d, action, body, btnEl, okMsg) {
    const r = await busy(btnEl, () => commands.deviceAction(d.id, action, body), okMsg);
    await loadAll('devices', 'system');
    showSystem(S.system);
    if (action === 'remove' && r !== undefined && S.page === 'board' && S.arg === d.id) { go(d.kind === 'network' ? '#network' : '#boards'); return r; }
    draw(true);
    return r;
  }

  // updateDevice installs what the board's line offers: the latest release,
  // or the build made on this computer (source local).
  async function updateDevice(d, btnEl) {
    const st = d.status || d.update || {};
    const body = st.source === 'local' ? { source: 'local', version: st.latest || st.version } : {};
    const job = await busy(btnEl, () => commands.deviceAction(d.id, 'update', body));
    if (job && job.id) {
      putJob(job);
      go(`#flash/${job.id}`);
    }
  }

  // wifiForm: another Wi-Fi for a board (molecules/WifiForm.js), on Network
  // and on a board's page.
  const wifiForm = (d, onDone) => WifiForm({
    device: d, ssid: S.settings?.wifi?.ssid || S.devices?.wifiDefault || '',
    onCancel: () => { S.open.wifi = ''; draw(); },
    onSend: async (ssid, password) => {
      const r = await commands.deviceWifi(d.id, ssid, password);
      S.open.wifi = '';
      toast(r?.message || 'Sent');
      if (onDone) await onDone();
      draw(true);
    },
  }).el;

  // A firmware file picked on this computer (molecules/FileButton.js), read
  // by the service, then installed once you confirm (molecules/FirmwareFile.js).
  // t is its target (rules/firmware.js); its state is S.file[t.key].
  async function uploadFile(t, f) {
    const st = { stage: 'reading', name: f.name, size: f.size };
    S.file[t.key] = st;
    draw(true);
    if (f.size > MAX_FILE) { st.stage = 'error'; st.error = 'The file is bigger than 32 MB, more than any board\'s flash.'; draw(true); return; }
    try {
      const data = await commands.firmwareFileSend(t.base, f);
      if (data === undefined) { delete S.file[t.key]; return; } // the session ended
      Object.assign(st, { stage: 'confirm', up: data, version: data.version || '' });
    } catch (e) {
      st.stage = 'error';
      st.error = e instanceof TypeError ? 'The service isn\'t answering. It may be restarting.' : e.message;
    }
    if (S.file[t.key] === st) draw(true);
  }

  async function installFile(t, st, btnEl) {
    const input = document.querySelector(`#fv-${CSS.escape(t.key)}`);
    const version = input ? input.value.trim() : st.version;
    if (st.up.via === 'wifi' && !version) { st.error = 'Give the version the firmware reports.'; draw(true); input?.focus(); return; }
    st.error = '';
    const job = await busy(btnEl, async () => {
      try {
        return await commands.firmwareFileInstall(t.base, t.port ? { file: st.up.file } : { file: st.up.file, version });
      } catch (e) {
        if (e.status === 409 && e.data.job) return queries.job(e.data.job);
        st.error = e.message;
        draw(true);
        return undefined;
      }
    });
    if (job && job.id) {
      delete S.file[t.key];
      putJob(job);
      t.onJob?.(job);
      go(`#flash/${job.id}`);
    }
  }

  const closeFile = (key) => { delete S.file[key]; draw(true); };

  async function portAction(p, action, body, btnEl, okMsg) {
    const r = await busy(btnEl, () => commands.portAction(p.id, action, body), okMsg);
    await loadAll('ports', 'system');
    showSystem(S.system);
    draw(true);
    return r;
  }

  const cancelJob = (id, el) => busy(el, () => commands.jobCancel(id));

  // ---- Bluetooth: looking for boards, and adding one --------------------------------------------

  async function btScan(on, el) {
    await busy(el, () => commands.bluetoothScan(on)); // a refusal says why in a toast
    await loadAll('bt', 'btBoards');
    draw(true);
  }

  // btAddFor: add a board you already have over Bluetooth, from its own page:
  // look for it (a few seconds at most), then add it as Look for boards does.
  async function btAddFor(d, el) {
    if (!S.bt?.available) { toast(S.bt?.why || 'Bluetooth isn\'t available on this computer.', true); return; }
    S.btFind[d.id] = true;
    draw(true);
    try {
      if (!S.bt.scanning) await commands.bluetoothScan(true);
      for (let i = 0; i < 24; i++) {
        await loadAll('bt', 'btBoards');
        const b = (S.btBoards?.boards || []).find((x) => x.device === d.id);
        if (b) {
          delete S.btFind[d.id];
          if (b.added) { toast(`${d.name} is linked over Bluetooth already.`); return; }
          await btAddBoard(b, el);
          return;
        }
        await new Promise((r) => setTimeout(r, 500));
      }
      toast(`${d.name} didn't show up over Bluetooth. Bring it closer and check Bluetooth is on in its drawer (pull down from the top of its screen).`, true);
    } catch (e) {
      if (e.status !== 401) toast(e.message, true);
    } finally {
      delete S.btFind[d.id];
      draw(true);
    }
  }

  async function btAddBoard(b, el) {
    const scope = S.btScope[b.id] || 'act';
    let job;
    try {
      if (el) el.disabled = true;
      job = await commands.bluetoothAdd(b.id, scope);
    } catch (e) {
      if (e.status === 409 && e.data.job) job = await queries.job(e.data.job).catch(() => null);
      else if (e.status !== 401) toast(e.message, true);
    } finally {
      if (el && el.isConnected) el.disabled = false;
    }
    if (job && job.id) { putJob(job); S.btAdd[b.id] = job.id; draw(true); }
  }

  // btPoll: while it looks for boards over Bluetooth, the list follows (the
  // page calls it every 2 seconds).
  async function btPoll() {
    if (document.hidden || S.page !== 'boards' || S.arg !== 'add' || !S.bt?.scanning) return;
    await loadAll('bt', 'btBoards');
    if (S.page === 'boards') draw(false);
  }

  // ---- New board, and any flash in progress --------------------------------------------------

  async function nbIdentify() {
    const nb = S.nb;
    nb.step = 2; nb.identity = null; nb.error = null; nb.looking = true;
    draw();
    try {
      nb.identity = await commands.portIdentify(nb.port);
      const id = nb.identity;
      const offers = firmwareOffers(id);
      if (id.board) nb.choice = id.board.board;
      else if (id.source === 'session' && id.local?.length) nb.choice = id.local[0].board;
      else if (offers.length === 1) nb.choice = offers[0].board;
    } catch (e) {
      nb.error = e;
    }
    nb.looking = false;
    if (S.nb === nb) draw();
  }

  async function nbRegister(p, el) {
    const r = await busy(el, () => commands.portRegister(p.id));
    if (!r) return;
    await load('ports');
    nbIdentify();
  }

  async function nbInstall(btnEl, offer) {
    const nb = S.nb;
    const body = offer && offer.source === 'local' ? { board: offer.board, version: offer.version, source: 'local' } : { board: nb.choice };
    const job = await busy(btnEl, () => commands.portFlash(nb.port, body));
    if (job && job.id) {
      putJob(job);
      nb.job = job.id;
      go(`#flash/${job.id}`);
    }
  }

  // retryFlash: a USB install that failed, once more with the same firmware.
  async function retryFlash(j, el) {
    const job = await busy(el, () => commands.portFlash(j.port,
      j.source === 'local' ? { board: j.board, version: j.version, source: 'local' } : { board: j.board, version: j.version }));
    if (job?.id) { putJob(job); if (S.nb) S.nb.job = job.id; go(`#flash/${job.id}`); }
  }

  // ---- the Boards pages: what they read and do --------------------------------------------------

  const syncJobs = () => { for (const j of S.jobList?.jobs || []) putJob(j); };
  // What the Boards pages and a board's page share: the Bluetooth adds.
  const btProps = () => ({
    bt: S.bt, btBoards: S.btBoards, btAdd: S.btAdd, btFind: S.btFind, btScope: S.btScope,
    btScan, addBoard: btAddBoard, btAddFor,
    setBtScope: (id, v) => { S.btScope[id] = v; draw(); },
    closeAdd: (id) => { delete S.btAdd[id]; draw(true); },
  });

  const boardsProps = () => ({
    ...btProps(), tab: S.arg, devices: S.devices, ports: S.ports, system: S.system, settings: S.settings, jobs: S.jobs,
    syncJobs, deviceAction, portAction, go, cancelJob, saveMagic: (magic, el) => patch({ magic }, el),
  });

  const boardProps = () => ({
    ...btProps(), id: S.arg, devices: S.devices, settings: S.settings, jobs: S.jobs, files: S.file,
    openWifi: S.open.wifi, openRename: S.open.rename,
    setOpenWifi: (id) => { S.open.wifi = id; }, setOpenRename: (id) => { S.open.rename = id; },
    syncJobs, deviceAction, updateDevice, cancelJob, wifiForm, reload: loadAll, saveMagic: (magic) => patch({ magic }),
    onFile: uploadFile, installFile, closeFile, go, redraw: draw,
  });

  const newBoardProps = () => ({
    nb: S.nb, nbNow: () => S.nb, ports: S.ports, files: S.file,
    identify: nbIdentify, register: nbRegister, install: nbInstall, portAction, reloadPorts: () => load('ports').then(draw),
    onFile: uploadFile, installFile, closeFile, go, redraw: draw,
  });

  const flashProps = () => ({ jobId: S.arg, jobs: S.jobs, devices: S.devices, nb: S.nb, cancelJob, retry: retryFlash });

  return { wifiForm, deviceAction, updateDevice, btPoll, boardsProps, boardProps, newBoardProps, flashProps };
}
