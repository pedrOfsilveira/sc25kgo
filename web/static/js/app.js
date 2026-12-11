/*
 * SC25K front-end — vanilla JS, no build step.
 *
 * Sections:
 *   1. Helpers (DOM, i18n, formatting, storage, icons)
 *   2. API client
 *   3. App state + data loading
 *   4. Views: home, history, profile (+ trophies)
 *   5. Workout engine (timestamp based timer)
 *   6. Finishing a run: save, photo, share card, offline queue
 *   7. Feedback: sound, vibration, wake lock, confetti, toast
 *   8. Dialogs and boot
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
  const SVG_NS = 'http://www.w3.org/2000/svg';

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
    workout: 'sc25k.workout',   // active workout (survives reloads), per player
    pending: 'sc25k.pending',   // runs that failed to reach the server, per player
    onboarded: 'sc25k.onboarded',
    lang: 'sc25k.lang',
  };

  // Several players may share one phone, so workout state and the offline
  // queue are stored per player id.
  const userKey = (base) => `${base}.${state.user?.id ?? 0}`;

  // --- i18n (strings live in i18n.js) -------------------------------------
  const STRINGS = window.SC25K_I18N;
  let lang = detectLang();

  function detectLang() {
    const saved = local.get(KEYS.lang);
    if (saved && STRINGS[saved]) return saved;
    return (navigator.language || 'en').toLowerCase().startsWith('pt') ? 'pt' : 'en';
  }

  // The pixel fonts have no accented glyphs: "ação" → "acao".
  const stripAccents = (s) => s.normalize('NFD').replace(/[̀-ͯ]/g, '');

  /** Translates key, filling {placeholders} from vars. */
  function t(key, vars = {}) {
    const raw = STRINGS[lang]?.[key] ?? STRINGS.en[key] ?? key;
    return stripAccents(raw.replace(/\{(\w+)\}/g, (_, k) => String(vars[k] ?? '')));
  }

  const locale = () => (lang === 'pt' ? 'pt-BR' : 'en');
  const weekDay = (w, d) => t('weekDay', { w, d });

  /** Server session summaries are English; translate the few words used. */
  function summaryText(s) {
    if (lang !== 'pt') return s;
    return s.replace('Victory run:', 'Corrida da vitoria:')
      .replace(/\bRun\b/g, 'Corra').replace(/\brun\b/g, 'corra')
      .replace(/\bwalk\b/g, 'caminhe').replace(/non-stop/g, 'sem parar');
  }

  function applyI18n() {
    document.documentElement.lang = locale();
    $$('[data-i18n]').forEach((n) => { n.textContent = t(n.dataset.i18n); });
    $$('[data-i18n-aria]').forEach((n) => n.setAttribute('aria-label', t(n.dataset.i18nAria)));
    $$('[data-i18n-placeholder]').forEach((n) => n.setAttribute('placeholder', t(n.dataset.i18nPlaceholder)));
    if (state.view === 'auth') renderAuth();
    $('#lang-btn').textContent = t('languageName');
    $('#c-share').replaceChildren(icon('share'), ` ${t('share')}`);
  }

  function formatDate(d) {
    return d.toLocaleDateString(locale(), { day: '2-digit', month: 'short', year: 'numeric' }).toUpperCase();
  }

  // --- Icons (Material paths, 24×24 viewBox) ------------------------------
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

  function svgEl(tag, attrs) {
    const n = document.createElementNS(SVG_NS, tag);
    for (const [k, v] of Object.entries(attrs)) n.setAttribute(k, v);
    return n;
  }

  function icon(name) {
    const svg = svgEl('svg', { viewBox: '0 0 24 24', class: 'icon', 'aria-hidden': 'true' });
    svg.append(svgEl('path', { d: ICONS[name] }));
    return svg;
  }

  // Ribbon colour pairs for the trophy medals, one per badge (in API order).
  const RIBBONS = [
    ['#bb192b', '#1454b4'], ['#14875a', '#d3ad31'], ['#f44336', '#ff9800'], ['#7b1fa2', '#00bcd4'],
    ['#1454b4', '#c9cace'], ['#d3ad31', '#bb192b'], ['#00bcd4', '#14875a'], ['#ff9800', '#7b1fa2'],
    ['#ffd54f', '#1454b4'], ['#4caf50', '#bb192b'], ['#bb192b', '#ffd54f'],
  ];

  /** A small medal: two ribbon tails, a gold disc and a star. */
  function medal(index) {
    const [a, b] = RIBBONS[index % RIBBONS.length];
    const svg = svgEl('svg', { viewBox: '0 0 24 24', class: 'medal', 'aria-hidden': 'true' });
    svg.append(
      svgEl('polygon', { points: '5,0 11,0 13,9 8,9', fill: a }),
      svgEl('polygon', { points: '19,0 13,0 11,9 16,9', fill: b }),
      svgEl('circle', { cx: 12, cy: 15.5, r: 7.5, fill: '#ffc107', stroke: '#977a1f', 'stroke-width': 1.5 }),
    );
    const pts = [];
    for (let i = 0; i < 10; i++) {
      const r = i % 2 ? 1.8 : 4.2;
      const ang = -Math.PI / 2 + (i * Math.PI) / 5;
      pts.push(`${(12 + r * Math.cos(ang)).toFixed(2)},${(15.5 + r * Math.sin(ang)).toFixed(2)}`);
    }
    svg.append(svgEl('polygon', { points: pts.join(' '), fill: '#fff8e1' }));
    return svg;
  }

  // --- Formatting ---------------------------------------------------------
  /** 75 → "01:15" */
  function clock(totalSeconds) {
    const s = Math.max(0, Math.ceil(totalSeconds));
    const m = Math.floor(s / 60);
    return `${String(m).padStart(2, '0')}:${String(s % 60).padStart(2, '0')}`;
  }

  /** 90 → "1.5M", 45 → "45S" */
  function shortDuration(seconds) {
    if (seconds < 60) return `${seconds}S`;
    return `${Math.round((seconds / 60) * 10) / 10}M`;
  }

  /** 4500 → "1H 15M" */
  function longDuration(seconds) {
    const h = Math.floor(seconds / 3600);
    const m = Math.round((seconds % 3600) / 60);
    return h > 0 ? `${h}H ${m}M` : `${m}M`;
  }

  const minutes = (seconds) => t('min', { n: Math.round((seconds / 60) * 10) / 10 });

  const PHASE = {
    warmup: { title: 'phaseWarmup', label: 'labelWarmup', gif: '/img/warmup.gif', size: 60 },
    run: { title: 'phaseRun', label: 'labelRun', gif: '/img/run.gif', size: 140 },
    walk: { title: 'phaseWalk', label: 'labelWalk', gif: '/img/eskeleto.gif', size: 60 },
    cooldown: { title: 'phaseCooldown', label: 'labelCooldown', gif: '/img/cooldown.gif', size: 60 },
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
    if (res.status === 401 && !path.startsWith('/api/auth/')) {
      // Session expired or was revoked (password reset, logout elsewhere).
      onSessionLost();
    }
    if (!res.ok) throw new ApiError(res.status, data.error || res.statusText);
    return data;
  }

  // ===================================================================== 3.
  const state = {
    user: null,                 // logged-in player (Profile)
    authMode: 'login',          // 'setup' | 'login' on the auth screen
    stages: [],                 // StageSummary[] ordered by week/day
    stageDetails: new Map(),    // id → Stage (with intervals)
    progress: null,             // /api/progress payload
    completed: new Set(),       // completed stage ids
    view: 'home',
    selectedStageId: null,
    lastRun: null,              // the run just finished (complete screen)
  };

  const stageFor = (week, day) => state.stages.find((s) => s.week === week && s.day === day);
  const isCompleted = (id) => state.completed.has(id);
  const weekDone = (week) => [1, 2, 3].every((d) => isCompleted((week - 1) * 3 + d));
  const weekUnlocked = (week) => week === 1 || weekDone(week - 1);
  const profile = () => state.progress?.profile ?? state.user
    ?? { name: 'RUNNER', xp: 0, soundEnabled: true, vibrationEnabled: true };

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
    for (const v of ['auth', 'home', 'history', 'shop', 'ranking', 'profile', 'workout', 'complete']) {
      $(`#view-${v}`).hidden = v !== name;
    }
    $('#console').hidden = ['auth', 'workout', 'complete'].includes(name);
    $('#help-btn').hidden = name !== 'home';
    $$('.controller-port').forEach((p) => p.classList.toggle('plugged-in', p.dataset.view === name));
    window.scrollTo(0, 0);

    if (name === 'auth') renderAuth();
    if (name === 'home') renderHome();
    if (name === 'history') renderHistory();
    if (name === 'ranking') renderRanking();
    if (name === 'shop') renderShop();
    if (name === 'profile') renderProfile();
  }

  // --- Auth: first-run setup and login -------------------------------------
  function showAuth(mode) {
    state.authMode = mode;
    $('#auth-error').hidden = true;
    $('#auth-password').value = '';
    $('#auth-confirm').value = '';
    showView('auth');
    $('#auth-name').focus();
  }

  function renderAuth() {
    const setup = state.authMode === 'setup';
    $('#auth-title').textContent = t(setup ? 'authSetupTitle' : 'authLoginTitle');
    $('#auth-hint').textContent = t(setup ? 'authSetupHint' : 'authLoginHint');
    $('#auth-confirm-row').hidden = !setup;
    $('#auth-confirm').required = setup;
    $('#auth-code-row').hidden = !setup;
    $('#auth-code').required = setup;
    $('#auth-password').autocomplete = setup ? 'new-password' : 'current-password';
    $('#auth-submit').textContent = t(setup ? 'create' : 'loginBtn');
  }

  async function submitAuth(e) {
    e.preventDefault();
    const setup = state.authMode === 'setup';
    const name = $('#auth-name').value;
    const password = $('#auth-password').value;
    const err = $('#auth-error');
    err.hidden = true;
    if (setup && password !== $('#auth-confirm').value) {
      err.textContent = t('passwordsDiffer');
      err.hidden = false;
      return;
    }
    try {
      const user = setup
        ? await api('POST', '/api/auth/setup', { name, password, setupCode: $('#auth-code').value })
        : await api('POST', '/api/auth/login', { name, password });
      toast(t('welcomeBack', { name: user.name }), 'positive');
      await startApp(user);
    } catch (ex) {
      let msg = t('cannotReach');
      if (ex instanceof ApiError) {
        if (ex.status === 401) msg = t('loginFailed');
        else if (ex.status === 429) msg = t('tooManyLogins');
        else if (ex.status === 403 && setup) msg = t('setupCodeWrong');
        else msg = ex.message.toUpperCase();
      }
      err.textContent = stripAccents(msg);
      err.hidden = false;
    }
  }

  let sessionLost = false;
  function onSessionLost() {
    if (sessionLost || state.view === 'auth') return;
    sessionLost = true;
    endWorkoutSession(false);
    state.user = null;
    state.progress = null;
    toast(t('sessionExpired'), 'warning');
    showAuth('login');
  }

  /** Forgets cached API answers so the next player never sees the last one's data. */
  async function clearApiCache() {
    if (!('caches' in window)) return;
    for (const name of await caches.keys()) {
      const cache = await caches.open(name);
      for (const req of await cache.keys()) {
        if (new URL(req.url).pathname.startsWith('/api/')) await cache.delete(req);
      }
    }
  }

  async function logout() {
    try { await api('POST', '/api/auth/logout'); } catch { /* offline: still forget locally */ }
    endWorkoutSession(false);
    await clearApiCache();
    state.user = null;
    state.progress = null;
    state.completed = new Set();
    state.stageDetails.clear();
    showAuth('login');
  }

  // --- Home -------------------------------------------------------------
  let cartObserver = null;

  function renderHome() {
    const p = state.progress;
    $('#xp-total').textContent = `${profile().xp} XP`;
    if (!p) return;
    $('#mission').textContent = p.nextStage ? weekDay(p.nextStage.week, p.nextStage.day) : t('allCleared');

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
      'aria-label': unlocked ? t('week', { n: week }) : t('weekLocked', { n: week }),
      'aria-disabled': unlocked ? null : 'true',
      onclick: () => {
        if (unlocked) openDayDialog(week);
        else toast(t('unlockHint', { n: week - 1 }), 'warning');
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
      el('div', { class: 'cart-caption alien-font' }, [t('week', { n: week }), pips]),
    ]);
  }

  // --- History ----------------------------------------------------------
  async function renderHistory() {
    const list = $('#history-list');
    list.replaceChildren(el('div', { class: 'empty-state alien-font', text: t('loading') }));
    let runs;
    try {
      runs = await api('GET', '/api/runs?limit=100');
    } catch {
      list.replaceChildren(el('div', { class: 'empty-state alien-font', text: t('historyLoadFail') }));
      return;
    }

    const items = [];
    for (const p of local.get(userKey(KEYS.pending), [])) {
      const st = state.stages.find((s) => s.id === p.stageId);
      items.push(historyItem({
        title: st ? weekDay(st.week, st.day) : `#${p.stageId}`,
        when: new Date(p.at),
        badge: [t('waitingSync'), 'text-warning'],
        meta: longDuration(p.elapsedSeconds),
        xp: '…',
      }));
    }
    for (const r of runs) {
      const badge = r.status === 'completed'
        ? [r.isRepeat ? t('badgeRepeat') : t('badgeClear'), 'text-positive']
        : [t('badgeQuit', { p: Math.round(r.progress * 100) }), 'text-negative'];
      items.push(historyItem({
        title: weekDay(r.stage.week, r.stage.day),
        when: new Date(r.createdAt),
        badge,
        meta: longDuration(r.elapsedSeconds),
        xp: `+${r.xpEarned} XP`,
        run: r,
      }));
    }

    if (items.length === 0) {
      items.push(el('div', { class: 'empty-state alien-font' }, [t('historyEmpty'), el('br'), t('historyEmpty2')]));
    }
    list.replaceChildren(...items);
  }

  function historyItem({ title, when, badge, meta, xp, run = null }) {
    const time = when.toLocaleTimeString(locale(), { hour: '2-digit', minute: '2-digit' });

    const thumb = run?.photoUrl
      ? el('button', { type: 'button', class: 'h-thumb', 'aria-label': t('viewPhoto'), onclick: () => openPhoto(run) },
        [el('img', { src: run.photoUrl, alt: '', loading: 'lazy' })])
      : null;

    let actions = null;
    if (run) {
      actions = el('div', { class: 'history-actions' }, [
        run.photoUrl ? null : el('button', {
          type: 'button',
          class: 'border-btn alien-font text-info',
          onclick: () => pickPhoto(run.id, () => renderHistory()),
        }, [icon('camera'), ` ${t('photo')}`]),
        run.status === 'completed' ? el('button', {
          type: 'button',
          class: 'border-btn alien-font text-info',
          onclick: () => shareRun(runCard(run)),
        }, [icon('share'), ` ${t('share')}`]) : null,
      ]);
    }

    return el('div', { class: `retro-panel history-item${thumb ? ' has-photo' : ''}` }, [
      thumb,
      el('span', { class: 'star-font h-title', text: title }),
      el('span', { class: `alien-font badge ${badge[1]}`, text: badge[0] }),
      el('span', { class: 'alien-font h-meta', text: `${formatDate(when)} ${time} · ${meta}` }),
      el('span', { class: 'star-font h-xp', text: xp }),
      actions,
    ]);
  }

  // --- Profile + trophies ----------------------------------------------
  function renderProfile() {
    if (!state.user) return; // logged out meanwhile
    const p = state.progress;
    const prof = profile();
    $('#name-input').value = prof.name;
    $('#stat-xp').textContent = prof.xp;
    $('#stat-cleared').textContent = p ? `${p.completedCount}/${p.totalCount}` : '–';
    $('#stat-runs').textContent = p ? p.totalRuns : '–';
    $('#stat-time').textContent = p ? longDuration(p.totalRunSeconds) : '–';
    $('#opt-sound').checked = prof.soundEnabled;
    $('#opt-vibration').checked = prof.vibrationEnabled;
    renderTrophies();
    $('#players-panel').hidden = !state.user.isAdmin;
    if (state.user.isAdmin) renderPlayers();
  }

  // --- Ranking ----------------------------------------------------------
  async function renderRanking() {
    const list = $('#ranking-list');
    let rows;
    try {
      rows = await api('GET', '/api/ranking');
    } catch {
      list.replaceChildren(el('div', { class: 'empty-state alien-font', text: t('cannotReach') }));
      return;
    }
    list.replaceChildren(...rows.map((r, i) => el('div', {
      class: `retro-panel rank-row${r.id === state.user?.id ? ' me' : ''}`,
    }, [
      el('span', { class: `star-font rank-pos ${['gold', 'silver', 'bronze'][i] || ''}`, text: i + 1 }),
      el('span', { class: 'star-font rank-name', text: stripAccents(r.name) }),
      el('span', { class: 'star-font rank-xp', text: `${r.xp} XP` }),
      el('span', { class: 'alien-font rank-meta', text: t('rankMeta', { cleared: r.cleared, runs: r.runs }) }),
    ])));
  }

  // --- Players (admin) ----------------------------------------------------
  /** Retro confirm/prompt. Resolves to null (cancelled), true, or the typed text. */
  function ask(title, message, withInput = false) {
    const dlg = $('#dlg-ask');
    const input = $('#ask-input');
    $('#ask-title').textContent = title;
    $('#ask-message').textContent = message;
    input.value = '';
    input.hidden = !withInput;
    input.required = withInput;
    input.disabled = !withInput;
    return new Promise((resolve) => {
      // Settle on submit/cancel, not on "close": close is queued and may
      // arrive after the dialog was reopened for another question.
      dlg.querySelector('form').onsubmit = () => {
        resolve(withInput ? input.value : true);
        input.value = '';
      };
      dlg.oncancel = () => resolve(null); // Esc
      $('#ask-cancel').onclick = () => { dlg.close(); resolve(null); };
      dlg.showModal();
    });
  }

  const errorText = (err) => (err instanceof ApiError ? err.message.toUpperCase() : t('cannotReach'));

  // --- Shop ---------------------------------------------------------------
  let shopTab = 'buy';

  function setShopTab(tab) {
    shopTab = tab;
    $$('.shop-tab').forEach((b) => b.classList.toggle('active', b.dataset.tab === tab));
    $('#shop-buy').hidden = tab !== 'buy';
    $('#shop-sell').hidden = tab !== 'sell';
  }

  async function renderShop() {
    setShopTab(shopTab);
    let shop;
    try {
      shop = await api('GET', '/api/shop');
    } catch {
      $('#shop-buy').replaceChildren(el('div', { class: 'empty-state alien-font', text: t('cannotReach') }));
      return;
    }
    const w = shop.wallet;
    $('#wallet-balance').textContent = `${w.balance} XP`;
    $('#wallet-detail').textContent = t('walletDetail', { earned: w.earned, spent: w.spent });

    // For me
    $('#shop-buy').replaceChildren(...(shop.forMe.length
      ? shop.forMe.map((o) => offerCard(o, 'buy', w.balance))
      : [el('div', { class: 'empty-state alien-font', text: t(shop.players.length ? 'shopEmptyForMe' : 'shopNoPlayers') })]));

    // Create
    const select = $('#offer-recipient');
    const keep = select.value;
    select.replaceChildren(
      el('option', { value: '', text: t('forPlayer'), disabled: true, selected: true }),
      ...shop.players.map((p) => el('option', { value: p.id, text: stripAccents(p.name) })),
    );
    if (shop.players.some((p) => String(p.id) === keep)) select.value = keep;
    $('#offer-form').hidden = shop.players.length === 0;
    $('#my-offers').replaceChildren(...(shop.mine.length
      ? shop.mine.map((o) => offerCard(o, 'mine'))
      : [el('div', { class: 'empty-state alien-font', text: t(shop.players.length ? 'shopEmptyMine' : 'shopNoPlayers') })]));
  }

  function offerCard(o, mode, balance = 0) {
    const bought = Boolean(o.purchasedAt);
    const who = mode === 'buy' ? t('offerFrom', { name: o.creator.name }) : t('offerFor', { name: o.recipient.name });
    const actions = [];
    if (mode === 'buy') {
      if (bought) {
        actions.push(el('span', { class: 'alien-font offer-status text-positive', text: t('paid') }));
        actions.push(el('button', { type: 'button', class: 'border-btn alien-font text-info', onclick: () => showTicket(o) }, [t('viewTicket')]));
      } else {
        actions.push(el('button', {
          type: 'button',
          class: 'border-btn alien-font text-accent',
          disabled: balance < o.price,
          title: balance < o.price ? t('notEnoughXp') : null,
          onclick: () => buyOffer(o),
        }, [t('buyNow')]));
      }
    } else {
      actions.push(el('span', {
        class: `alien-font offer-status ${bought ? 'text-positive' : 'text-warning'}`,
        text: bought ? t('paid') : t('waiting'),
      }));
      if (!bought) {
        actions.push(el('button', { type: 'button', class: 'border-btn alien-font text-negative', onclick: () => deleteOffer(o) }, [t('delete')]));
      }
    }
    return el('div', { class: `retro-panel offer-card${bought ? ' bought' : ''}` }, [
      el('span', { class: 'alien-font offer-who', text: stripAccents(who) }),
      el('span', { class: 'star-font offer-price', text: `${o.price} XP` }),
      el('span', { class: 'star-font offer-title', text: stripAccents(o.title) }),
      el('div', { class: 'offer-actions' }, actions),
    ]);
  }

  async function buyOffer(o) {
    const ok = await ask(t('confirmBuy', { title: o.title }), t('confirmBuyMsg', { price: o.price }));
    if (!ok) return;
    try {
      const res = await api('POST', `/api/shop/offers/${o.id}/buy`);
      beep();
      showTicket(res.offer);
      renderShop();
    } catch (err) {
      toast(errorText(err), 'negative');
      renderShop();
    }
  }

  async function deleteOffer(o) {
    if (!(await ask(t('deleteOffer', { title: o.title }), t('deleteOfferMsg')))) return;
    try {
      await api('DELETE', `/api/shop/offers/${o.id}`);
      toast(t('done'), 'positive');
    } catch (err) {
      toast(errorText(err), 'negative');
    }
    renderShop();
  }

  function showTicket(o) {
    $('#ticket-title').textContent = stripAccents(o.title);
    $('#ticket-from').textContent = stripAccents(t('offerFrom', { name: o.creator.name }));
    $('#ticket-price').textContent = `${o.price} XP`;
    $('#ticket-date').textContent = o.purchasedAt ? formatDate(new Date(o.purchasedAt)) : '';
    $('#ticket-hint').textContent = t('ticketHint', { name: o.creator.name });
    $('#dlg-ticket').showModal();
  }

  async function submitOffer(e) {
    e.preventDefault();
    const recipientId = Number($('#offer-recipient').value);
    const name = $('#offer-recipient').selectedOptions[0]?.textContent || '';
    try {
      await api('POST', '/api/shop/offers', {
        recipientId, title: $('#offer-title').value, price: Number($('#offer-price').value),
      });
      $('#offer-title').value = '';
      $('#offer-price').value = '';
      toast(t('offerListed', { name }), 'positive');
      renderShop();
    } catch (err) {
      toast(errorText(err), 'negative');
    }
  }

  async function renderPlayers() {
    let users;
    try { users = await api('GET', '/api/users'); } catch { return; }
    const button = (key, color, action) => el('button', {
      type: 'button',
      class: `border-btn alien-font ${color}`,
      onclick: async () => {
        try {
          if (await action()) { toast(t('done'), 'positive'); renderPlayers(); }
        } catch (err) { toast(errorText(err), 'negative'); }
      },
    }, [t(key)]);
    $('#players-list').replaceChildren(...users.map((u) => {
      const me = u.id === state.user?.id;
      return el('div', { class: 'player-row' }, [
        el('span', { class: 'alien-font p-name' }, [
          stripAccents(u.name),
          u.isAdmin ? el('span', { class: 'tag text-accent', text: t('adminLabel') }) : null,
          me ? el('span', { class: 'tag text-info', text: t('you') }) : null,
        ]),
        me ? null : button('resetPw', 'text-info', async () => {
          const pw = await ask(t('resetPlayer', { name: u.name }), t('resetPlayerMsg'), true);
          if (pw == null) return false;
          await api('PUT', `/api/users/${u.id}/password`, { password: pw });
          return true;
        }),
        me ? null : button('delete', 'text-negative', async () => {
          if (!(await ask(t('deletePlayer', { name: u.name }), t('deletePlayerMsg')))) return false;
          await api('DELETE', `/api/users/${u.id}`);
          return true;
        }),
      ]);
    }));
  }

  async function renderTrophies() {
    let badges;
    try {
      badges = await api('GET', '/api/badges');
    } catch {
      return; // keep whatever is shown
    }
    $('#trophy-count').textContent = `${badges.filter((b) => b.unlocked).length}/${badges.length}`;
    $('#trophies').replaceChildren(...badges.map((b, i) => {
      const bar = el('div', { class: 'trophy-bar' }, [el('span')]);
      bar.firstChild.style.width = `${Math.round((b.progress / b.goal) * 100)}%`;
      const when = b.unlockedAt ? formatDate(new Date(b.unlockedAt)) : `${b.progress}/${b.goal}`;
      return el('div', {
        class: `trophy ${b.unlocked ? 'unlocked' : 'locked'}`,
        title: `${t(`badge.${b.id}.desc`)} · ${when}`,
      }, [
        medal(i),
        el('span', { class: 'alien-font trophy-name', text: t(`badge.${b.id}`) }),
        el('span', { class: 'alien-font trophy-desc', text: b.unlocked ? when : t(`badge.${b.id}.desc`) }),
        bar,
      ]);
    }));
  }

  /** Index of a badge id in the catalogue (for its medal colours). */
  const BADGE_ORDER = ['first-run', 'week-1', 'on-fire', 'comeback', 'regular', 'twenty-minutes',
    'halfway', 'photographer', 'xp-1000', 'ten-hours', 'five-k'];

  function announceBadges(ids, container = null) {
    if (!ids?.length) return;
    if (container) {
      container.replaceChildren(...ids.map((id) => el('div', { class: 'new-badge alien-font' }, [
        medal(Math.max(0, BADGE_ORDER.indexOf(id))),
        `${t('badgeUnlocked')} ${t(`badge.${id}`)}`,
      ])));
      container.hidden = false;
    } else {
      toast(`${t('badgeUnlocked')} ${ids.map((id) => t(`badge.${id}`)).join(' · ')}`, 'positive', 5000);
    }
  }

  async function patchProfile(patch) {
    try {
      const updated = await api('PATCH', '/api/profile', patch);
      if (state.progress) state.progress.profile = updated;
      renderProfile();
      return true;
    } catch (err) {
      toast(err instanceof ApiError ? err.message.toUpperCase() : t('offlineNotSaved'), 'negative');
      renderProfile();
      return false;
    }
  }

  function toggleLanguage() {
    lang = lang === 'pt' ? 'en' : 'pt';
    local.set(KEYS.lang, lang);
    applyI18n();
    showView(state.view);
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
    if (workout) local.set(userKey(KEYS.workout), workout);
    else local.del(userKey(KEYS.workout));
  }

  async function beginWorkout(stageId) {
    let stage;
    try {
      stage = await loadStageDetail(stageId);
    } catch {
      toast(t('stageLoadFail'), 'negative');
      return;
    }
    workout = { stage, activeMs: 0, runningSince: null, skippedSeconds: 0, lastIndex: 0 };
    saveWorkout();
    showView('workout');
    renderWorkout();
  }

  function resumeSavedWorkout() {
    const saved = local.get(userKey(KEYS.workout));
    if (!saved?.stage?.intervals?.length) return false;
    workout = saved;
    showView('workout');
    if (snapshot(workout).done) {
      finishWorkout();
    } else {
      renderWorkout();
      if (workout.runningSince) startTicking();
      toast(workout.runningSince ? t('restoredRunning') : t('restoredPaused'), 'info');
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
    toast(t('warmupSkipped'), 'info');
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

    $('#w-title').textContent = weekDay(stage.week, stage.day);
    $('#w-step').textContent = `${snap.index + 1}/${stage.intervals.length}`;

    const phaseEl = $('#w-phase');
    phaseEl.textContent = t(phase.title);
    phaseEl.className = `street-font phase snes-blink phase-${snap.interval.type}`;

    const gif = $('#w-gif');
    if (gif.getAttribute('src') !== phase.gif) {
      gif.src = phase.gif;
      gif.width = phase.size;
      gif.removeAttribute('height');
    }

    $('#w-timer').textContent = clock(snap.remainingInInterval);
    $('#w-next').textContent = snap.next
      ? t('next', { what: `${t(PHASE[snap.next.type].label)} ${shortDuration(snap.next.duration)}` })
      : t('lastStretch');
    $('#w-left').textContent = t('totalLeft', { t: clock(snap.remainingTotal) });
    $('#w-paused').hidden = running;

    const pct = Math.round(snap.progress * 100);
    $('#bar-fill').style.width = `${pct}%`;
    $('.retro-bar').setAttribute('aria-valuenow', String(pct));

    const play = $('#btn-play');
    play.replaceChildren(icon(running ? 'pause' : 'play'));
    play.setAttribute('aria-label', running ? t('pause') : t('start'));

    $('#skip-warmup').hidden = !(snap.index === 0 && snap.interval.type === 'warmup');
    document.title = running ? `${clock(snap.remainingInInterval)} ${t(phase.label)} · SC25K` : 'SC25K';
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
      toast(t('disregarded'), 'warning');
      showView('home');
      return;
    }
    const result = await submitRun({
      stageId: w.stage.id,
      ...runIdentity(),
      status: 'canceled',
      completedSeconds: moved,
      elapsedSeconds: moved,
    });
    showView('home');
    if (result) {
      toast(t('gameOver', { xp: result.run.xpEarned }), 'warning');
      if (result.newBadges?.length) setTimeout(() => announceBadges(result.newBadges), 3600);
    }
  }

  /** Stop timers and forget the local workout (the run is submitted separately). */
  function endWorkoutSession(forget = true) {
    stopTicking();
    releaseWakeLock();
    workout = null;
    if (forget) saveWorkout(); // false: keep it for the next login
    document.title = 'SC25K';
  }

  // ===================================================================== 6.
  async function finishWorkout() {
    if (!workout) return;
    const w = workout;
    const now = Date.now();
    // The timer may have run past the end while the app was in the
    // background; count only up to the plan length, and date the run when it
    // really ended.
    const overshoot = Math.max(0, planPosition(w, now) - w.stage.totalSeconds);
    const elapsed = Math.floor(activeSeconds(w, now) - overshoot);
    const finishedAt = new Date(now - overshoot * 1000);
    endWorkoutSession();

    showView('complete');
    $('#c-stage').textContent = `${weekDay(w.stage.week, w.stage.day)} · ${longDuration(elapsed)}`;
    $('#c-xp').textContent = '+0 XP';
    $('#c-note').textContent = t('saving');
    $('#c-star').replaceChildren(icon('stars'));
    $('#c-badges').hidden = true;
    $('#c-photo').hidden = true;
    $('#c-photo').replaceChildren(icon('camera'), ` ${t('addPhoto')}`);
    $('#c-photo-preview').hidden = true;
    state.lastRun = { week: w.stage.week, day: w.stage.day, xp: null, elapsed, isRepeat: false, photoUrl: null, when: new Date() };
    victorySound();
    vibrate([200, 100, 200, 100, 400]);
    fireConfetti(3500);

    const result = await submitRun({
      stageId: w.stage.id,
      ...runIdentity(finishedAt),
      status: 'completed',
      completedSeconds: w.stage.totalSeconds,
      elapsedSeconds: elapsed,
    }, { quiet: true });

    if (result) {
      Object.assign(state.lastRun, { runId: result.run.id, xp: result.run.xpEarned, isRepeat: result.run.isRepeat });
      $('#c-photo').hidden = false;
      animateNumber($('#c-xp'), result.run.xpEarned, (n) => `+${n} XP`);
      $('#c-note').textContent = result.run.isRepeat ? t('repeatNote') : nextStageNote();
      announceBadges(result.newBadges, $('#c-badges'));
    } else {
      $('#c-xp').textContent = '+? XP';
      $('#c-note').textContent = t('offlineNote');
    }
  }

  function nextStageNote() {
    const next = state.progress?.nextStage;
    return next ? t('nextNote', { w: next.week, d: next.day }) : t('programDone');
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

    toast(t('uploading'), 'info', 60000);
    try {
      const blob = await resizeImage(file, 1280, 0.82);
      const res = await api('PUT', `/api/runs/${target.runId}/photo`, blob);
      toast(t('photoSaved'), 'positive');
      target.done?.(res.photoUrl);
      if (res.newBadges?.length) setTimeout(() => announceBadges(res.newBadges), 1500);
    } catch (err) {
      toast(err instanceof ApiError ? t('photoRejected', { msg: err.message.toUpperCase() }) : t('uploadFailed'), 'negative');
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
    const scale = Math.min(1, maxSide / Math.max(source.width, source.height));
    const canvas = document.createElement('canvas');
    canvas.width = Math.round(source.width * scale);
    canvas.height = Math.round(source.height * scale);
    canvas.getContext('2d').drawImage(source, 0, 0, canvas.width, canvas.height);
    source.close?.();
    return new Promise((resolve, reject) =>
      canvas.toBlob((b) => (b ? resolve(b) : reject(new Error('encode failed'))), 'image/jpeg', quality));
  }

  function addPhotoToLastRun() {
    const last = state.lastRun;
    if (!last?.runId) return;
    pickPhoto(last.runId, (photoUrl) => {
      last.photoUrl = photoUrl;
      const img = $('#c-photo-preview');
      img.src = photoUrl;
      img.hidden = false;
      $('#c-photo').replaceChildren(icon('camera'), ` ${t('changePhoto')}`);
    });
  }

  function openPhoto(run) {
    $('#photo-title').textContent = weekDay(run.stage.week, run.stage.day);
    $('#photo-full').src = run.photoUrl;
    $('#photo-remove').onclick = async () => {
      try {
        await api('DELETE', `/api/runs/${run.id}/photo`);
        $('#dlg-photo').close();
        toast(t('photoRemoved'), 'info');
        renderHistory();
      } catch {
        toast(t('photoRemoveFail'), 'negative');
      }
    };
    $('#dlg-photo').showModal();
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

    text(t('missionComplete'), 900, 96, 'street', '#ffc107');
    text(card.xp == null ? '+? XP' : `+${card.xp} XP`, 1020, 80, 'star', '#ffd54f');

    ctx.shadowOffsetX = 3;
    ctx.shadowOffsetY = 3;
    text(`${weekDay(card.week, card.day)} · ${longDuration(card.elapsed)}`, 1120, 40, 'alien', '#fff');
    const tag = card.isRepeat ? ` · ${t('repeatTag')}` : '';
    text(stripAccents(`${profile().name} · ${formatDate(card.when)}${tag}`), 1200, 30, 'snes', '#a0a0a0');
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
      toast(t('imageFail'), 'negative');
      return;
    }
    const name = `sc25k-week${card.week}-day${card.day}.png`;
    const file = new File([blob], name, { type: 'image/png' });
    const data = { files: [file], title: 'SC25K', text: t('shareText', { w: card.week, d: card.day }) };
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
    toast(t('imageSaved'), 'positive');
  }

  // --- Saving runs (with offline queue) --------------------------------
  /**
   * POST a run. On network/server failure the run is queued in localStorage
   * and retried later (on load and when the browser comes back online).
   * Returns the API result or null.
   */
  /**
   * A random id and the finish time, fixed when the workout ends. Retries
   * (offline queue, lost answers) resend the same values, so the server can
   * tell a retry from a new run and dates stay right however late we sync.
   */
  function runIdentity(finishedAt = new Date()) {
    const id = crypto.randomUUID?.()
      ?? Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, "0")).join("");
    return { clientId: id, finishedAt: finishedAt.toISOString() };
  }

  async function submitRun(payload, { quiet = false } = {}) {
    const key = userKey(KEYS.pending); // fixed now: a 401 clears state.user
    try {
      const result = await api('POST', '/api/runs', payload);
      if (state.progress) state.progress.profile = result.profile;
      try { await loadProgress(); } catch { /* keep the old numbers */ }
      return result;
    } catch (err) {
      if (err instanceof ApiError && err.status < 500 && err.status !== 401) {
        toast(t('runRejected', { msg: err.message.toUpperCase() }), 'negative');
        return null;
      }
      const pending = local.get(key, []);
      pending.push({ ...payload, at: new Date().toISOString() });
      local.set(key, pending);
      if (!quiet) toast(t('offlineSaved'), 'warning');
      return null;
    }
  }

  let flushing = false;
  async function flushPending() {
    if (flushing || !state.user) return;
    const owner = state.user.id;
    const key = userKey(KEYS.pending);
    const pending = local.get(key, []);
    if (pending.length === 0) return;
    flushing = true;
    const left = [];
    const badges = [];
    let synced = 0;
    for (const p of pending) {
      const { at, ...payload } = p;
      payload.finishedAt ??= at; // queued before finishedAt existed
      if (state.user?.id !== owner) { left.push(p); continue; } // player changed
      try {
        const res = await api('POST', '/api/runs', payload);
        badges.push(...(res.newBadges || []));
        synced++;
      } catch (err) {
        // Keep it for later unless the server says it is invalid.
        if (!(err instanceof ApiError) || err.status >= 500 || err.status === 401) left.push(p);
      }
    }
    local.set(key, left);
    flushing = false;
    if (synced > 0 && state.user?.id === owner) {
      toast(t('synced', { n: synced }), 'positive');
      if (badges.length) setTimeout(() => announceBadges(badges), 3600);
      try { await loadProgress(); } catch { /* ignore */ }
      if (['home', 'history', 'profile'].includes(state.view)) showView(state.view);
    }
  }

  // ===================================================================== 7.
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
      tone(440, audioCtx.currentTime, 0.15, { gain: 0.1 });
    } catch { /* ignore */ }
  }

  function victorySound() {
    if (!profile().soundEnabled || !audioCtx) return;
    try {
      const now = audioCtx.currentTime;
      // Two arpeggiated 8-bit phrases + a bass note, as in the original.
      [[523.25, 0, 0.12], [659.25, 0.12, 0.12], [783.99, 0.24, 0.12], [1046.5, 0.36, 0.25],
        [587.33, 0.70, 0.10], [739.99, 0.80, 0.10], [880.0, 0.90, 0.10], [1174.7, 1.00, 0.35]]
        .forEach(([f, at, d]) => tone(f, now + at, d));
      tone(130.81, now + 0.36, 1.1, { type: 'triangle', gain: 0.06 });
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
    const box = $('#toast');
    box.textContent = message;
    box.className = `toast alien-font toast-${kind}`;
    box.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { box.hidden = true; }, ms);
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

  // ===================================================================== 8.
  function openDayDialog(week) {
    $('#day-title').textContent = t('week', { n: week });
    const buttons = [1, 2, 3].map((day) => {
      const st = stageFor(week, day);
      const done = st && isCompleted(st.id);
      const sub = st ? `${summaryText(st.summary)} · ${t('min', { n: Math.round(st.totalSeconds / 60) })}` : '';
      return el('button', {
        type: 'button',
        class: `border-btn alien-font day-btn ${done ? 'completed' : 'available'}`,
        onclick: () => {
          $('#dlg-day').close();
          if (st) openSummary(st.id);
        },
      }, [
        el('span', {}, [t('day', { n: day }), el('span', { class: 'day-sub', text: stripAccents(sub) })]),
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
      toast(t('stageLoadFail'), 'negative');
      return;
    }
    state.selectedStageId = stageId;
    const sum = (type) => stage.intervals.filter((i) => i.type === type).reduce((a, i) => a + i.duration, 0);
    const runCycles = stage.intervals.filter((i) => i.type === 'run').length;
    const repeat = isCompleted(stageId);

    $('#sum-title').textContent = weekDay(stage.week, stage.day);
    $('#sum-total').textContent = t('min', { n: Math.round(stage.totalSeconds / 60) });
    $('#sum-cycles').textContent = `${runCycles}x`;
    $('#sum-run').textContent = minutes(sum('run'));
    $('#sum-walk').textContent = minutes(sum('walk'));
    $('#sum-warm').textContent = minutes(sum('warmup'));
    $('#sum-cool').textContent = minutes(sum('cooldown'));

    $('#sum-strip').replaceChildren(...stage.intervals.map((iv) => {
      const seg = el('span', { class: `seg-${iv.type}`, title: `${t(PHASE[iv.type].label)} ${shortDuration(iv.duration)}` });
      seg.style.flexGrow = String(iv.duration);
      return seg;
    }));

    const reward = $('#sum-reward');
    reward.classList.toggle('repeat', repeat);
    reward.textContent = repeat ? t('repeatReward', { xp: Math.floor(stage.xp / 2) }) : t('reward', { xp: stage.xp });

    // C25K is built around a rest day between runs; a gentle nudge only.
    const last = state.progress?.lastCompletedAt ? new Date(state.progress.lastCompletedAt) : null;
    const restTip = $('#sum-rest');
    restTip.hidden = !(last && Date.now() - last.getTime() < 20 * 3600 * 1000);
    restTip.textContent = t('restTip');

    $('#dlg-summary').showModal();
  }

  // --- Onboarding -------------------------------------------------------
  let obStep = 1;
  function renderOnboarding() {
    $$('.onboarding-step').forEach((s) => { s.hidden = Number(s.dataset.step) !== obStep; });
    $$('.onboarding-dots span').forEach((d, i) => d.classList.toggle('active', i + 1 === obStep));
    $('#ob-back').hidden = obStep === 1;
    $('#ob-next').textContent = obStep === 3 ? t('startBang') : t('nextBtn');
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
    $('#auth-form').addEventListener('submit', submitAuth);
    $('#logout-btn').addEventListener('click', logout);
    $('#password-form').addEventListener('submit', async (e) => {
      e.preventDefault();
      try {
        await api('POST', '/api/auth/password', { current: $('#pw-current').value, new: $('#pw-new').value });
        e.target.reset();
        toast(t('passwordChanged'), 'positive');
      } catch (err) { toast(errorText(err), 'negative'); }
    });
    $('#new-player-form').addEventListener('submit', async (e) => {
      e.preventDefault();
      try {
        const u = await api('POST', '/api/users', {
          name: $('#np-name').value, password: $('#np-password').value, isAdmin: $('#np-admin').checked,
        });
        e.target.reset();
        toast(t('playerCreated', { name: u.name }), 'positive');
        renderPlayers();
      } catch (err) { toast(errorText(err), 'negative'); }
    });
    $$('.shop-tab').forEach((b) => b.addEventListener('click', () => setShopTab(b.dataset.tab)));
    $('#offer-form').addEventListener('submit', submitOffer);
    $('#lang-btn').addEventListener('click', toggleLanguage);

    $('#name-form').addEventListener('submit', async (e) => {
      e.preventDefault();
      if (await patchProfile({ name: $('#name-input').value })) toast(t('nameSaved'), 'positive');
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
    applyI18n();
    wireEvents();

    // Offline support (see sw.js). Service workers need HTTPS or localhost.
    if ('serviceWorker' in navigator) {
      navigator.serviceWorker.register('/sw.js').catch(() => { /* app still works online */ });
    }

    await connect();
  }

  /** Asks the server who we are and opens setup, login or the app. */
  async function connect() {
    let auth;
    try {
      auth = await api('GET', '/api/auth/state');
    } catch {
      showAuth('login');
      toast(t('cannotReach'), 'negative', 6000);
      return;
    }
    if (auth.needsSetup) showAuth('setup');
    else if (!auth.user) showAuth('login');
    else await startApp(auth.user, true);
  }

  /** Loads everything for a logged-in player. */
  async function startApp(user, resumed = false) {
    sessionLost = false;
    state.user = user;
    state.progress = null;
    state.completed = new Set();
    adoptOldKeys();
    // After a fresh login, refresh the copy the service worker keeps, so an
    // offline start still knows who is logged in.
    if (!resumed) api('GET', '/api/auth/state').catch(() => {});

    try {
      const [stages] = await Promise.all([api('GET', '/api/stages'), loadProgress()]);
      state.stages = stages;
    } catch {
      if (!state.user) return; // session lost: the login screen is showing
      toast(t('cannotReach'), 'negative', 6000);
    }

    if (!resumeSavedWorkout()) showView('home');
    flushPending();
    navigator.serviceWorker?.ready.then(() => setTimeout(prefetchStages, 2000));
    if (!local.get(KEYS.onboarded, false) && state.view === 'home') openOnboarding();
  }

  /** v0.1 stored the workout and queue without a player id: they are player 1's. */
  function adoptOldKeys() {
    if (state.user.id !== 1) return;
    for (const base of [KEYS.workout, KEYS.pending]) {
      const old = local.get(base);
      if (old == null) continue;
      if (local.get(userKey(base)) == null) local.set(userKey(base), old);
      local.del(base);
    }
  }
  document.addEventListener('DOMContentLoaded', boot);
})();
