'use strict';
// Never use the browser's own dialogs: they freeze all of Bambu Studio.
const $ = (id) => document.getElementById(id);
const all = (selector) => document.querySelectorAll(selector);

function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  for (const [key, value] of Object.entries(props)) {
    if (key in node) node[key] = value; else node.setAttribute(key, value);
  }
  node.append(...children);
  return node;
}

function icon(name) {
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  const use = document.createElementNS('http://www.w3.org/2000/svg', 'use');
  use.setAttribute('href', '#i-' + name);
  svg.append(use);
  return svg;
}

async function call(address, body) {
  let answer;
  try {
    answer = await fetch(address, body && { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  } catch {
    throw new Error('The bridge does not answer. Check that it is running.');
  }
  const data = await answer.json().catch(() => ({ error: 'The bridge gave an answer the page does not understand. Reload the page.' }));
  if (!answer.ok) throw new Error(data.error);
  return data;
}

let toastTimer;
function toast(text, good) {
  $('toast').textContent = text;
  $('toast').className = good ? 'good' : '';
  $('toast').hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { $('toast').hidden = true; }, good ? 3000 : 9000);
}

// act runs something for a button, which is off until the answer is there.
async function act(button, work) {
  if (button) button.disabled = true;
  try {
    return await work();
  } catch (error) {
    toast(error.message);
  } finally {
    if (button) button.disabled = false;
    refresh();
  }
}
const control = (button, what) => act(button, () => call('/page/control', what));

function ask({ title, text, yes, extra }) {
  $('ask-title').textContent = title;
  $('ask-text').textContent = text;
  $('ask-yes').textContent = yes;
  $('ask-extra').hidden = !extra;
  $('ask-extra').querySelector('span').textContent = extra || '';
  $('ask-check').checked = false;
  $('ask').showModal();
  $('ask-no').focus();
  return new Promise((resolve) => {
    const close = (answer) => { $('ask').close(); resolve(answer); };
    $('ask-yes').onclick = () => close({ extra: $('ask-check').checked });
    $('ask-no').onclick = () => close(null);
    $('ask').oncancel = () => resolve(null);
  });
}

// ---- Text ----
const thumbnail = (from) => '/page/thumbnail?from=' + encodeURIComponent(from);
const capital = (s) => s.charAt(0).toUpperCase() + s.slice(1);
function duration(seconds) {
  const minutes = Math.max(0, Math.round(seconds / 60));
  return minutes < 60 ? `${minutes} min` : `${Math.floor(minutes / 60)} h ${minutes % 60} min`;
}
function size(bytes) {
  return bytes < 1e6 ? `${Math.max(1, Math.round(bytes / 1e3))} kB` : `${(bytes / 1e6).toFixed(1)} MB`;
}
const date = (seconds) => new Date(seconds * 1000).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' });

// paint colours a box and picks black or white text, whichever is easier to read.
function paint(node, colour) {
  const m = /^#?([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})/i.exec(colour);
  if (!m) return node;
  const [r, g, b] = m.slice(1).map((x) => { const v = parseInt(x, 16) / 255; return v <= 0.04 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; });
  node.style.background = '#' + m.slice(1).join('');
  node.style.color = 0.2126 * r + 0.7152 * g + 0.0722 * b > 0.179 ? '#000' : '#fff';
  return node;
}

function picture(img, address) {
  if (img.dataset.address === address) return;
  img.dataset.address = address;
  img.hidden = true;
  if (!address) return;
  img.onload = () => { img.hidden = false; };
  img.src = address;
}

// ---- State ----
let state = null;
let refreshing = false;
async function refresh() {
  if (refreshing) return;
  refreshing = true;
  try {
    state = await call('/page/state');
  } catch (error) {
    state = { ...(state || { canvas: null, fans: {} }), error: error.message, idle: false, hold: state && state.hold };
  }
  refreshing = false;
  render();
}

// put sets the value of a field unless the user is busy with it.
function put(field, value) {
  if (document.activeElement !== field && !field.dataset.waiting) field.value = value;
}

function render() {
  const s = state;
  renderBanners();
  renderHold();
  const off = Boolean(s.error);

  const share = s.total > 0 && s.active ? Math.min(100, (100 * s.done) / s.total) : (s.layers ? (100 * s.layer) / s.layers : 0);
  $('job-name').textContent = s.file || 'No print';
  $('job-state').textContent = off ? 'Not connected' : capital(s.state) + (s.active || s.idle ? reason() : '');
  $('job-bar').value = s.file ? share : 0;
  $('job-percent').textContent = s.file ? Math.round(share) + '%' : '';
  $('job-layer').textContent = s.layers ? `Layer ${s.layer} of ${s.layers}` : '';
  $('job-time').textContent = s.active && s.total ? `${duration(s.total - s.done)} left` : '';
  $('pause').hidden = $('stop').hidden = !s.active;
  $('pause').disabled = $('stop').disabled = off || s.changing;
  $('pause').querySelector('span').textContent = s.paused ? 'Resume' : 'Pause';
  $('pause').querySelector('use').setAttribute('href', s.paused ? '#i-play' : '#i-pause');
  loadTask();

  for (const kind of ['nozzle', 'bed']) {
    $(kind + '-now').textContent = off ? '–' : `${Math.round(s[kind])} °C`;
    put($(kind), Math.round(s[kind + 'Target'] || 0));
  }
  $('box-now').textContent = off ? '–' : `${Math.round(s.box)} °C`;
  for (const [name, key] of [['model', 'ModelFan'], ['auxiliary', 'AuxiliaryFan'], ['box', 'BoxFan']]) {
    const slider = $('fan-' + name);
    put(slider, s.fans[key] || 0);
    slider.nextElementSibling.textContent = slider.value + '%';
  }
  put($('speed'), s.speed);
  $('light').setAttribute('aria-checked', String(Boolean(s.light)));
  $('light').querySelector('span').textContent = s.light ? 'On' : 'Off';
  for (const node of all('#controls button, #controls input, #controls select, #rename button')) node.disabled = off;
  for (const node of all('#motion button')) node.disabled = !s.idle;
  $('motion-note').hidden = off || s.idle;
  const at = (s.position || '').split(',');
  $('position').textContent = !off && at.length === 3 ? `X ${at[0]}  Y ${at[1]}  Z ${at[2]}` : '';

  renderCanvas();
  $('slots').classList.toggle('stale', off);
  put($('name'), s.name || '');
  $('model').textContent = s.model || '–';
  $('firmware').textContent = s.firmware || '–';
  $('version').textContent = s.version || '';
}

let shownBanners = '';
function renderBanners() {
  const key = JSON.stringify([state.error, state.warning, state.notice]);
  if (key === shownBanners) return;
  shownBanners = key;
  const list = [];
  if (state.error) list.push(el('div', { className: 'banner bad' }, state.error));
  if (state.notice) {
    const ok = el('button', { type: 'button' }, 'OK');
    ok.onclick = () => control(ok, { do: 'seen' });
    list.push(el('div', { className: 'banner' }, state.notice, ok));
  }
  if (state.warning) list.push(el('div', { className: 'banner' }, state.warning));
  $('banners').replaceChildren(...list);
}

let shownCanvas = '';
function renderCanvas() {
  const key = JSON.stringify(state.canvas);
  if (key === shownCanvas) return;
  shownCanvas = key;
  $('canvas-actions').hidden = $('canvas-note').hidden = !state.canvas;
  $('slots').hidden = false;
  if (!state.canvas) {
    $('slots').replaceChildren(el('p', { className: 'soft', style: 'grid-column: 1 / -1' }, 'No CANVAS is connected.'));
    return;
  }
  $('slots').replaceChildren(...state.canvas.map((slot) => {
    const node = el('div', { className: slot.active ? 'slot active' : 'slot' }, swatch(slot), slot.type || 'Empty');
    if (slot.active) node.append(el('span', { className: 'soft' }, 'In use'));
    return node;
  }));
}
function swatch(slot) {
  const box = el('span', { className: 'swatch' }, slot.label);
  if (!slot.type) box.classList.add('empty'); else paint(box, slot.colour);
  return box;
}

// The printer only explains a pause or an error in the details of the task.
let task = null, taskKey = '';
async function loadTask() {
  const key = [state.task, state.state].join(' ');
  if (key === taskKey || state.error) return;
  taskKey = key;
  if (!state.task) { task = null; picture($('job-picture'), ''); return; }
  try {
    [task] = await call('/page/task?id=' + encodeURIComponent(state.task));
  } catch { task = null; }
  picture($('job-picture'), task && task.thumbnail ? thumbnail(task.thumbnail) : '');
}
const reason = () => (task && task.id === state.task && task.reason && !/^printing/.test(state.state) ? `: ${task.reason}` : '');

// ---- A print that waits for a choice of slots ----
let choice = {};       // tool -> label of a slot; '' if the user must choose
let holdID = '', shownHold = '', picking = null;
const saved = (id) => 'hold ' + id;

function filaments() {
  const h = state.hold;
  if (h.known) return h.filaments;
  const loaded = (state.canvas || []).filter((s) => s.type).map((s) => s.label);
  return Array.from({ length: state.canvas ? Number($('count').value) : 0 }, (_, tool) => ({ tool, type: '', colour: '', name: '', suggested: '', fits: loaded }));
}

function renderHold() {
  const h = state.hold;
  $('hold').hidden = !h;
  if (!h) { holdID = shownHold = ''; closePicker(); return; }
  if (h.id !== holdID) {
    holdID = h.id;
    closePicker();
    let old = {};
    try { old = JSON.parse(sessionStorage.getItem(saved(h.id))) || {}; } catch { /* start again */ }
    choice = old.choice || {};
    $('count').value = old.count || '1';
    const options = old.options || state.options;
    $('leveling').checked = options.leveling;
    $('timelapse').checked = options.timelapse;
    $('plate').value = options.smooth ? 'smooth' : '';
    picture($('hold-picture'), h.thumbnail ? '/page/thumbnail?hold=' + encodeURIComponent(h.id) : '');
    showTab('status');
  }
  $('hold-time').textContent = `Waits ${Math.max(1, Math.ceil(h.seconds / 60))} min more`;
  $('hold-start').disabled = Boolean(state.error) || !state.idle || sending || filaments().some((f) => !chosen(f));

  const key = JSON.stringify([h.id, h.filaments, state.canvas, state.idle, state.error, choice, $('count').value, $('plate').value]);
  if (key === shownHold) return;
  shownHold = key;
  $('hold-title').textContent = 'Print ' + h.name;
  $('hold-count').hidden = h.known || !state.canvas;
  const list = filaments();
  $('hold-help').textContent = !state.canvas ? 'No CANVAS is connected. The printer uses the filament that is loaded.'
    : h.known ? 'Choose the CANVAS slot for each filament. The print starts when you press Start print.'
      : 'This file was not sent by the bridge, so its filaments are unknown. Set how many it uses and choose a slot for each.';
  $('mapping').hidden = !list.length;
  $('mapping').replaceChildren(...list.map(pair));
  renderNote(list);
}

function chosen(filament) {
  const label = filament.tool in choice ? choice[filament.tool] : filament.suggested;
  return (state.canvas || []).find((s) => s.label === label && s.type && filament.fits.includes(label));
}

function pair(filament) {
  const slot = chosen(filament);
  const top = paint(el('span', {}, filament.type || `Filament ${filament.tool + 1}`), filament.colour);
  const bottom = el('span', {}, slot ? slot.label : 'Choose', icon('down'));
  if (slot) paint(bottom, slot.colour); else bottom.className = 'none';
  const button = el('button', { type: 'button', className: 'pair', title: filament.name }, top, bottom);
  button.dataset.tool = filament.tool;
  button.setAttribute('aria-expanded', String(picking === filament.tool));
  button.setAttribute('aria-label', `Filament ${filament.tool + 1} ${filament.type}: ${slot ? `slot ${slot.label}, ${slot.type}` : 'no slot chosen'}`);
  button.onclick = () => (picking === filament.tool ? closePicker() : openPicker(filament, button));
  return button;
}

function renderNote(list) {
  const notes = [];
  if (!state.idle && !state.error) notes.push(`The printer is busy (${state.state}).`);
  const slots = list.map(chosen);
  const missing = list.filter((f, i) => !slots[i]);
  if (missing.length) notes.push(missing.every((f) => !f.fits.length) && state.canvas ? `CANVAS has no ${[...new Set(missing.map((f) => f.type || 'filament'))].join(' or ')}. Load it on the printer.` : 'Choose a slot for every filament.');
  const used = slots.filter(Boolean).map((s) => s.label);
  if (new Set(used).size < used.length) notes.push('Two filaments use the same slot and will get the same colour.');
  list.forEach((f, i) => { if (slots[i] && f.type && slots[i].type.toUpperCase() !== f.type.toUpperCase()) notes.push(`${slots[i].label} has ${slots[i].type}, the project has ${f.type}.`); });
  if ($('plate').value === 'smooth') {
    // The profiles hold the temperatures for the textured side; see docs/profiles.md.
    const better = [[/PLA (Matte|Silk)|PLA-CF/i, 60], [/PAHT-CF/i, 60], [/\bPC\b/i, 110]];
    for (const f of list) for (const [name, degrees] of better) if (name.test(f.name)) notes.push(`${f.name.replace(/ @.*/, '')} needs a bed at ${degrees} °C on the smooth side. The file has the temperature for the textured side.`);
  }
  $('hold-note').textContent = notes.join(' ');
  $('hold-note').hidden = !notes.length;
}

function openPicker(filament, button) {
  picking = filament.tool;
  const now = chosen(filament);
  const slots = state.canvas.map((slot) => {
    const node = el('button', { type: 'button', className: 'slot', disabled: !filament.fits.includes(slot.label) }, swatch(slot), slot.type || 'Empty');
    node.setAttribute('aria-pressed', String(slot === now));
    node.onclick = () => {
      choice[filament.tool] = slot.label;
      closePicker();
      keep();
      renderHold();
      const again = document.querySelector(`.pair[data-tool="${filament.tool}"]`);
      if (again) again.focus();
    };
    return node;
  });
  $('picker').replaceChildren(el('h3', {}, `Slot for filament ${filament.tool + 1}${filament.type ? ', ' + filament.type : ''}`), el('div', { className: 'picker-slots' }, ...slots));
  $('picker').hidden = false;
  const box = button.getBoundingClientRect();
  $('picker').style.left = Math.max(12, Math.min(box.left, innerWidth - $('picker').offsetWidth - 12)) + scrollX + 'px';
  $('picker').style.top = box.bottom + 8 + scrollY + 'px';
  for (const p of all('.pair')) p.setAttribute('aria-expanded', String(p === button));
  const first = slots.find((s) => s.getAttribute('aria-pressed') === 'true') || slots.find((s) => !s.disabled);
  if (first) first.focus();
}
function closePicker() {
  picking = null;
  $('picker').hidden = true;
  for (const p of all('.pair')) p.setAttribute('aria-expanded', 'false');
}
document.addEventListener('pointerdown', (e) => { if (picking !== null && !e.target.closest('#picker, .pair')) closePicker(); });
document.addEventListener('keydown', (e) => {
  if (e.key !== 'Escape' || picking === null) return;
  const button = document.querySelector(`.pair[data-tool="${picking}"]`);
  closePicker();
  if (button) button.focus();
});

const holdOptions = () => ({ leveling: $('leveling').checked, timelapse: $('timelapse').checked, smooth: $('plate').value === 'smooth' });
function keep() { sessionStorage.setItem(saved(holdID), JSON.stringify({ choice, count: $('count').value, options: holdOptions() })); }
for (const id of ['leveling', 'timelapse', 'plate', 'count']) $(id).onchange = () => { closePicker(); keep(); renderHold(); };

let sending = false;
$('hold-start').onclick = async () => {
  const list = filaments();
  const slots = list.map(chosen);
  if (slots.includes(undefined)) { toast('Choose a slot for every filament.'); return; }
  sending = true;
  $('hold-start').textContent = 'Starting…';
  await act($('hold-start'), async () => {
    await call('/page/hold/start', {
      id: holdID, ...holdOptions(),
      slots: slots.map((s, i) => ({ tool: list[i].tool, canvas: s.canvas, tray: s.tray, type: s.type, colour: s.colour })),
    });
    toast('The print has started.', true);
  });
  sending = false;
  $('hold-start').textContent = 'Start print';
};
$('hold-cancel').onclick = async () => {
  const id = holdID;
  const answer = await ask({ title: 'Do not print this file?', text: 'The file stays on the printer, so you can start it later under Files.', yes: 'Do not print', extra: 'Also delete the file from the printer' });
  if (answer) act($('hold-cancel'), () => call('/page/hold/cancel', { id, delete: answer.extra }));
};

// ---- Controls ----
$('pause').onclick = () => control($('pause'), { do: state.paused ? 'resume' : 'pause' });
$('stop').onclick = async () => {
  if (await ask({ title: `Cancel ${state.file}?`, text: 'The print stops and cannot be continued.', yes: 'Cancel print' })) control($('stop'), { do: 'stop' });
};
for (const form of all('[data-heat]')) form.onsubmit = (e) => {
  e.preventDefault();
  const field = form.querySelector('input');
  const value = Number(field.value);
  if (field.value.trim() === '' || !Number.isInteger(value)) { toast('Write a whole number of degrees.'); return; }
  field.blur();
  control(form.querySelector('button'), { do: form.dataset.heat, value });
};
for (const slider of all('[data-fan]')) {
  slider.oninput = () => { slider.dataset.waiting = '1'; slider.nextElementSibling.textContent = slider.value + '%'; };
  slider.onchange = async () => {
    await control(null, { do: 'fan', name: slider.dataset.fan, value: Number(slider.value) });
    delete slider.dataset.waiting;
    slider.blur();
  };
}
$('speed').onchange = async () => { const value = Number($('speed').value); $('speed').blur(); await control(null, { do: 'speed', value }); };
$('light').onclick = () => control($('light'), { do: 'light', value: state.light ? 0 : 1 });
for (const b of all('[data-move]')) b.onclick = () => control(b, { do: 'move', name: b.dataset.move, value: Number(b.dataset.sign) * Number($('step').value) });
for (const b of all('[data-home]')) b.onclick = () => control(b, { do: 'home', name: b.dataset.home });
$('rename').onsubmit = (e) => { e.preventDefault(); $('name').blur(); control($('rename').querySelector('button'), { do: 'rename', name: $('name').value }); };

// ---- Camera ----
let cameraOn = localStorage.getItem('camera') !== 'off';
let frame = 0, cameraRunning = false;
const watching = () => cameraOn && !document.hidden && !$('tab-status').hidden;
async function runCamera() {
  if (cameraRunning) return;
  cameraRunning = true;
  while (watching()) {
    try {
      const answer = await fetch('/page/camera?after=' + frame);
      if (!answer.ok) throw new Error((await answer.json()).error);
      frame = Number(answer.headers.get('X-Frame-Number'));
      const address = URL.createObjectURL(await answer.blob());
      const old = $('camera').src;
      $('camera').src = address;
      await $('camera').decode().catch(() => {});
      if (old) URL.revokeObjectURL(old);
      $('camera').hidden = false;
    } catch (error) {
      $('camera').hidden = true;
      $('camera-text').textContent = error instanceof TypeError ? 'The bridge does not answer.' : error.message;
      frame = 0;
      await new Promise((done) => setTimeout(done, 5000));
    }
  }
  cameraRunning = false;
}
function showCamera() {
  $('camera-switch').textContent = cameraOn ? 'Turn off' : 'Turn on';
  $('camera-text').textContent = cameraOn ? 'Starting the camera…' : 'The camera is off.';
  if (!cameraOn) $('camera').hidden = true;
  runCamera();
}
$('camera-switch').onclick = () => { cameraOn = !cameraOn; localStorage.setItem('camera', cameraOn ? 'on' : 'off'); showCamera(); };
document.addEventListener('visibilitychange', runCamera);

// ---- Files ----
let folder = '/local';
function table(heads, rows, none) {
  if (!rows.length) return el('p', { className: 'empty-list' }, none);
  return el('table', {}, el('thead', {}, el('tr', {}, ...heads.map((h) => el('th', { scope: 'col' }, h)))), el('tbody', {}, ...rows.map((cells) => el('tr', {}, ...cells.map((c) => el('td', {}, c))))));
}
async function loadFiles() {
  const wanted = folder;
  for (const b of all('[data-place]')) b.setAttribute('aria-pressed', String(folder.startsWith(b.dataset.place)));
  $('folder').textContent = folder.split('/').length > 2 ? folder : '';
  $('file-list').replaceChildren(el('p', { className: 'empty-list' }, 'Reading the list…'));
  let files;
  try { files = await call('/page/files?folder=' + encodeURIComponent(folder)); } catch (error) { files = error; }
  if (wanted !== folder) return;
  if (files instanceof Error) { $('file-list').replaceChildren(el('p', { className: 'empty-list' }, files.message)); return; }
  const rows = files.map((f) => {
    if (f.folder) {
      const open = el('button', { type: 'button', className: 'link' }, icon('files'), f.name);
      open.onclick = () => { folder = f.path; loadFiles(); };
      return [open, '', '', ''];
    }
    const detail = el('span', { className: 'soft' });
    const image = el('img', { alt: '', hidden: true });
    const print = el('button', { type: 'button', className: 'primary' }, 'Print…');
    print.onclick = () => act(print, async () => { await call('/page/prepare', { path: f.path }); showTab('status'); scrollTo(0, 0); });
    const info = el('button', { type: 'button' }, 'Details');
    info.onclick = () => act(info, async () => {
      const d = await call('/page/file?path=' + encodeURIComponent(f.path));
      detail.textContent = [d.time && duration(d.time), d.layers && `${d.layers} layers`, d.weight && `${d.weight.toFixed(1)} g`].filter(Boolean).join(', ') || 'The printer has no details.';
      picture(image, d.thumbnail ? thumbnail(d.thumbnail) : '');
    });
    const load = el('a', { href: '/page/download?path=' + encodeURIComponent(f.path), download: f.name }, 'Download');
    const remove = el('button', { type: 'button' }, 'Delete');
    remove.onclick = async () => {
      if (await ask({ title: `Delete ${f.name}?`, text: 'The file is removed from the printer. This cannot be undone.', yes: 'Delete file' })) { await act(remove, () => call('/page/files/delete', { path: f.path })); loadFiles(); }
    };
    return [el('div', { className: 'name' }, image, el('div', {}, f.name, el('br'), detail)), f.size ? size(f.size) : '', f.time ? date(f.time) : '', el('div', { className: 'row' }, load, info, remove, print)];
  });
  const list = [table(['Name', 'Size', 'Date', ''], rows, folder.startsWith('/usb') ? 'No files here. Is the USB drive in the printer?' : 'No files on the printer. Send one from Bambu Studio, or upload one here.')];
  if (folder.split('/').length > 2) {
    const up = el('button', { type: 'button' }, icon('left'), 'Back');
    up.onclick = () => { folder = folder.replace(/\/[^/]*$/, ''); loadFiles(); };
    list.unshift(up);
  }
  $('file-list').replaceChildren(...list);
}
for (const b of all('[data-place]')) b.onclick = () => { folder = b.dataset.place; loadFiles(); };
$('upload').onclick = () => $('upload-file').click();
$('upload-file').onchange = async () => {
  const [file] = $('upload-file').files;
  $('upload-file').value = '';
  if (!file) return;
  $('upload').textContent = 'Uploading…';
  await act($('upload'), async () => {
    const form = new FormData();
    form.append('print', 'false');
    form.append('file', file, file.name);
    const answer = await fetch('/api/files/local', { method: 'POST', body: form });
    if (!answer.ok) throw new Error(await answer.text());
    toast(`${file.name} is on the printer.`, true);
  });
  $('upload').textContent = 'Upload a file';
  folder = '/local';
  loadFiles();
};
for (const node of all('.address')) node.textContent = location.origin;

// ---- History ----
const results = { 1: 'Completed', 2: 'Failed', 3: 'Cancelled' };
const videos = { 2: 'Deleted', 3: 'Being made', 4: 'Failed' };
async function loadHistory() {
  $('history-list').replaceChildren(el('p', { className: 'empty-list' }, 'Reading the history…'));
  let tasks;
  try { tasks = await call('/page/history'); } catch (error) { $('history-list').replaceChildren(el('p', { className: 'empty-list' }, error.message)); return; }
  $('history-list').replaceChildren(table(['Print', 'Started', 'Duration', 'Result', 'Time-lapse', ''], tasks.map((t) => {
    const image = el('img', { alt: '', hidden: true });
    if (t.thumbnail) picture(image, thumbnail(t.thumbnail));
    let video = videos[t.timelapse] || '–';
    if (t.timelapse === 1) {
      video = el('button', { type: 'button' }, 'Export');
      video.onclick = async () => {
        video.textContent = 'Exporting…';
        const answer = await act(video, () => call('/page/timelapse', { url: t.video }));
        if (answer) video.replaceWith(el('a', { href: '/page/download?video=' + encodeURIComponent(answer.url), download: t.name + '.mp4' }, 'Download')); else video.textContent = 'Export';
      };
    }
    const remove = el('button', { type: 'button' }, 'Delete');
    remove.onclick = async () => {
      if (await ask({ title: `Remove ${t.name} from the history?`, text: 'The G-code file stays on the printer.', yes: 'Remove' })) { await act(remove, () => call('/page/history/delete', { id: t.id })); loadHistory(); }
    };
    return [el('div', { className: 'name' }, image, t.name), t.begin ? date(t.begin) : '', t.end > t.begin ? duration(t.end - t.begin) : '', (results[t.status] || 'Not finished') + (t.reason ? `: ${t.reason}` : ''), video, remove];
  }), 'No prints yet.'));
}

// ---- Tabs ----
function showTab(name) {
  closePicker();
  for (const b of all('[data-tab]')) { if (b.dataset.tab === name) b.setAttribute('aria-current', 'page'); else b.removeAttribute('aria-current'); }
  for (const t of all('.tab')) t.hidden = t.id !== 'tab-' + name;
  if (name === 'files') loadFiles();
  if (name === 'history') loadHistory();
  if (location.hash !== '#' + name) history.replaceState(null, '', '#' + name);
  runCamera();
}
for (const b of all('[data-tab]')) b.onclick = () => showTab(b.dataset.tab);

const first = location.hash.slice(1);
refresh().then(() => { if (['files', 'history', 'printer'].includes(first)) showTab(first); showCamera(); });
setInterval(() => { if (!document.hidden) refresh(); }, 1000);
