import { FlipBoard, FlipConnection } from '/static/board.js';

const $ = (id) => document.getElementById(id);
const board = new FlipBoard($('preview'));
let state = null;          // last /api/state
let messages = [];          // working copy of the playlist
let dirty = false;
let currentId = '';

async function api(method, path, body) {
  const res = await fetch(path, {
    method,
    headers: body ? { 'Content-Type': 'application/json' } : {},
    body: body ? JSON.stringify(body) : undefined,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || res.statusText);
  return data;
}

function toast(msg, error = false) {
  const t = $('toast');
  t.textContent = msg;
  t.className = 'show' + (error ? ' error' : '');
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => (t.className = ''), 2500);
}

// --- live board -----------------------------------------------------------

const conn = new FlipConnection({
  role: 'admin',
  name: 'Admin page',
  onWelcome: (m) => { board.resetSeq(); $('server-name').textContent = m.server.name; },
  onShow: (ev) => {
    board.offset = conn.offset;
    board.show(ev);
    // Update the label when the flaps start moving, not when the event lands.
    setTimeout(() => { setStatus(ev); currentId = ev.messageId || ''; markCurrent(); }, Math.max(0, ev.showAt - board.serverNow()));
  },
  onStatus: setStatus,
  onConnection: (up) => {
    $('conn').textContent = up ? 'Connected' : 'Reconnecting…';
    $('conn').className = 'pill ' + (up ? 'ok' : 'bad');
  },
});

function setStatus(s) {
  $('label').textContent = s.label;
  $('pause').textContent = s.paused ? 'Play' : 'Pause';
}

$('prev').onclick = () => conn.command('prev');
$('next').onclick = () => conn.command('next');
$('pause').onclick = () => conn.command('toggle');

$('now-send').onclick = async () => {
  const text = $('now-text').value;
  if (!text.trim()) return;
  try {
    await api('POST', '/api/show', { text, seconds: Number($('now-seconds').value) || 30 });
    toast('Sent to board');
  } catch (e) { toast(e.message, true); }
};

// --- playlist -------------------------------------------------------------

function setDirty(d) {
  dirty = d;
  $('save').disabled = !d;
  $('dirty').textContent = d ? 'Unsaved changes' : '';
}

function markCurrent() {
  for (const li of $('messages').children) li.classList.toggle('current', li.dataset.id === currentId);
}

function renderMessages() {
  const ol = $('messages');
  ol.textContent = '';
  messages.forEach((m, idx) => ol.appendChild(messageItem(m, idx)));
  markCurrent();
}

function messageItem(m, idx) {
  const li = document.createElement('li');
  li.className = 'msg' + (m.enabled ? '' : ' disabled');
  li.dataset.id = m.id || '';

  const num = document.createElement('div');
  num.className = 'num';

  const body = document.createElement('div');
  body.className = 'body';
  if (m.picture?.length) return pictureItem(li, num, body, m, idx);
  if (m.feed) return feedItem(li, num, body, m, idx);
  const ta = document.createElement('textarea');
  ta.rows = Math.max(2, Math.min(6, m.text.split('\n').length));
  ta.value = m.text;
  const mini = document.createElement('div');
  mini.className = 'mini';
  const warn = document.createElement('div');
  warn.className = 'warn';
  const refresh = debounce(() => preview(m, mini, warn), 200);
  ta.oninput = () => { m.text = ta.value; setDirty(true); refresh(); };

  const opts = document.createElement('div');
  opts.className = 'opts';
  const enabled = checkbox(m.enabled, (v) => { m.enabled = v; li.classList.toggle('disabled', !v); });
  const hold = document.createElement('input');
  hold.type = 'number'; hold.min = 0; hold.max = 86400;
  hold.placeholder = String(state?.settings.defaultHold ?? '');
  hold.value = m.hold || '';
  hold.oninput = () => { m.hold = Number(hold.value) || 0; setDirty(true); };
  const align = document.createElement('select');
  for (const a of ['center', 'left', 'right']) align.add(new Option(a, a, false, m.align === a));
  align.onchange = () => { m.align = align.value; setDirty(true); refresh(); };
  opts.append(labelled(enabled, 'Enabled'), labelled(hold, 'Hold (s)'), labelled(align, 'Align'));

  body.append(ta, mini, warn, opts);
  li.append(num, body, sideButtons(m, idx));
  preview(m, mini, warn);
  return li;
}

// A playlist item holding a drawn picture: its title, a colored preview,
// and the same options as a text message (minus alignment).
function pictureItem(li, num, body, m, idx) {
  const title = document.createElement('input');
  title.value = m.text;
  title.placeholder = 'Picture title';
  title.maxLength = 60;
  title.oninput = () => { m.text = title.value; setDirty(true); };
  const mini = document.createElement('div');
  mini.className = 'mini picture';
  drawPicture(mini, m.picture);
  const opts = document.createElement('div');
  opts.className = 'opts';
  const enabled = checkbox(m.enabled, (v) => { m.enabled = v; li.classList.toggle('disabled', !v); });
  const hold = document.createElement('input');
  hold.type = 'number'; hold.min = 0; hold.max = 86400;
  hold.placeholder = String(state?.settings.defaultHold ?? '');
  hold.value = m.hold || '';
  hold.oninput = () => { m.hold = Number(hold.value) || 0; setDirty(true); };
  opts.append(labelled(enabled, 'Enabled'), labelled(hold, 'Hold (s)'));
  body.append(title, mini, opts);
  li.append(num, body, sideButtons(m, idx));
  return li;
}

// A live weather or stocks item: a preview of what it shows right now.
function feedItem(li, num, body, m, idx) {
  const title = document.createElement('div');
  title.className = 'feed-title';
  title.textContent = m.feed === 'weather' ? 'Weather (live)' : 'Stocks (live)';
  const mini = document.createElement('div');
  mini.className = 'mini';
  const opts = document.createElement('div');
  opts.className = 'opts';
  const enabled = checkbox(m.enabled, (v) => { m.enabled = v; li.classList.toggle('disabled', !v); });
  const hold = document.createElement('input');
  hold.type = 'number'; hold.min = 0; hold.max = 86400;
  hold.placeholder = String(state?.settings.defaultHold ?? '');
  hold.value = m.hold || '';
  hold.oninput = () => { m.hold = Number(hold.value) || 0; setDirty(true); };
  opts.append(labelled(enabled, 'Enabled'), labelled(hold, 'Hold (s)'));
  body.append(title, mini, opts);
  li.append(num, body, sideButtons(m, idx));
  api('POST', '/api/preview', { feed: m.feed }).then((r) => drawLines(mini, r.lines, r.colors)).catch(() => {});
  return li;
}

// Draws board lines into a mini preview, coloring tiles from a color grid.
function drawLines(el, lines, colors) {
  const palette = state?.palette || {};
  el.textContent = '';
  el.style.gridTemplateColumns = `repeat(${lines[0]?.length || 1}, 11px)`;
  lines.forEach((line, r) => [...line].forEach((ch, c) => {
    const s = document.createElement('span');
    s.textContent = ch === ' ' ? '' : ch;
    const color = palette[colors?.[r]?.[c]];
    if (color) s.style.backgroundColor = color;
    el.appendChild(s);
  }));
}

function sideButtons(m, idx) {
  const side = document.createElement('div');
  side.className = 'side';
  side.append(
    button('↑', () => move(idx, -1), idx === 0),
    button('↓', () => move(idx, +1), idx === messages.length - 1),
    button('Show', () => showOne(m)),
    button('Delete', () => { messages.splice(idx, 1); setDirty(true); renderMessages(); }, false, 'danger'),
  );
  return side;
}

// Paints rows of palette codes into a grid of small colored squares.
function drawPicture(el, rows) {
  const palette = state?.palette || {};
  el.textContent = '';
  const cols = Math.max(1, ...rows.map((r) => r.length));
  el.style.gridTemplateColumns = `repeat(${cols}, 11px)`;
  for (const row of rows) for (let c = 0; c < cols; c++) {
    const s = document.createElement('span');
    const color = palette[row[c]];
    if (color) s.style.backgroundColor = color;
    el.appendChild(s);
  }
}

function checkbox(v, on) {
  const c = document.createElement('input');
  c.type = 'checkbox'; c.checked = v;
  c.onchange = () => { on(c.checked); setDirty(true); };
  return c;
}
function labelled(el, text) {
  const l = document.createElement('label');
  l.append(text + ' ', el);
  return l;
}
function button(text, onclick, disabled = false, extra = '') {
  const b = document.createElement('button');
  b.className = 'btn small ' + extra;
  b.textContent = text;
  b.disabled = disabled;
  b.onclick = onclick;
  return b;
}
function move(i, d) {
  [messages[i], messages[i + d]] = [messages[i + d], messages[i]];
  setDirty(true);
  renderMessages();
}
async function showOne(m) {
  const seconds = m.hold || state.settings.defaultHold;
  try {
    if (m.feed) await api('POST', '/api/feed', { feed: m.feed, seconds });
    else await api('POST', '/api/show', m.picture?.length ? { picture: m.picture, seconds } : { text: m.text, align: m.align, seconds });
  }
  catch (e) { toast(e.message, true); }
}

async function preview(m, mini, warn) {
  try {
    const r = await api('POST', '/api/preview', { text: m.text, align: m.align });
    mini.textContent = '';
    mini.style.gridTemplateColumns = `repeat(${r.lines[0]?.length || 1}, 11px)`;
    for (const line of r.lines) for (const ch of line) {
      const s = document.createElement('span');
      s.textContent = ch === ' ' ? '' : ch;
      mini.appendChild(s);
    }
    warn.textContent = r.fits ? '' : "Doesn't fit: some text will be cut off.";
  } catch { /* ignore */ }
}

$('add').onclick = () => {
  messages.push({ id: '', text: '', hold: 0, enabled: true, align: 'center' });
  setDirty(true);
  renderMessages();
  $('messages').lastElementChild.querySelector('textarea').focus();
};

$('save').onclick = async () => {
  try {
    messages = await api('PUT', '/api/messages', messages);
    setDirty(false);
    renderMessages();
    toast('Playlist saved');
  } catch (e) { toast(e.message, true); }
};

// --- pictures -------------------------------------------------------------

let drawn = null; // last generated {title, rows}

$('draw-go').onclick = async () => {
  const description = $('draw-text').value.trim();
  if (!description) return;
  $('draw-go').disabled = true;
  $('draw-status').textContent = 'Drawing… (this can take a little while)';
  try {
    drawn = await api('POST', '/api/picture', { description });
    $('draw-title').textContent = drawn.title || description;
    drawPicture($('draw-preview'), drawn.rows);
    $('draw-result').hidden = false;
    $('draw-status').textContent = '';
  } catch (e) {
    $('draw-status').textContent = '';
    toast(e.message, true);
    if (/credentials|API key|ant auth/.test(e.message)) $('ai-key-box').open = true;
  } finally {
    $('draw-go').disabled = false;
  }
};

$('draw-show').onclick = async () => {
  if (!drawn) return;
  try {
    await api('POST', '/api/show', { picture: drawn.rows, seconds: Number($('draw-seconds').value) || 60 });
    toast('Sent to board');
  } catch (e) { toast(e.message, true); }
};

$('draw-add').onclick = () => {
  if (!drawn) return;
  messages.push({ id: '', text: drawn.title || 'Picture', picture: drawn.rows, hold: 0, enabled: true, align: 'center' });
  setDirty(true);
  renderMessages();
  toast('Added: press Save playlist to keep it');
};

function renderAIStatus(ai) {
  if (!ai) { $('draw-card').hidden = true; return; }
  const pill = $('ai-state');
  if (ai.keySaved) { pill.textContent = 'Key saved'; pill.className = 'pill ok'; }
  else if (ai.envKey) { pill.textContent = 'Key from environment'; pill.className = 'pill ok'; }
  else { pill.textContent = 'Uses ant auth login'; pill.className = 'pill'; }
  $('ai-key-remove').disabled = !ai.keySaved;
}

async function saveKey(key) {
  try {
    state.ai = await api('PUT', '/api/ai-key', { key });
    $('ai-key').value = '';
    renderAIStatus(state.ai);
    toast(key ? 'API key saved' : 'Saved key removed');
  } catch (e) { toast(e.message, true); }
}
$('ai-key-save').onclick = () => { const k = $('ai-key').value.trim(); if (k) saveKey(k); };
$('ai-key-remove').onclick = () => saveKey('');

// --- weather & stocks -----------------------------------------------------

function fillFeeds(s) {
  const f = $('feeds');
  f.location.value = s.weather.location || '';
  f.units.value = s.weather.units;
  f.wxEvery.value = s.weather.everyMinutes;
  f.wxSeconds.value = s.weather.seconds;
  f.symbols.value = (s.stocks.symbols || []).join(' ');
  f.stEvery.value = s.stocks.everyMinutes;
  f.stSeconds.value = s.stocks.seconds;
}

const ago = (t) => {
  if (!t || t.startsWith('0001')) return '';
  const m = Math.round((Date.now() - new Date(t)) / 60000);
  return m < 1 ? 'just now' : `${m} min ago`;
};

function renderFeedStatus(fs, settings) {
  if (!fs) { $('feeds-card').hidden = true; return; }
  const wx = fs.weather, stk = fs.stocks;
  const pill = (el, text, cls) => { el.textContent = text; el.className = 'pill ' + cls; };
  if (!settings.weather.location) pill($('wx-state'), 'Not set up', '');
  else if (wx.error) pill($('wx-state'), 'Problem', 'bad');
  else if (wx.summary) pill($('wx-state'), 'Working', 'ok');
  else pill($('wx-state'), 'Loading…', '');
  $('wx-status').textContent = wx.error ? wx.error
    : wx.summary ? `${wx.place}: ${wx.summary} (updated ${ago(wx.updated)})` : '';

  const keyed = stk.keySaved || stk.envKey;
  if (!settings.stocks.symbols.length) pill($('st-state'), 'Not set up', '');
  else if (!keyed) pill($('st-state'), 'Needs API key', 'bad');
  else if (stk.error) pill($('st-state'), 'Problem', 'bad');
  else if (stk.quotes?.length) pill($('st-state'), 'Working', 'ok');
  else pill($('st-state'), 'Loading…', '');
  const quotes = (stk.quotes || []).filter((q) => !q.error)
    .map((q) => `${q.symbol} ${q.price.toFixed(2)} (${q.changePct >= 0 ? '+' : ''}${q.changePct.toFixed(1)}%)`).join(' · ');
  $('st-status').textContent = [stk.error, quotes && `${quotes} (updated ${ago(stk.updated)})`].filter(Boolean).join(' · ');
  $('st-key-remove').disabled = !stk.keySaved;
  if (settings.stocks.symbols.length && !keyed) $('st-key-box').open = true;
}

$('save-feeds').onclick = async () => {
  const f = $('feeds');
  try {
    const s = await api('PUT', '/api/settings', {
      weather: { location: f.location.value.trim(), units: f.units.value, everyMinutes: Number(f.wxEvery.value) || 0, seconds: Number(f.wxSeconds.value) || 20 },
      stocks: { symbols: f.symbols.value.split(/[\s,]+/).filter(Boolean), everyMinutes: Number(f.stEvery.value) || 0, seconds: Number(f.stSeconds.value) || 20 },
    });
    state.settings = s;
    fillFeeds(s);
    toast('Saved: fetching now');
    setTimeout(refreshState, 2500);
  } catch (e) { toast(e.message, true); }
};

function addFeed(feed) {
  messages.push({ id: '', text: feed === 'weather' ? 'Weather' : 'Stocks', feed, hold: 0, enabled: true, align: 'center' });
  setDirty(true);
  renderMessages();
  toast('Added: press Save playlist to keep it');
}
$('wx-add').onclick = () => addFeed('weather');
$('st-add').onclick = () => addFeed('stocks');
async function showFeed(feed, seconds) {
  try { await api('POST', '/api/feed', { feed, seconds }); toast('Sent to board'); }
  catch (e) { toast(e.message, true); }
}
$('wx-show').onclick = () => showFeed('weather', Number($('feeds').wxSeconds.value) || 20);
$('st-show').onclick = () => showFeed('stocks', Number($('feeds').stSeconds.value) || 20);

async function saveStocksKey(key) {
  try {
    const st = await api('PUT', '/api/stocks-key', { key });
    $('st-key').value = '';
    state.feeds.stocks = st;
    renderFeedStatus(state.feeds, state.settings);
    toast(key ? 'Finnhub key saved: fetching prices' : 'Saved key removed');
    setTimeout(refreshState, 2500);
  } catch (e) { toast(e.message, true); }
}
$('st-key-save').onclick = () => { const k = $('st-key').value.trim(); if (k) saveStocksKey(k); };
$('st-key-remove').onclick = () => saveStocksKey('');

// --- settings -------------------------------------------------------------

function fillSettings(s) {
  const f = $('settings');
  f.name.value = s.name;
  f.cols.value = s.cols;
  f.rows.value = s.rows;
  f.defaultHold.value = s.defaultHold;
  f.shuffle.checked = s.shuffle;
  f.scrambleColors.value = s.scrambleColors.join(', ');
  f.accentColors.value = s.accentColors.join(', ');
}

$('save-settings').onclick = async () => {
  const f = $('settings');
  const list = (v) => v.split(/[\s,]+/).filter(Boolean);
  try {
    const s = await api('PUT', '/api/settings', {
      name: f.name.value,
      cols: Number(f.cols.value),
      rows: Number(f.rows.value),
      defaultHold: Number(f.defaultHold.value),
      shuffle: f.shuffle.checked,
      scrambleColors: list(f.scrambleColors.value),
      accentColors: list(f.accentColors.value),
    });
    state.settings = s;
    fillSettings(s);
    $('server-name').textContent = s.name;
    renderMessages(); // previews depend on board size
    toast('Settings saved');
  } catch (e) { toast(e.message, true); }
};

// --- iMessage -------------------------------------------------------------

function fillIMessage(im) {
  const f = $('imessage');
  f.enabled.checked = im.enabled;
  f.prefix.value = im.prefix || '';
  f.seconds.value = im.seconds;
  f.allowedSenders.value = (im.allowedSenders || []).join('\n');
}

function renderIMessageStatus(st, settings) {
  const labels = { off: 'Off', watching: 'Watching Messages', error: 'Needs setup', unsupported: 'Mac only' };
  const pill = $('im-state');
  pill.textContent = st ? labels[st.state] || st.state : '';
  pill.className = 'pill ' + (st?.state === 'watching' ? 'ok' : st?.state === 'error' ? 'bad' : '');
  let warn = st?.error || '';
  if (!warn && settings?.imessage.enabled && !settings.imessage.allowedSenders.length) {
    warn = 'No allowed senders yet, so every text is ignored.';
  }
  $('im-error').textContent = warn;
  $('im-last').textContent = st?.last
    ? `Last shown: "${st.last.text}" from ${st.last.sender} at ${new Date(st.last.at).toLocaleTimeString()}` + (st.ignored ? ` · ${st.ignored} other texts ignored` : '')
    : '';
}

$('save-imessage').onclick = async () => {
  const f = $('imessage');
  try {
    const s = await api('PUT', '/api/settings', {
      imessage: {
        enabled: f.enabled.checked,
        prefix: f.prefix.value.trim(),
        seconds: Number(f.seconds.value) || 0,
        allowedSenders: f.allowedSenders.value.split('\n').map((x) => x.trim()).filter(Boolean),
      },
    });
    state.settings = s;
    fillIMessage(s.imessage);
    renderIMessageStatus(state.imessage, s);
    toast('iMessage settings saved');
  } catch (e) { toast(e.message, true); }
};

// --- displays -------------------------------------------------------------

function renderClients(clients) {
  const tb = $('clients');
  tb.textContent = '';
  const shown = clients.filter((c) => c.role === 'display');
  if (!shown.length) {
    const tr = tb.insertRow();
    const td = tr.insertCell();
    td.colSpan = 5;
    td.className = 'muted';
    td.textContent = 'No displays connected yet. Open Clatterbox on an Apple TV on this network.';
    return;
  }
  for (const c of shown) {
    const tr = tb.insertRow();
    for (const v of [c.name, c.platform || '?', c.addr, c.rttMs ? `${c.rttMs.toFixed(1)} ms` : '—', new Date(c.connected).toLocaleTimeString()]) {
      tr.insertCell().textContent = v;
    }
  }
}

async function load() {
  state = await api('GET', '/api/state');
  $('server-name').textContent = state.server.name;
  fillSettings(state.settings);
  fillIMessage(state.settings.imessage);
  renderIMessageStatus(state.imessage, state.settings);
  renderAIStatus(state.ai);
  fillFeeds(state.settings);
  renderFeedStatus(state.feeds, state.settings);
  if (!dirty) { messages = state.messages; renderMessages(); }
  renderClients(state.clients);
}

function debounce(f, ms) {
  let t;
  return (...a) => { clearTimeout(t); t = setTimeout(() => f(...a), ms); };
}

window.addEventListener('beforeunload', (e) => { if (dirty) e.preventDefault(); });
load().catch((e) => toast(e.message, true));
async function refreshState() {
  try {
    const st = await api('GET', '/api/state');
    renderClients(st.clients);
    state.imessage = st.imessage;
    renderIMessageStatus(st.imessage, state.settings);
    state.feeds = st.feeds;
    renderFeedStatus(st.feeds, state.settings);
  } catch { /* offline */ }
}
setInterval(refreshState, 3000);
