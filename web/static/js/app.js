/*
 * SC25K front-end — vanilla JS, no build step.
 *
 * Sections:
 *   1. Helpers (DOM, formatting, storage, icons)
 *   2. API client
 *   3. App state + data loading
 *   4. Views: home, history, profile
 *   5. Workout engine (timestamp based timer)
 *   6. Feedback: sound, vibration, wake lock, confetti, toast
 *   7. Dialogs and boot
 *
 * The timer never counts ticks. It stores how many milliseconds were spent
 * running (`activeMs`) plus the timestamp the current running stretch began
 * (`runningSince`). Everything else (current interval, countdown, progress)
 * is derived from those two numbers, so backgrounding the tab, locking the
 * phone or reloading the page cannot make the timer drift.
 */
'use strict';

(() => {
  // ===================================================================== 1.
  const $ = (sel) => document.querySelector(sel);
  const $$ = (sel) => Array.from(document.querySelectorAll(sel));

  function el(tag, attrs = {}, children = []) {
    const node = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs)) {
      if (v == null || v === false) continue;
      if (k === 'class') node.className = v;
      else if (k === 'text') node.textContent = v;
      else if (k.startsWith('on')) node.addEventListener(k.slice(2), v);
      else node.setAttribute(k, v === true ? '' : v);
    }
    for (const c of [].concat(children)) {
      if (c != null) node.append(c instanceof Node ? c : document.createTextNode(String(c)));
    }
    return node;
  }

  // Material icon paths (24×24 viewBox).
  const ICONS = {
    play: 'M8 5v14l11-7z',
    pause: 'M6 19h4V5H6v14zm8-14v14h4V5h-4z',
    stop: 'M6 6h12v12H6z',
    lock: 'M18 8h-1V6c0-2.76-2.24-5-5-5S7 3.24 7 6v2H6c-1.1 0-2 .9-2 2v10c0 1.1.9 2 2 2h12c1.1 0 2-.9 2-2V10c0-1.1-.9-2-2-2zm-6 9c-1.1 0-2-.9-2-2s.9-2 2-2 2 .9 2 2-.9 2-2 2zm3.1-9H8.9V6c0-1.71 1.39-3.1 3.1-3.1 1.71 0 3.1 1.39 3.1 3.1v2z',
    check: 'M12 2C6.48 2 2 6.48 2 12s4.48 10 10 10 10-4.48 10-10S17.52 2 12 2zm-2 15l-5-5 1.41-1.41L10 14.17l7.59-7.59L19 8l-9 9z',
    bolt: 'M11 21h-1l1-7H7.5c-.58 0-.57-.32-.38-.66.19-.34.05-.08.07-.12C8.48 10.94 10.42 7.54 13 3h1l-1 7h3.5c.49 0 .56.33.47.51l-.07.15C12.96 17.55 11 21 11 21z',
    warning: 'M1 21h22L12 2 1 21zm12-3h-2v-2h2v2zm0-4h-2v-4h2v4z',
    help: 'M12 2C6.48 2 2 6.48 2 12s4.48 10 10 10 10-4.48 10-10S17.52 2 12 2zm1 17h-2v-2h2v2zm2.07-7.75l-.9.92C13.45 12.9 13 13.5 13 15h-2v-.5c0-1.1.45-2.1 1.17-2.83l1.24-1.26c.37-.36.59-.86.59-1.41 0-1.1-.9-2-2-2s-2 .9-2 2H8c0-2.21 1.79-4 4-4s4 1.79 4 4c0 .88-.36 1.68-.93 2.25z',
    camera: 'M12 15.2a3.2 3.2 0 1 0 0-6.4 3.2 3.2 0 0 0 0 6.4zM9 2 7.17 4H4c-1.1 0-2 .9-2 2v12c0 1.1.9 2 2 2h16c1.1 0 2-.9 2-2V6c0-1.1-.9-2-2-2h-3.17L15 2H9zm3 15c-2.76 0-5-2.24-5-5s2.24-5 5-5 5 2.24 5 5-2.24 5-5 5z',
    share: 'M18 16.08c-.76 0-1.44.3-1.96.77L8.91 12.7c.05-.23.09-.46.09-.7s-.04-.47-.09-.7l7.05-4.11c.54.5 1.25.81 2.04.81 1.66 0 3-1.34 3-3s-1.34-3-3-3-3 1.34-3 3c0 .24.04.47.09.7L8.04 9.81C7.5 9.31 6.79 9 6 9c-1.66 0-3 1.34-3 3s1.34 3 3 3c.79 0 1.5-.31 2.04-.81l7.12 4.16c-.05.21-.08.43-.08.65 0 1.61 1.31 2.92 2.92 2.92s2.92-1.31 2.92-2.92-1.31-2.92-2.92-2.92z',
    stars: 'M11.99 2C6.47 2 2 6.48 2 12s4.47 10 9.99 10C17.52 22 22 17.52 22 12S17.52 2 11.99 2zm4.24 16L12 15.45 7.77 18l1.12-4.81-3.73-3.23 4.92-.42L12 5l1.92 4.53 4.92.42-3.73 3.23L16.23 18z',
  };

  function icon(name) {
    const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('class', 'icon');
    svg.setAttribute('aria-hidden', 'true');
    const path = document.createElementNS('http://www.w3.org/2000/svg', 'path');
    path.setAttribute('d', ICONS[name]);
    svg.append(path);
    return svg;
  }

  /** 75 → "01:15" */
  function clock(totalSeconds) {
    const s = Math.max(0, Math.ceil(totalSeconds));
    const m = Math.floor(s / 60);
    return `${String(m).padStart(2, '0')}:${String(s % 60).padStart(2, '0')}`;
  }

  /** 90 → "1.5M", 45 → "45S" */
  function shortDuration(seconds) {
    if (seconds < 60) return `${seconds}S`;
    const m = Math.round((seconds / 60) * 10) / 10;
    return `${m}M`;
  }

  /** 4500 → "1H 15M" */
  function longDuration(seconds) {
    const h = Math.floor(seconds / 3600);
    const m = Math.round((seconds % 3600) / 60);
    return h > 0 ? `${h}H ${m}M` : `${m}M`;
  }

  const minutes = (seconds) => `${Math.round((seconds / 60) * 10) / 10} MIN`;

  const PHASE = {
    warmup: { title: 'WARM UP!', label: 'WARM UP', gif: '/img/warmup.gif', size: 60 },
    run: { title: 'RUN!', label: 'RUN', gif: '/img/run.gif', size: 140 },
    walk: { title: 'REST!', label: 'WALK', gif: '/img/eskeleto.gif', size: 60 },
    cooldown: { title: 'CHILL!', label: 'COOL DOWN', gif: '/img/cooldown.gif', size: 60 },
  };

  // localStorage wrapper that never throws (private mode, quota, etc.).
  const local = {
    get(key, fallback = null) {
      try {
        const raw = localStorage.getItem(key);
        return raw == null ? fallback : JSON.parse(raw);
      } catch { return fallback; }
    },
    set(key, value) {
      try { localStorage.setItem(key, JSON.stringify(value)); } catch { /* ignore */ }
    },
    del(key) {
      try { localStorage.removeItem(key); } catch { /* ignore */ }
    },
  };

  const KEYS = {
    workout: 'sc25k.workout',   // active workout (survives reloads)
    pending: 'sc25k.pending',   // runs that failed to reach the server
    onboarded: 'sc25k.onboarded',
  };

  // ===================================================================== 2.
  class ApiError extends Error {
    constructor(status, message) {
      super(message);
      this.status = status;
    }
  }

  async function api(method, path, body) {
    const isBlob = body instanceof Blob;
    const res = await fetch(path, {
      method,
      headers: body ? { 'Content-Type': isBlob ? body.type : 'application/json' } : {},
      body: body ? (isBlob ? body : JSON.stringify(body)) : undefined,
      credentials: 'same-origin',
    });
    const data = res.status === 204 ? {} : await res.json().catch(() => ({}));
    if (!res.ok) throw new ApiError(res.status, data.error || res.statusText);
    return data;
  }

  // ===================================================================== 3.
  const state = {
    stages: [],                 // StageSummary[] ordered by week/day
    stageDetails: new Map(),    // id → Stage (with intervals)
    progress: null,             // /api/progress payload
    completed: new Set(),       // completed stage ids
    view: 'home',
    selectedWeek: null,
    selectedStageId: null,
    lastRun: null,              // result of the run just finished (complete screen)
    runs: new Map(),            // id → run, from the last history load
  };

  const stageFor = (week, day) => state.stages.find((s) => s.week === week && s.day === day);
  const isCompleted = (id) => state.completed.has(id);
  const weekDone = (week) => [1, 2, 3].every((d) => isCompleted((week - 1) * 3 + d));
  const weekUnlocked = (week) => week === 1 || weekDone(week - 1);
  const profile = () => state.progress?.profile ?? { name: 'RUNNER', xp: 0, soundEnabled: true, vibrationEnabled: true };

  async function loadProgress() {
    state.progress = await api('GET', '/api/progress');
    state.completed = new Set(state.progress.completedStageIds);
  }

  async function loadStageDetail(id) {
    if (!state.stageDetails.has(id)) {
      state.stageDetails.set(id, await api('GET', `/api/stages/${id}`));
    }
    return state.stageDetails.get(id);
  }

  // ===================================================================== 4.
  function showView(name) {
    state.view = name;
    for (const v of ['home', 'history', 'profile', 'workout', 'complete']) {
      $(`#view-${v}`).hidden = v !== name;
    }
    $('#console').hidden = name === 'workout' || name === 'complete';
    $$('.controller-port').forEach((p) => p.classList.toggle('plugged-in', p.dataset.view === name));
    window.scrollTo(0, 0);

    if (name === 'home') renderHome();
    if (name === 'history') renderHistory();
    if (name === 'profile') renderProfile();
  }

  // --- Home -------------------------------------------------------------
  let cartObserver = null;

  function renderHome() {
    const p = state.progress;
    $('#xp-total').textContent = `${profile().xp} XP`;
    if (!p) return;
    $('#mission').textContent = p.nextStage
      ? `WEEK ${p.nextStage.week} · DAY ${p.nextStage.day}`
      : 'ALL WEEKS CLEARED!';

    const grid = $('#cartridges');
    grid.replaceChildren(...Array.from({ length: 9 }, (_, i) => cartridge(i + 1)));

    // Zoom the cartridge crossing the middle of the screen (as in the original).
    cartObserver?.disconnect();
    cartObserver = new IntersectionObserver((entries) => {
      for (const e of entries) {
        if (e.isIntersecting) {
          $$('.cartucho-wrapper.active-card').forEach((c) => c.classList.remove('active-card'));
          e.target.classList.add('active-card');
        }
      }
    }, { rootMargin: '-40% 0px -40% 0px', threshold: 0.1 });
    $$('.cartucho-wrapper').forEach((c) => cartObserver.observe(c));
  }

  function cartridge(week) {
    const unlocked = weekUnlocked(week);
    const blocks = (cls) => el('div', { class: `cartucho-detalhe ${cls}` }, [
      ...Array.from({ length: 5 }, () => el('div', { class: 'bloco' })),
      el('div', { class: `bloco ${cls === 'esquerda' ? 'parafuso' : 'parafuso2'}` }),
    ]);
    const pips = el('span', { class: 'pips' }, [1, 2, 3].map((d) =>
      el('span', { class: `pip${isCompleted((week - 1) * 3 + d) ? ' done' : ''}` })));

    return el('button', {
      type: 'button',
      class: `cartucho-wrapper${unlocked ? '' : ' locked'}`,
      'aria-label': `Week ${week}${unlocked ? '' : ' (locked)'}`,
      'aria-disabled': unlocked ? null : 'true',
      onclick: () => {
        if (unlocked) openDayDialog(week);
        else toast(`CLEAR WEEK ${week - 1} TO UNLOCK`, 'warning');
      },
    }, [
      el('div', { class: 'cartucho' }, [
        el('div', { class: 'cartucho-centro' }, [
          blocks('esquerda'),
          blocks('direita'),
          el('div', { class: 'logo-wrapper' }, [
            el('div', { class: `label-img week-${week}` }),
            unlocked ? null : el('div', { class: 'lock-overlay' }, [icon('lock')]),
          ]),
          el('div', { class: 'cartucho-inset' }),
        ]),
      ]),
      el('div', { class: 'cart-caption alien-font' }, [`WEEK ${week}`, pips]),
    ]);
  }

  // --- History ----------------------------------------------------------
  async function renderHistory() {
    const list = $('#history-list');
    list.replaceChildren(el('div', { class: 'empty-state alien-font', text: 'LOADING…' }));
    let runs;
    try {
      runs = await api('GET', '/api/runs?limit=100');
    } catch {
      list.replaceChildren(el('div', { class: 'empty-state alien-font', text: 'COULD NOT READ MEMORY CARD. CHECK YOUR CONNECTION.' }));
      return;
    }

    const pending = local.get(KEYS.pending, []);
    const items = [];
    for (const p of pending) {
      const st = state.stages.find((s) => s.id === p.stageId);
      items.push(historyItem({
        title: st ? `WEEK ${st.week} · DAY ${st.day}` : `STAGE ${p.stageId}`,
        when: new Date(p.at),
        badge: ['WAITING SYNC', 'text-warning'],
        meta: longDuration(p.elapsedSeconds),
        xp: '…',
      }));
    }
    state.runs = new Map(runs.map((r) => [r.id, r]));
    for (const r of runs) {
      const badge = r.status === 'completed'
        ? [r.isRepeat ? 'REPEAT' : 'CLEAR', 'text-positive']
        : [`QUIT ${Math.round(r.progress * 100)}%`, 'text-negative'];
      items.push(historyItem({
        title: `WEEK ${r.stage.week} · DAY ${r.stage.day}`,
        when: new Date(r.createdAt),
        badge,
        meta: longDuration(r.elapsedSeconds),
        xp: `+${r.xpEarned} XP`,
        run: r,
      }));
    }

    if (items.length === 0) {
      items.push(el('div', { class: 'empty-state alien-font' }, ['NO SAVES YET.', el('br'), 'CLEAR YOUR FIRST STAGE!']));
    }
    list.replaceChildren(...items);
  }

  function historyItem({ title, when, badge, meta, xp, run = null }) {
    const date = when.toLocaleDateString(undefined, { day: '2-digit', month: 'short', year: 'numeric' }).toUpperCase();
    const time = when.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });

    const thumb = run?.photoUrl
      ? el('button', { type: 'button', class: 'h-thumb', 'aria-label': 'View photo', onclick: () => openPhoto(run) },
        [el('img', { src: run.photoUrl, alt: '', loading: 'lazy' })])
      : null;

    let actions = null;
    if (run) {
      actions = el('div', { class: 'history-actions' }, [
        run.photoUrl ? null : el('button', {
          type: 'button',
          class: 'border-btn alien-font text-info',
          onclick: () => pickPhoto(run.id, () => renderHistory()),
        }, [icon('camera'), ' PHOTO']),
        run.status === 'completed' ? el('button', {
          type: 'button',
          class: 'border-btn alien-font text-info',
          onclick: () => shareRun(runCard(run)),
        }, [icon('share'), ' SHARE']) : null,
      ]);
    }

    return el('div', { class: `retro-panel history-item${thumb ? ' has-photo' : ''}` }, [
      thumb,
      el('span', { class: 'star-font h-title', text: title }),
      el('span', { class: `alien-font badge ${badge[1]}`, text: badge[0] }),
      el('span', { class: 'alien-font h-meta', text: `${date} ${time} · ${meta}` }),
      el('span', { class: 'star-font h-xp', text: xp }),
      actions,
    ]);
  }

  // --- Photos -----------------------------------------------------------
  let photoTarget = null; // { runId, done }

  /** Opens the camera / file picker and uploads the result to runId. */
  function pickPhoto(runId, done) {
    photoTarget = { runId, done };
    const input = $('#photo-input');
    input.value = '';
    input.click();
  }

  async function onPhotoPicked(e) {
    const file = e.target.files?.[0];
    const target = photoTarget;
    photoTarget = null;
    if (!file || !target) return;

    toast('UPLOADING PHOTO…', 'info', 60000);
    try {
      const blob = await resizeImage(file, 1280, 0.82);
      const { photoUrl } = await api('PUT', `/api/runs/${target.runId}/photo`, blob);
      toast('PHOTO SAVED!', 'positive');
      target.done?.(photoUrl);
    } catch (err) {
      toast(err instanceof ApiError ? `PHOTO REJECTED: ${err.message.toUpperCase()}` : 'UPLOAD FAILED. TRY AGAIN WITH SIGNAL.', 'negative');
    }
  }

  /**
   * Shrinks a photo to at most maxSide pixels and re-encodes it as JPEG, so
   * uploads are small (~200 KB) even on mobile data. Honours EXIF rotation.
   */
  async function resizeImage(file, maxSide, quality) {
    let source;
    try {
      source = await createImageBitmap(file, { imageOrientation: 'from-image' });
    } catch {
      source = await new Promise((resolve, reject) => {
        const img = new Image();
        img.onload = () => resolve(img);
        img.onerror = () => reject(new Error('not an image'));
        img.src = URL.createObjectURL(file);
      });
    }
    const w = source.width;
    const h = source.height;
    const scale = Math.min(1, maxSide / Math.max(w, h));
    const canvas = document.createElement('canvas');
    canvas.width = Math.round(w * scale);
    canvas.height = Math.round(h * scale);
    canvas.getContext('2d').drawImage(source, 0, 0, canvas.width, canvas.height);
    source.close?.();
    return new Promise((resolve, reject) =>
      canvas.toBlob((b) => (b ? resolve(b) : reject(new Error('encode failed'))), 'image/jpeg', quality));
  }

  function openPhoto(run) {
    $('#photo-title').textContent = `WEEK ${run.stage.week} · DAY ${run.stage.day}`;
    $('#photo-full').src = run.photoUrl;
    $('#photo-remove').onclick = async () => {
      try {
        await api('DELETE', `/api/runs/${run.id}/photo`);
        $('#dlg-photo').close();
        toast('PHOTO REMOVED.', 'info');
        renderHistory();
      } catch {
        toast('COULD NOT REMOVE THE PHOTO.', 'negative');
      }
    };
    $('#dlg-photo').showModal();
  }

  // --- Profile ----------------------------------------------------------
  function renderProfile() {
    const p = state.progress;
    const prof = profile();
    $('#name-input').value = prof.name;
    $('#stat-xp').textContent = prof.xp;
    $('#stat-cleared').textContent = p ? `${p.completedCount}/${p.totalCount}` : '–';
    $('#stat-runs').textContent = p ? p.totalRuns : '–';
    $('#stat-time').textContent = p ? longDuration(p.totalRunSeconds) : '–';
    $('#opt-sound').checked = prof.soundEnabled;
    $('#opt-vibration').checked = prof.vibrationEnabled;
  }

  async function patchProfile(patch) {
    try {
      const updated = await api('PATCH', '/api/profile', patch);
      if (state.progress) state.progress.profile = updated;
      renderProfile();
      return true;
    } catch (err) {
      toast(err instanceof ApiError ? err.message.toUpperCase() : 'OFFLINE — NOT SAVED', 'negative');
      renderProfile();
      return false;
    }
  }

  // ===================================================================== 5.
  /**
   * Active workout. Persisted to localStorage on every state change.
   * @type {null | {stage: object, activeMs: number, runningSince: number|null,
   *                skippedSeconds: number, lastIndex: number}}
   */
  let workout = null;
  let tickHandle = null;

  // Start offset (seconds) of each interval, plus the total at the end.
  function offsets(intervals) {
    const out = [0];
    for (const iv of intervals) out.push(out[out.length - 1] + iv.duration);
    return out;
  }

  /** Seconds actually spent moving (pauses excluded). */
  function activeSeconds(w, now = Date.now()) {
    return (w.activeMs + (w.runningSince ? now - w.runningSince : 0)) / 1000;
  }

  /** Position inside the plan in seconds (includes a skipped warm-up). */
  function planPosition(w, now) {
    return w.skippedSeconds + activeSeconds(w, now);
  }

  function snapshot(w, now = Date.now()) {
    const ivs = w.stage.intervals;
    const offs = offsets(ivs);
    const total = offs[offs.length - 1];
    const pos = Math.min(planPosition(w, now), total);
    let index = ivs.length - 1;
    for (let i = 0; i < ivs.length; i++) {
      if (pos < offs[i + 1]) { index = i; break; }
    }
    return {
      index,
      interval: ivs[index],
      next: ivs[index + 1] || null,
      remainingInInterval: offs[index + 1] - pos,
      remainingTotal: total - pos,
      progress: pos / total,
      done: pos >= total,
      total,
    };
  }

  function saveWorkout() {
    if (workout) local.set(KEYS.workout, workout);
    else local.del(KEYS.workout);
  }

  async function beginWorkout(stageId) {
    let stage;
    try {
      stage = await loadStageDetail(stageId);
    } catch {
      toast('COULD NOT LOAD THIS STAGE. CHECK YOUR CONNECTION.', 'negative');
      return;
    }
    workout = { stage, activeMs: 0, runningSince: null, skippedSeconds: 0, lastIndex: 0 };
    saveWorkout();
    showView('workout');
    renderWorkout();
  }

  function resumeSavedWorkout() {
    const saved = local.get(KEYS.workout);
    if (!saved?.stage?.intervals?.length) return false;
    workout = saved;
    showView('workout');
    if (snapshot(workout).done) {
      finishWorkout();
    } else {
      renderWorkout();
      if (workout.runningSince) startTicking();
      toast(workout.runningSince ? 'RUN RESTORED. KEEP GOING!' : 'RUN RESTORED! PRESS START TO CONTINUE.', 'info');
    }
    return true;
  }

  function playPause() {
    if (!workout) return;
    unlockAudio();
    const now = Date.now();
    if (workout.runningSince) {
      workout.activeMs += now - workout.runningSince;
      workout.runningSince = null;
      stopTicking();
      releaseWakeLock();
    } else {
      workout.runningSince = now;
      startTicking();
      requestWakeLock();
    }
    saveWorkout();
    renderWorkout();
  }

  function skipWarmup() {
    if (!workout) return;
    const snap = snapshot(workout);
    if (snap.index !== 0 || snap.interval.type !== 'warmup') return;
    workout.skippedSeconds += snap.remainingInInterval;
    workout.lastIndex = 1;
    saveWorkout();
    renderWorkout();
    toast('WARMUP SKIPPED. RUN STARTED!', 'info');
  }

  function startTicking() {
    stopTicking();
    tickHandle = setInterval(tick, 250);
  }

  function stopTicking() {
    if (tickHandle) clearInterval(tickHandle);
    tickHandle = null;
  }

  function tick() {
    if (!workout) return stopTicking();
    const snap = snapshot(workout);
    if (snap.done) return finishWorkout();
    if (snap.index !== workout.lastIndex) {
      workout.lastIndex = snap.index;
      saveWorkout();
      beep();
      vibrate([100, 50, 100]);
    }
    renderWorkout(snap);
  }

  function renderWorkout(snap = workout && snapshot(workout)) {
    if (!workout || !snap) return;
    const { stage } = workout;
    const phase = PHASE[snap.interval.type];
    const running = Boolean(workout.runningSince);

    $('#w-title').textContent = `WEEK ${stage.week} · DAY ${stage.day}`;
    $('#w-step').textContent = `${snap.index + 1}/${stage.intervals.length}`;

    const phaseEl = $('#w-phase');
    phaseEl.textContent = phase.title;
    phaseEl.className = `street-font phase snes-blink phase-${snap.interval.type}`;

    const gif = $('#w-gif');
    if (gif.getAttribute('src') !== phase.gif) {
      gif.src = phase.gif;
      gif.width = phase.size;
      gif.removeAttribute('height');
    }

    $('#w-timer').textContent = clock(snap.remainingInInterval);
    $('#w-next').textContent = snap.next
      ? `NEXT: ${PHASE[snap.next.type].label} ${shortDuration(snap.next.duration)}`
      : 'LAST STRETCH!';
    $('#w-left').textContent = `TOTAL LEFT ${clock(snap.remainingTotal)}`;
    $('#w-paused').hidden = running;

    const pct = Math.round(snap.progress * 100);
    $('#bar-fill').style.width = `${pct}%`;
    $('.retro-bar').setAttribute('aria-valuenow', String(pct));

    const play = $('#btn-play');
    play.replaceChildren(icon(running ? 'pause' : 'play'));
    play.setAttribute('aria-label', running ? 'Pause' : 'Start');

    $('#skip-warmup').hidden = !(snap.index === 0 && snap.interval.type === 'warmup');
    document.title = running ? `${clock(snap.remainingInInterval)} ${phase.label} · SC25K` : 'SC25K';
  }

  // --- Quit ------------------------------------------------------------
  let wasRunningBeforeQuit = false;

  function askQuit() {
    if (!workout) return;
    wasRunningBeforeQuit = Boolean(workout.runningSince);
    if (wasRunningBeforeQuit) playPause();
    $('#dlg-quit').showModal();
  }

  function cancelQuit() {
    $('#dlg-quit').close();
    if (wasRunningBeforeQuit && workout && !workout.runningSince) playPause();
  }

  async function confirmQuit() {
    $('#dlg-quit').close();
    if (!workout) return;
    const w = workout;
    const moved = Math.floor(activeSeconds(w));
    endWorkoutSession();

    if (moved < 60) {
      toast('RUN DISREGARDED (QUIT TOO EARLY).', 'warning');
      showView('home');
      return;
    }
    const result = await submitRun({
      stageId: w.stage.id,
      status: 'canceled',
      completedSeconds: moved,
      elapsedSeconds: moved,
    });
    if (result) toast(`GAME OVER · +${result.run.xpEarned} XP SAVED · RUN MARKED INCOMPLETE.`, 'warning');
    showView('home');
  }

  // --- Finish ----------------------------------------------------------
  async function finishWorkout() {
    if (!workout) return;
    const w = workout;
    const elapsed = Math.floor(activeSeconds(w));
    endWorkoutSession();

    showView('complete');
    $('#c-stage').textContent = `WEEK ${w.stage.week} · DAY ${w.stage.day} · ${longDuration(elapsed)}`;
    $('#c-xp').textContent = '+0 XP';
    $('#c-note').textContent = 'SAVING…';
    $('#c-star').replaceChildren(icon('stars'));
    $('#c-photo').hidden = true;
    $('#c-photo').replaceChildren(icon('camera'), ' ADD PHOTO');
    $('#c-photo-preview').hidden = true;
    state.lastRun = { week: w.stage.week, day: w.stage.day, xp: null, elapsed, isRepeat: false, photoUrl: null, when: new Date() };
    victorySound();
    vibrate([200, 100, 200, 100, 400]);
    fireConfetti(3500);

    const result = await submitRun({
      stageId: w.stage.id,
      status: 'completed',
      completedSeconds: w.stage.totalSeconds,
      elapsedSeconds: elapsed,
    }, { quiet: true });

    if (result) {
      Object.assign(state.lastRun, { runId: result.run.id, xp: result.run.xpEarned, isRepeat: result.run.isRepeat });
      $('#c-photo').hidden = false;
      animateNumber($('#c-xp'), result.run.xpEarned, (n) => `+${n} XP`);
      $('#c-note').textContent = result.run.isRepeat
        ? 'REPEAT RUN — 50% XP. DAY ALREADY CLEARED.'
        : nextStageNote();
    } else {
      $('#c-xp').textContent = '+? XP';
      $('#c-note').textContent = 'OFFLINE — RUN SAVED ON THIS DEVICE. IT WILL SYNC AUTOMATICALLY.';
    }
  }

  function addPhotoToLastRun() {
    const last = state.lastRun;
    if (!last?.runId) return;
    pickPhoto(last.runId, (photoUrl) => {
      last.photoUrl = photoUrl;
      const img = $('#c-photo-preview');
      img.src = photoUrl;
      img.hidden = false;
      $('#c-photo').replaceChildren(icon('camera'), ' CHANGE PHOTO');
    });
  }

  // --- Share card -------------------------------------------------------
  /** Data for the share card from a stored run. */
  function runCard(run) {
    return {
      week: run.stage.week,
      day: run.stage.day,
      xp: run.xpEarned,
      elapsed: run.elapsedSeconds,
      isRepeat: run.isRepeat,
      photoUrl: run.photoUrl || null,
      when: new Date(run.createdAt),
    };
  }

  function loadImage(src) {
    return new Promise((resolve, reject) => {
      const img = new Image();
      img.onload = () => resolve(img);
      img.onerror = reject;
      img.src = src;
    });
  }

  /** Draws img to fill the box (like CSS object-fit: cover). */
  function drawCover(ctx, img, x, y, w, h) {
    const scale = Math.max(w / img.width, h / img.height);
    const sw = w / scale;
    const sh = h / scale;
    ctx.drawImage(img, (img.width - sw) / 2, (img.height - sh) / 2, sw, sh, x, y, w, h);
  }

  /**
   * Renders a 1080×1350 (Instagram portrait) PNG of a finished run: the run
   * photo (or the week's cartridge art) on top, the retro "MISSION COMPLETE"
   * panel below.
   */
  async function renderShareCard(card) {
    const W = 1080;
    const H = 1350;
    const canvas = document.createElement('canvas');
    canvas.width = W;
    canvas.height = H;
    const ctx = canvas.getContext('2d');

    await Promise.all(['96px street', '72px star', '36px alien', '30px snes']
      .map((f) => document.fonts.load(f).catch(() => {})));

    // Background + stars
    ctx.fillStyle = '#090a0f';
    ctx.fillRect(0, 0, W, H);
    ctx.fillStyle = '#fff';
    for (let i = 0; i < 260; i++) {
      const s = Math.random() < 0.85 ? 2 : 4;
      ctx.fillRect(Math.floor(Math.random() * W), Math.floor(Math.random() * H), s, s);
    }

    // Picture: run photo, else the week cartridge label
    const picH = 760;
    try {
      const img = await loadImage(card.photoUrl || `/img/weeks/week${card.week}.jpg`);
      drawCover(ctx, img, 40, 40, W - 80, picH);
      const fade = ctx.createLinearGradient(0, picH - 160, 0, picH + 40);
      fade.addColorStop(0, 'rgba(9,10,15,0)');
      fade.addColorStop(1, 'rgba(9,10,15,0.85)');
      ctx.fillStyle = fade;
      ctx.fillRect(40, picH - 160, W - 80, 200);
    } catch { /* keep the starfield */ }
    ctx.strokeStyle = '#fff';
    ctx.lineWidth = 6;
    ctx.strokeRect(40, 40, W - 80, picH);

    // Text panel
    ctx.textAlign = 'center';
    ctx.textBaseline = 'middle';
    ctx.shadowColor = '#000';
    ctx.shadowOffsetX = 5;
    ctx.shadowOffsetY = 5;

    // Draws centred text, shrinking the font until it fits the card width.
    const text = (str, y, size, family, color) => {
      let px = size;
      ctx.font = `${px}px ${family}`;
      while (px > 12 && ctx.measureText(str).width > W - 120) {
        px -= 2;
        ctx.font = `${px}px ${family}`;
      }
      ctx.fillStyle = color;
      ctx.fillText(str, W / 2, y);
    };

    text('MISSION COMPLETE!', 900, 96, 'street', '#ffc107');
    text(card.xp == null ? '+? XP' : `+${card.xp} XP`, 1020, 80, 'star', '#ffd54f');

    ctx.shadowOffsetX = 3;
    ctx.shadowOffsetY = 3;
    text(`WEEK ${card.week} · DAY ${card.day} · ${longDuration(card.elapsed)}`, 1120, 40, 'alien', '#fff');

    const date = card.when.toLocaleDateString(undefined, { day: '2-digit', month: 'short', year: 'numeric' }).toUpperCase();
    text(`${profile().name} · ${date}${card.isRepeat ? ' · REPEAT' : ''}`, 1200, 30, 'snes', '#a0a0a0');
    text('SC25K', 1275, 34, 'star', '#f44336');

    return new Promise((resolve, reject) =>
      canvas.toBlob((b) => (b ? resolve(b) : reject(new Error('render failed'))), 'image/png'));
  }

  /** Shares the card through the OS share sheet, or downloads it. */
  async function shareRun(card) {
    let blob;
    try {
      blob = await renderShareCard(card);
    } catch {
      toast('COULD NOT CREATE THE IMAGE.', 'negative');
      return;
    }
    const name = `sc25k-week${card.week}-day${card.day}.png`;
    const file = new File([blob], name, { type: 'image/png' });
    const data = { files: [file], title: 'SC25K', text: `Week ${card.week} Day ${card.day} cleared on SC25K!` };
    if (navigator.canShare?.(data)) {
      try {
        await navigator.share(data);
        return;
      } catch (err) {
        if (err?.name === 'AbortError') return; // user closed the share sheet
      }
    }
    const url = URL.createObjectURL(blob);
    const a = el('a', { href: url, download: name });
    document.body.append(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 10000);
    toast('IMAGE SAVED!', 'positive');
  }

  function nextStageNote() {
    const next = state.progress?.nextStage;
    return next ? `DAY SAVED! NEXT: WEEK ${next.week} · DAY ${next.day}` : 'YOU CLEARED THE WHOLE PROGRAM. 5K HERO!';
  }

  /** Stop timers and forget the local workout (the run is submitted separately). */
  function endWorkoutSession() {
    stopTicking();
    releaseWakeLock();
    workout = null;
    saveWorkout();
    document.title = 'SC25K';
  }

  // --- Saving runs (with offline queue) --------------------------------
  /**
   * POST a run. On network/server failure the run is queued in localStorage
   * and retried later (on load and when the browser comes back online).
   * Returns the API result or null.
   */
  async function submitRun(payload, { quiet = false } = {}) {
    try {
      const result = await api('POST', '/api/runs', payload);
      await refreshAfterRun(result);
      return result;
    } catch (err) {
      if (err instanceof ApiError && err.status < 500 && err.status !== 401) {
        toast(`RUN REJECTED: ${err.message.toUpperCase()}`, 'negative');
        return null;
      }
      const pending = local.get(KEYS.pending, []);
      pending.push({ ...payload, at: new Date().toISOString() });
      local.set(KEYS.pending, pending);
      if (!quiet) toast('OFFLINE — RUN SAVED ON THIS DEVICE. IT WILL SYNC.', 'warning');
      return null;
    }
  }

  async function refreshAfterRun(result) {
    if (state.progress) state.progress.profile = result.profile;
    try { await loadProgress(); } catch { /* keep the old numbers */ }
  }

  let flushing = false;
  async function flushPending() {
    if (flushing) return;
    const pending = local.get(KEYS.pending, []);
    if (pending.length === 0) return;
    flushing = true;
    const left = [];
    let synced = 0;
    for (const p of pending) {
      const { at, ...payload } = p;
      try {
        await api('POST', '/api/runs', payload);
        synced++;
      } catch (err) {
        // Keep it for later unless the server says it is invalid.
        if (!(err instanceof ApiError) || err.status >= 500 || err.status === 401) left.push(p);
      }
    }
    local.set(KEYS.pending, left);
    flushing = false;
    if (synced > 0) {
      toast(`${synced} OFFLINE RUN${synced > 1 ? 'S' : ''} SYNCED!`, 'positive');
      try { await loadProgress(); } catch { /* ignore */ }
      if (state.view === 'home' || state.view === 'history' || state.view === 'profile') showView(state.view);
    }
  }

  // ===================================================================== 6.
  let audioCtx = null;

  // Browsers (iOS especially) only allow audio after a user gesture, so the
  // AudioContext is created on the first START press and then reused.
  function unlockAudio() {
    if (!audioCtx) {
      const Ctx = window.AudioContext || window.webkitAudioContext;
      if (Ctx) audioCtx = new Ctx();
    }
    audioCtx?.resume?.();
  }

  function tone(freq, start, dur, { type = 'square', gain = 0.08 } = {}) {
    const osc = audioCtx.createOscillator();
    const g = audioCtx.createGain();
    osc.type = type;
    osc.frequency.setValueAtTime(freq, start);
    g.gain.setValueAtTime(gain, start);
    g.gain.exponentialRampToValueAtTime(0.001, start + dur + 0.15);
    osc.connect(g).connect(audioCtx.destination);
    osc.start(start);
    osc.stop(start + dur + 0.2);
  }

  function beep() {
    if (!profile().soundEnabled || !audioCtx) return;
    try {
      const t = audioCtx.currentTime;
      tone(440, t, 0.15, { gain: 0.1 });
    } catch { /* ignore */ }
  }

  function victorySound() {
    if (!profile().soundEnabled || !audioCtx) return;
    try {
      const t = audioCtx.currentTime;
      // Two arpeggiated 8-bit phrases + a bass note, as in the original.
      [[523.25, 0, 0.12], [659.25, 0.12, 0.12], [783.99, 0.24, 0.12], [1046.5, 0.36, 0.25],
        [587.33, 0.70, 0.10], [739.99, 0.80, 0.10], [880.0, 0.90, 0.10], [1174.7, 1.00, 0.35]]
        .forEach(([f, at, d]) => tone(f, t + at, d));
      tone(130.81, t + 0.36, 1.1, { type: 'triangle', gain: 0.06 });
    } catch { /* ignore */ }
  }

  function vibrate(pattern) {
    if (profile().vibrationEnabled && navigator.vibrate) {
      try { navigator.vibrate(pattern); } catch { /* ignore */ }
    }
  }

  let wakeLock = null;
  async function requestWakeLock() {
    try {
      if ('wakeLock' in navigator && !wakeLock) {
        wakeLock = await navigator.wakeLock.request('screen');
        wakeLock.addEventListener('release', () => { wakeLock = null; });
      }
    } catch { /* not supported or denied */ }
  }
  function releaseWakeLock() {
    wakeLock?.release().catch(() => {});
    wakeLock = null;
  }

  let toastTimer = null;
  function toast(message, kind = 'info', ms = 3500) {
    const t = $('#toast');
    t.textContent = message;
    t.className = `toast alien-font toast-${kind}`;
    t.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { t.hidden = true; }, ms);
  }

  function animateNumber(node, target, format) {
    const start = performance.now();
    const duration = 1200;
    node.classList.remove('xp-counter');
    void node.offsetWidth; // restart the CSS pulse animation
    node.classList.add('xp-counter');
    const step = (now) => {
      const p = Math.min((now - start) / duration, 1);
      const eased = 1 - (1 - p) * (1 - p);
      node.textContent = format(Math.round(eased * target));
      if (p < 1) requestAnimationFrame(step);
    };
    requestAnimationFrame(step);
  }

  function fireConfetti(ms) {
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    const canvas = $('#confetti');
    const ctx = canvas.getContext('2d');
    const dpr = window.devicePixelRatio || 1;
    canvas.width = innerWidth * dpr;
    canvas.height = innerHeight * dpr;
    ctx.scale(dpr, dpr);
    const colors = ['#ffd54f', '#f44336', '#00bcd4', '#4caf50', '#ffffff', '#1454b4'];
    const parts = Array.from({ length: 160 }, () => ({
      x: Math.random() * innerWidth,
      y: -20 - Math.random() * innerHeight * 0.5,
      vx: (Math.random() - 0.5) * 3,
      vy: 2 + Math.random() * 3,
      size: 4 + Math.floor(Math.random() * 3) * 2, // chunky "pixels"
      color: colors[Math.floor(Math.random() * colors.length)],
    }));
    const end = performance.now() + ms;
    const frame = (now) => {
      ctx.clearRect(0, 0, innerWidth, innerHeight);
      for (const p of parts) {
        p.x += p.vx;
        p.y += p.vy;
        p.vy += 0.03;
        ctx.fillStyle = p.color;
        ctx.fillRect(Math.round(p.x), Math.round(p.y), p.size, p.size);
      }
      if (now < end) requestAnimationFrame(frame);
      else ctx.clearRect(0, 0, innerWidth, innerHeight);
    };
    requestAnimationFrame(frame);
  }

  function renderStars() {
    // Random box-shadow star fields (the original generated these in Sass).
    // Spread over 4000px so the 2000px scroll animation never shows a gap.
    const field = (n) => Array.from({ length: n }, () =>
      `${Math.floor(Math.random() * 2000)}px ${Math.floor(Math.random() * 4000)}px #fff`).join(',');
    $('#stars-small').style.boxShadow = field(700);
    $('#stars-medium').style.boxShadow = field(200);
    $('#stars-big').style.boxShadow = field(100);
  }

  // ===================================================================== 7.
  function openDayDialog(week) {
    state.selectedWeek = week;
    $('#day-title').textContent = `WEEK ${week}`;
    const buttons = [1, 2, 3].map((day) => {
      const st = stageFor(week, day);
      const done = st && isCompleted(st.id);
      return el('button', {
        type: 'button',
        class: `border-btn alien-font day-btn ${done ? 'completed' : 'available'}`,
        onclick: () => {
          $('#dlg-day').close();
          if (st) openSummary(st.id);
        },
      }, [
        el('span', {}, [`DAY ${day}`, el('span', { class: 'day-sub', text: st ? `${st.summary} · ${Math.round(st.totalSeconds / 60)} MIN` : '' })]),
        icon(done ? 'check' : 'bolt'),
      ]);
    });
    $('#day-buttons').replaceChildren(...buttons);
    $('#dlg-day').showModal();
  }

  async function openSummary(stageId) {
    let stage;
    try {
      stage = await loadStageDetail(stageId);
    } catch {
      toast('COULD NOT LOAD THIS STAGE. CHECK YOUR CONNECTION.', 'negative');
      return;
    }
    state.selectedStageId = stageId;
    const sum = (type) => stage.intervals.filter((i) => i.type === type).reduce((a, i) => a + i.duration, 0);
    const runCycles = stage.intervals.filter((i) => i.type === 'run').length;
    const repeat = isCompleted(stageId);

    $('#sum-title').textContent = `WEEK ${stage.week} · DAY ${stage.day}`;
    $('#sum-total').textContent = `${Math.round(stage.totalSeconds / 60)} MIN`;
    $('#sum-cycles').textContent = `${runCycles}x`;
    $('#sum-run').textContent = minutes(sum('run'));
    $('#sum-walk').textContent = minutes(sum('walk'));
    $('#sum-warm').textContent = minutes(sum('warmup'));
    $('#sum-cool').textContent = minutes(sum('cooldown'));

    $('#sum-strip').replaceChildren(...stage.intervals.map((iv) => {
      const seg = el('span', { class: `seg-${iv.type}`, title: `${PHASE[iv.type].label} ${shortDuration(iv.duration)}` });
      seg.style.flexGrow = String(iv.duration);
      return seg;
    }));

    const reward = $('#sum-reward');
    reward.classList.toggle('repeat', repeat);
    reward.textContent = repeat
      ? `REPEAT RUN — YOU'LL EARN 50% XP (${Math.floor(stage.xp / 2)} XP)`
      : `REWARD: ${stage.xp} XP`;

    $('#dlg-summary').showModal();
  }

  // --- Onboarding -------------------------------------------------------
  let obStep = 1;
  function renderOnboarding() {
    $$('.onboarding-step').forEach((s) => { s.hidden = Number(s.dataset.step) !== obStep; });
    $$('.onboarding-dots span').forEach((d, i) => d.classList.toggle('active', i + 1 === obStep));
    $('#ob-back').hidden = obStep === 1;
    $('#ob-next').textContent = obStep === 3 ? 'START!' : 'NEXT';
  }
  function openOnboarding() {
    obStep = 1;
    renderOnboarding();
    $('#dlg-onboarding').showModal();
  }

  function wireEvents() {
    $$('.controller-port').forEach((p) => p.addEventListener('click', () => showView(p.dataset.view)));
    $('#help-btn').addEventListener('click', () => $('#dlg-help').showModal());
    $('#mission-card').addEventListener('click', () => {
      const next = state.progress?.nextStage;
      if (next) openSummary(next.id);
    });

    $$('[data-close]').forEach((b) => b.addEventListener('click', () => b.closest('dialog').close()));
    $$('[data-icon]').forEach((n) => n.replaceChildren(icon(n.dataset.icon)));

    $('#sum-start').addEventListener('click', () => {
      $('#dlg-summary').close();
      unlockAudio();
      beginWorkout(state.selectedStageId);
    });

    $('#btn-play').addEventListener('click', playPause);
    $('#btn-stop').replaceChildren(icon('stop'));
    $('#btn-stop').addEventListener('click', askQuit);
    $('#skip-warmup').addEventListener('click', skipWarmup);
    $('#quit-no').addEventListener('click', cancelQuit);
    $('#quit-yes').addEventListener('click', confirmQuit);
    $('#dlg-quit').addEventListener('cancel', (e) => { e.preventDefault(); cancelQuit(); });
    $('#c-continue').addEventListener('click', () => showView('home'));
    $('#c-photo').addEventListener('click', addPhotoToLastRun);
    $('#c-share').addEventListener('click', () => state.lastRun && shareRun(state.lastRun));
    $('#photo-input').addEventListener('change', onPhotoPicked);

    $('#ob-back').addEventListener('click', () => { obStep = Math.max(1, obStep - 1); renderOnboarding(); });
    $('#ob-next').addEventListener('click', () => {
      if (obStep < 3) { obStep++; renderOnboarding(); return; }
      local.set(KEYS.onboarded, true);
      $('#dlg-onboarding').close();
    });
    $('#dlg-onboarding').addEventListener('cancel', () => local.set(KEYS.onboarded, true));
    $('#replay-tutorial').addEventListener('click', openOnboarding);

    $('#name-form').addEventListener('submit', async (e) => {
      e.preventDefault();
      if (await patchProfile({ name: $('#name-input').value })) toast('NAME SAVED!', 'positive');
    });
    $('#opt-sound').addEventListener('change', (e) => patchProfile({ soundEnabled: e.target.checked }));
    $('#opt-vibration').addEventListener('change', (e) => patchProfile({ vibrationEnabled: e.target.checked }));

    // Keyboard: space = start/pause during a workout.
    document.addEventListener('keydown', (e) => {
      if (state.view === 'workout' && e.code === 'Space' && !document.querySelector('dialog[open]')) {
        e.preventDefault();
        playPause();
      }
    });

    // Coming back to the tab: redraw immediately and re-acquire the wake lock.
    document.addEventListener('visibilitychange', () => {
      if (document.visibilityState === 'visible' && workout) {
        tick();
        if (workout?.runningSince) requestWakeLock();
      }
    });
    window.addEventListener('online', flushPending);
  }

  /**
   * Warms the service worker cache with every session's intervals, so any
   * workout can be started without signal. Skips sessions already cached;
   * after the first visit this costs no requests at all.
   */
  async function prefetchStages() {
    if (!('caches' in window) || !navigator.serviceWorker?.controller || state.stages.length === 0) return;
    for (const st of state.stages) {
      const url = `/api/stages/${st.id}`;
      try {
        if (!(await caches.match(url))) await fetch(url, { credentials: 'same-origin' });
      } catch { return; } // offline: try again next load
    }
  }

  async function boot() {
    renderStars();
    wireEvents();

    // Offline support (see sw.js). Service workers need HTTPS or localhost.
    if ('serviceWorker' in navigator) {
      navigator.serviceWorker.register('/sw.js').catch(() => { /* app still works online */ });
    }

    try {
      const [stages] = await Promise.all([api('GET', '/api/stages'), loadProgress()]);
      state.stages = stages;
    } catch (err) {
      $('#mission').textContent = err instanceof ApiError && err.status === 401 ? 'LOGIN REQUIRED' : 'OFFLINE';
      toast('CANNOT REACH THE SERVER. RETRYING WHEN ONLINE…', 'negative', 6000);
    }

    if (!resumeSavedWorkout()) showView('home');
    flushPending();
    navigator.serviceWorker?.ready.then(() => setTimeout(prefetchStages, 2000));

    if (!local.get(KEYS.onboarded, false) && state.view === 'home') openOnboarding();
  }

  document.addEventListener('DOMContentLoaded', boot);
})();
