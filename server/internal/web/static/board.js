// Flipboard board renderer for browsers. It is a pure function of the last
// "show" event from the server and the synchronized server clock, exactly
// like the Apple TV app, so every screen shows the same frame at the same time.

export class FlipBoard {
  constructor(container, { sound = false } = {}) {
    this.container = container;
    this.offset = 0; // serverTime = Date.now() + offset
    this.ev = null;
    this.tiles = [];
    this.anims = new Map();
    this.muted = !sound;
    this.playedSeq = -1;
    this.minSeq = -Infinity;
    this._raf = 0;

    this.el = document.createElement('div');
    this.el.className = 'board';
    this.leftBar = this._accentBar('accent-bar-left');
    this.rightBar = this._accentBar('accent-bar-right');
    this.grid = document.createElement('div');
    this.grid.className = 'tile-grid';
    this.el.append(this.leftBar, this.grid, this.rightBar);
    container.appendChild(this.el);

    if (sound) {
      this.audio = new Audio('/static/flap.mp3');
      this.audio.preload = 'auto';
    }
  }

  _accentBar(cls) {
    const bar = document.createElement('div');
    bar.className = `accent-bar ${cls}`;
    for (let i = 0; i < 2; i++) {
      const s = document.createElement('div');
      s.className = 'accent-segment';
      bar.appendChild(s);
    }
    return bar;
  }

  serverNow() {
    return Date.now() + this.offset;
  }

  // Call when (re)connecting: a restarted server counts from 1 again.
  resetSeq() {
    this.minSeq = -Infinity;
    this.playedSeq = -1;
  }

  show(ev) {
    if (ev.seq < this.minSeq) return; // stale (sent before a newer one)
    this.minSeq = ev.seq;
    if (!this.ev || this.ev.cols !== ev.cols || this.ev.rows !== ev.rows) this._build(ev.cols, ev.rows);
    this.ev = ev;
    this.anims = new Map(ev.tiles.map((t) => [t.i, t]));
    for (const seg of this.el.querySelectorAll('.accent-segment')) seg.style.backgroundColor = ev.accent;
    this._loop();
  }

  _build(cols, rows) {
    this.grid.textContent = '';
    this.el.style.setProperty('--grid-cols', cols);
    this.el.style.setProperty('--grid-rows', rows);
    this.tiles = [];
    for (let i = 0; i < cols * rows; i++) {
      const tile = document.createElement('div');
      tile.className = 'tile';
      const face = document.createElement('div');
      face.className = 'tile-face';
      const span = document.createElement('span');
      face.appendChild(span);
      tile.appendChild(face);
      this.grid.appendChild(tile);
      this.tiles.push({ face, span, key: '' });
    }
  }

  // State of tile i at t ms after showAt. Mirrors TileState in the tvOS app.
  tileState(i, t) {
    const ev = this.ev;
    const r = Math.floor(i / ev.cols), c = i % ev.cols;
    const a = this.anims.get(i);
    if (!a) return { ch: ev.to[r][c], color: this.rest(ev.toColors, r, c), tilt: 0 };
    if (t < a.d) return { ch: ev.from[r]?.[c] ?? ' ', color: this.rest(ev.fromColors, r, c), tilt: 0 };
    const k = Math.floor((t - a.d) / ev.tick);
    if (k < a.s.length) {
      return { ch: a.s[k], color: ev.palette[a.k.charCodeAt(k) - 48] || null, tilt: 0 };
    }
    const st = t - a.d - a.s.length * ev.tick;
    return { ch: ev.to[r][c], color: this.rest(ev.toColors, r, c), tilt: settleTilt(st, ev.settle) };
  }

  // Resting color of a picture tile: a palette code looked up in ev.colors.
  rest(grid, r, c) {
    const code = grid?.[r]?.[c];
    if (!code || code === ' ' || code === '.') return null;
    return this.ev.colors?.[code] || null;
  }

  _loop() {
    if (this._raf) return;
    const step = () => {
      this._raf = 0;
      const ev = this.ev;
      const t = this.serverNow() - ev.showAt;
      if (t >= 0 && this.playedSeq !== ev.seq) {
        this.playedSeq = ev.seq;
        if (ev.tiles.length && t < 500 && !this.muted && this.audio) {
          this.audio.currentTime = 0;
          this.audio.play().catch(() => {});
        }
      }
      for (let i = 0; i < this.tiles.length; i++) {
        const s = this.tileState(i, t);
        const tile = this.tiles[i];
        const key = s.ch + (s.color || '') + s.tilt.toFixed(2);
        if (key === tile.key) continue;
        tile.key = key;
        tile.span.textContent = s.ch === ' ' ? '' : s.ch;
        tile.face.style.backgroundColor = s.color || '';
        tile.span.style.color = s.color && isLight(s.color) ? '#111' : '';
        tile.face.style.transform = s.tilt ? `perspective(400px) rotateX(${-8 * s.tilt}deg)` : '';
      }
      if (t < ev.duration + 50) this._raf = requestAnimationFrame(step);
    };
    this._raf = requestAnimationFrame(step);
  }
}

// Settle wobble: 0 → 1 over the first third, back to 0 over the rest.
export function settleTilt(st, settle) {
  if (st < 0 || st >= settle) return 0;
  const up = settle / 3;
  const x = st < up ? st / up : 1 - (st - up) / (settle - up);
  return x * x * (3 - 2 * x);
}

function isLight(hex) {
  const n = parseInt(hex.slice(1), 16);
  const r = n >> 16, g = (n >> 8) & 255, b = n & 255;
  return 0.299 * r + 0.587 * g + 0.114 * b > 160;
}

// Connection with automatic reconnect and NTP-style clock sync.
export class FlipConnection {
  constructor({ role, name, onShow, onStatus, onWelcome, onConnection }) {
    this.role = role;
    this.name = name;
    this.handlers = { onShow, onStatus, onWelcome, onConnection };
    this.samples = [];
    this.offset = 0;
    this.id = sessionStorage.getItem('flipboard.clientId') || crypto.randomUUID?.() || String(Math.random()).slice(2);
    sessionStorage.setItem('flipboard.clientId', this.id);
    this._connect(500);
  }

  _connect(backoff) {
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    const ws = new WebSocket(`${proto}//${location.host}/ws`);
    this.ws = ws;
    let pinger;
    ws.onopen = () => {
      backoff = 500;
      this.samples = [];
      ws.send(JSON.stringify({ type: 'hello', id: this.id, name: this.name, platform: 'web', role: this.role }));
      const ping = () => ws.readyState === 1 && ws.send(JSON.stringify({ type: 'ping', t0: Date.now() }));
      for (let i = 0; i < 5; i++) setTimeout(ping, i * 150);
      pinger = setInterval(ping, 15000);
      this.handlers.onConnection?.(true);
    };
    ws.onmessage = (m) => {
      const msg = JSON.parse(m.data);
      switch (msg.type) {
        case 'pong': this._sample(msg); break;
        case 'show': this.handlers.onShow?.(msg); break;
        case 'status': this.handlers.onStatus?.(msg); break;
        case 'welcome': this.handlers.onWelcome?.(msg); break;
      }
    };
    ws.onclose = () => {
      clearInterval(pinger);
      this.handlers.onConnection?.(false);
      setTimeout(() => this._connect(Math.min(backoff * 2, 10000)), backoff);
    };
  }

  _sample({ t0, server }) {
    const t1 = Date.now();
    const rtt = t1 - t0;
    this.samples.push({ rtt, offset: server - (t0 + t1) / 2 });
    if (this.samples.length > 8) this.samples.shift();
    // The sample with the smallest round trip has the least queueing error.
    this.offset = this.samples.reduce((a, b) => (b.rtt < a.rtt ? b : a)).offset;
  }

  command(action) {
    if (this.ws?.readyState === 1) this.ws.send(JSON.stringify({ type: 'command', action }));
  }
}
