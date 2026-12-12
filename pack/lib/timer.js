// Timer and stopwatch shared by bar.html (shows it, rings) and quick.html (the panel).
// State lives in localStorage, so every bar and the panel see the same one:
//   mode   'timer' | 'sw'
//   total  timer length, ms
//   end    timer running: when it ends (epoch ms); 0 = stopped or paused
//   left   timer paused: ms left (0 = not started)
//   rung   the end that has already rung (one bar rings, not all of them)
//   t0     stopwatch running: when it (re)started; 0 = stopped
//   acc    stopwatch: ms counted before t0
const KEY = 'mw4w.timer';

export function timerState() {
  try {
    return { mode: 'timer', total: 300000, end: 0, left: 0, rung: 0, t0: 0, acc: 0, ...JSON.parse(localStorage.getItem(KEY) ?? '{}') };
  } catch {
    return { mode: 'timer', total: 300000, end: 0, left: 0, rung: 0, t0: 0, acc: 0 };
  }
}

export function saveTimer(t) {
  localStorage.setItem(KEY, JSON.stringify(t));
}

// ms left on the timer (negative once it is over), or counted by the stopwatch
export function timerLeft(t, now = Date.now()) {
  return t.end ? t.end - now : t.left || t.total;
}
export function swTime(t, now = Date.now()) {
  return t.acc + (t.t0 ? now - t.t0 : 0);
}

// up: a stopwatch (whole seconds passed, 'tenths' adds them); else a timer (seconds left, rounded up)
export function fmt(ms, up = false) {
  const tenths = up === 'tenths';
  ms = Math.max(0, ms);
  const s = up ? Math.floor(ms / 1000) : Math.ceil(ms / 1000);
  const h = Math.floor(s / 3600);
  const mm = String(Math.floor(s / 60) % 60).padStart(h ? 2 : 1, '0');
  const ss = String(s % 60).padStart(2, '0');
  return (h ? `${h}:` : '') + `${mm}:${ss}` + (tenths ? `.${Math.floor(ms / 100) % 10}` : '');
}

// actions (the panel's buttons, the bar's right click)
export const act = {
  start(t) {
    if (t.mode === 'sw') return t.t0 ? { ...t, acc: swTime(t), t0: 0 } : { ...t, t0: Date.now() };
    if (t.end) return { ...t, end: 0, left: Math.max(0, t.end - Date.now()) }; // pause
    return { ...t, end: Date.now() + (t.left || t.total), left: 0 };
  },
  reset(t) {
    return t.mode === 'sw' ? { ...t, t0: 0, acc: 0 } : { ...t, end: 0, left: 0 };
  },
  set(t, ms) {
    ms = Math.max(1000, Math.min(24 * 3600000, ms));
    return t.end ? { ...t, total: ms, end: Date.now() + ms } : { ...t, total: ms, left: 0 };
  },
  add(t, ms) {
    if (t.end) return { ...t, end: Math.max(Date.now() + 1000, t.end + ms) };
    return act.set(t, (t.left || t.total) + ms);
  },
};

// one beep pattern; ringing repeats it until stopped
let ctx;
export function beep() {
  ctx ??= new AudioContext();
  const now = ctx.currentTime;
  for (let i = 0; i < 3; i++) {
    const o = ctx.createOscillator();
    const g = ctx.createGain();
    o.frequency.value = 880;
    g.gain.setValueAtTime(0, now + i * 0.25);
    g.gain.linearRampToValueAtTime(0.25, now + i * 0.25 + 0.01);
    g.gain.linearRampToValueAtTime(0, now + i * 0.25 + 0.18);
    o.connect(g).connect(ctx.destination);
    o.start(now + i * 0.25);
    o.stop(now + i * 0.25 + 0.2);
  }
}
