// Admin dashboard behaviour. Phase 2b replaces this file.
import { initTheme, setTheme, getTheme } from '/assets/js/theme.js';
import { initI18n, t, setLang } from '/assets/js/i18n.js';

const SERIES_COUNT = 10;
const $ = id => document.getElementById(id);

const currentFilter = {
  user: 'all',
  date: getTodayIsoString(),
  range: 'day'
};

let lastDashboard = null;
let targetLockSessionId = null;
let targetPromptUsername = null;
let currentCaptureId = null;
let currentCaptureUrl = null;
let recentCaptures = [];
let watchModeActive = false;
let watchIntervalId = null;
let watchHeartbeatId = null;
let activeSessionUsernames = [];
let currentSchDays = [];
let currentSchExceptions = [];
let latestUpdateVersion = null;
let pendingUpdateDownloadUrl = null;

// ═══ HELPERS ═══

// Every request goes through here: 401 returns to the login page, other failures throw.
async function api(path, options) {
  const res = await fetch(path, options);
  if (res.status === 401) {
    location.href = '/admin';
    return new Promise(() => {}); // The page is navigating away.
  }
  const data = await res.json().catch(() => null);
  if (!res.ok) {
    const err = new Error(`${res.status} ${path}`);
    err.serverMessage = data && data.error;
    throw err;
  }
  return data;
}

function postJson(path, body) {
  return api(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body)
  });
}

// User names, window titles and request reasons come from the child's session.
function esc(value) {
  return String(value ?? '').replace(/[&<>"']/g, ch =>
    ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch]));
}

function isoDate(d) {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

function getTodayIsoString() {
  return isoDate(new Date());
}

function formatMinutes(mins) {
  if (mins <= 0) return t('admin.unit.min', { m: 0 });
  const h = Math.floor(mins / 60);
  const m = mins % 60;
  if (h > 0) return t('admin.unit.hour_min', { h, m });
  return t('admin.unit.min', { m });
}

function currentLang() {
  return document.documentElement.lang === 'en' ? 'en' : 'id';
}

// ═══ DASHBOARD ═══

async function loadDashboard() {
  try {
    const url = `/api/admin/dashboard?user=${encodeURIComponent(currentFilter.user)}&date=${encodeURIComponent(currentFilter.date)}&range=${encodeURIComponent(currentFilter.range)}`;
    lastDashboard = await api(url);
    $('loadError').hidden = true;
    renderDashboard();
    loadLatestCapture();
  } catch (e) {
    console.error('Error loading dashboard:', e);
    $('loadError').hidden = false;
  }
}

function renderDashboard() {
  const data = lastDashboard;
  if (!data) return;
  renderSessions(data.sessions);
  renderRequests(data.requests);
  renderUserPills(data.availableUsers, data.selectedUser);
  renderTimeline(data.hourlyTimeline, data.selectedDate, data.selectedRange);
  renderAppUsage(data.appUsage, data.totalMinutes);
  if (data.managedUsers) renderManagedUsers(data.managedUsers);
}

function actionButton(cls, action, data, label) {
  const attrs = Object.entries(data).map(([k, v]) => `data-${k}="${esc(v)}"`).join(' ');
  return `<button type="button" class="btn ${cls}" style="padding:0.25rem 0.5rem" data-action="${action}" ${attrs}>${esc(label)}</button>`;
}

function renderSessions(sessions) {
  const c = $('sessionsContainer');
  if (!sessions || sessions.length === 0) {
    c.innerHTML = `<div class="empty">${t('admin.sessions.none')}</div>`;
    return;
  }
  activeSessionUsernames = sessions.filter(s => s.isRestricted && !s.isLocked).map(s => s.username);
  let html = `<div class="table-responsive"><table><thead><tr><th style="min-width:110px">${t('admin.table.user')}</th><th style="min-width:160px">${t('admin.sessions.col_activity')}</th><th style="min-width:90px">${t('admin.sessions.col_remaining')}</th><th style="min-width:90px">${t('admin.sessions.col_curfew')}</th><th style="min-width:180px">${t('admin.sessions.col_actions')}</th></tr></thead><tbody>`;
  for (const s of sessions) {
    const liveIndicator = s.isAppLive
      ? `<span class="live-dot" title="${t('admin.sessions.app_live')}"></span>`
      : `<span class="idle-dot" title="${t('admin.sessions.app_idle')}"></span>`;
    // The server sends a fixed English placeholder when no app is live.
    const appName = esc(s.isAppLive ? s.currentApp : t('admin.sessions.inactive'));

    const currentAppHtml = `
      <div style="display:flex;align-items:center;gap:0.4rem;max-width:240px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">
        ${liveIndicator}
        <span class="${s.isAppLive ? 'strong' : 'muted'}" style="font-size:0.8rem" title="${appName}">${appName}</span>
      </div>`;
    const sessionLine = `<br><small class="muted">${t('admin.sessions.session_id', { id: s.sessionId })}</small>`;
    const ask = actionButton('btn-primary', 'open-prompt', { username: s.username }, t('admin.sessions.ask'));
    const lock = actionButton('btn-warning', 'open-lock', { session: s.sessionId, username: s.username }, t('admin.sessions.lock'));
    const logoff = actionButton('btn-danger', 'force-logoff', { session: s.sessionId }, t('admin.sessions.logoff'));

    if (!s.isRestricted) {
      html += `<tr>
        <td><strong>${esc(s.username)}</strong> <span class="badge badge-neutral">${t('admin.sessions.admin_badge')}</span>${sessionLine}</td>
        <td>${currentAppHtml}</td>
        <td><span class="muted">—</span></td>
        <td><span class="muted">—</span></td>
        <td>
          <div style="display:flex;gap:0.35rem;flex-wrap:wrap">${ask}${lock}${logoff}</div>
        </td>
      </tr>`;
    } else {
      const lockBadge = s.isLocked
        ? ` <span class="badge badge-pending">${t('admin.sessions.locked')}</span>`
        : '';
      const grant = (cls, minutes, label) => actionButton(cls, 'grant', { user: s.userId, minutes }, label);
      html += `<tr>
        <td><strong>${esc(s.username)}</strong>${lockBadge}${sessionLine}</td>
        <td>${currentAppHtml}</td>
        <td><strong class="info">${t('admin.unit.min', { m: s.remainingMinutes })}</strong> / ${t('admin.unit.min', { m: s.totalAllowed })}</td>
        <td>${s.curfew === 'None' ? '—' : esc(s.curfew)}</td>
        <td>
          <div style="display:flex;gap:0.35rem;flex-wrap:wrap">
            ${ask}
            ${actionButton('btn-primary', 'capture-session', { username: s.username }, t('admin.sessions.screen'))}
            ${actionButton('btn-secondary', 'open-schedule', { user: s.userId, username: s.username }, t('admin.sessions.schedule'))}
            ${lock}
            ${grant('btn-success', 15, `+${t('admin.unit.min', { m: 15 })}`)}
            ${grant('btn-success', 30, `+${t('admin.unit.min', { m: 30 })}`)}
            ${grant('btn-secondary', -15, `−${t('admin.unit.min', { m: 15 })}`)}
            ${grant('btn-secondary', -30, `−${t('admin.unit.min', { m: 30 })}`)}
            ${grant('btn-secondary', -60, `−${t('admin.unit.min', { m: 60 })}`)}
            ${logoff}
          </div>
        </td>
      </tr>`;
    }
  }
  html += '</tbody></table></div>';
  c.innerHTML = html;
}

function statusLabel(status) {
  if (status === 'PENDING') return t('admin.requests.status_pending');
  if (status === 'APPROVED') return t('admin.requests.status_approved');
  if (status === 'DECLINED') return t('admin.requests.status_declined');
  return status;
}

function renderRequests(requests) {
  const c = $('requestsContainer');
  if (!requests || requests.length === 0) {
    c.innerHTML = `<div class="empty">${t('admin.requests.none')}</div>`;
    return;
  }
  let html = `<div class="table-responsive"><table><thead><tr><th style="min-width:100px">${t('admin.table.user')}</th><th style="min-width:60px">${t('admin.requests.col_minutes')}</th><th>${t('admin.requests.col_reason')}</th><th style="min-width:140px">${t('admin.requests.col_action')}</th></tr></thead><tbody>`;
  for (const r of requests) {
    let actionHtml = `<span class="badge badge-${esc(r.status.toLowerCase())}">${esc(statusLabel(r.status))}</span>`;
    if (r.status === 'PENDING') {
      actionHtml = `
        <div style="display:flex;gap:0.35rem">
          ${actionButton('btn-success', 'resolve', { request: r.id, decision: 'approve', minutes: r.requestedMinutes }, t('admin.requests.approve'))}
          ${actionButton('btn-danger', 'resolve', { request: r.id, decision: 'decline', minutes: 0 }, t('admin.requests.decline'))}
        </div>`;
    }
    html += `<tr>
      <td><strong>${esc(r.username)}</strong><br><small class="muted">${esc(r.createdAt)}</small></td>
      <td>+${t('admin.unit.min', { m: r.requestedMinutes })}</td>
      <td style="max-width:180px;word-break:break-word">${esc(r.reason)}</td>
      <td>${actionHtml}</td>
    </tr>`;
  }
  html += '</tbody></table></div>';
  c.innerHTML = html;
}

function renderUserPills(users, selectedUser) {
  const pill = (user, label, active) =>
    `<button type="button" class="pill-btn ${active ? 'active' : ''}" data-action="user-filter" data-user="${esc(user)}">${esc(label)}</button>`;
  let html = pill('all', t('admin.activity.all_users'), selectedUser === 'all');
  for (const u of users || []) {
    html += pill(u, u, selectedUser.toLowerCase() === u.toLowerCase());
  }
  $('userPills').innerHTML = html;
}

function setDatePreset(preset) {
  clearDatePresets();
  if (preset === 'today') {
    $('btnDateToday').classList.add('active');
    currentFilter.date = getTodayIsoString();
    currentFilter.range = 'day';
  } else if (preset === 'yesterday') {
    $('btnDateYesterday').classList.add('active');
    const y = new Date();
    y.setDate(y.getDate() - 1);
    currentFilter.date = isoDate(y);
    currentFilter.range = 'day';
  } else if (preset === 'week') {
    $('btnDateWeek').classList.add('active');
    currentFilter.date = getTodayIsoString();
    currentFilter.range = 'week';
  }
  $('dateInput').value = currentFilter.date;
  loadDashboard();
}

function clearDatePresets() {
  $('btnDateToday').classList.remove('active');
  $('btnDateYesterday').classList.remove('active');
  $('btnDateWeek').classList.remove('active');
}

function onDateInputChange(value) {
  if (!value) return;
  clearDatePresets();
  currentFilter.date = value;
  currentFilter.range = 'day';
  loadDashboard();
}

function renderTimeline(timeline, dateStr, range) {
  const grid = $('timelineGrid');
  $('timelineSelectedLabel').textContent = range === 'week'
    ? t('admin.activity.week_ending', { date: dateStr })
    : t('admin.activity.date_label', { date: dateStr });

  if (!timeline || timeline.length !== 24) {
    grid.innerHTML = '';
    return;
  }

  const maxMinutes = Math.max(1, ...timeline);
  let html = '';
  for (let h = 0; h < 24; h++) {
    const m = timeline[h] || 0;
    const heightPct = m === 0 ? 8 : Math.max(12, Math.round((m / maxMinutes) * 100));

    let level = 0;
    if (m > 45) level = 4;
    else if (m > 30) level = 3;
    else if (m > 15) level = 2;
    else if (m > 0) level = 1;

    const tooltip = t('admin.activity.hour_tooltip', {
      from: String(h).padStart(2, '0'),
      to: String(h + 1).padStart(2, '0'),
      m
    });
    html += `<div class="timeline-bar level-${level}" style="height:${heightPct}%" title="${esc(tooltip)}"></div>`;
  }
  grid.innerHTML = html;
}

function renderAppUsage(apps, totalMinutes) {
  const c = $('appUsageContainer');
  const stackedBar = $('stackedBar');
  const stackedSummary = $('stackedBarSummary');

  $('statTotalTime').textContent = t('admin.activity.total_active', { time: formatMinutes(totalMinutes || 0) });

  if (!apps || apps.length === 0) {
    c.innerHTML = `<div class="empty">${t('admin.activity.none')}</div>`;
    stackedBar.innerHTML = '<div class="stacked-bar-empty"></div>';
    stackedSummary.textContent = t('admin.activity.apps_zero');
    return;
  }

  let stackedHtml = '';
  const topAppsCount = Math.min(apps.length, SERIES_COUNT);
  for (let i = 0; i < topAppsCount; i++) {
    const app = apps[i];
    const tooltip = `${app.processName}: ${t('admin.unit.min', { m: app.minutes })} (${app.percentage}%)`;
    stackedHtml += `<div class="stacked-bar-segment series-${i}" style="width:${app.percentage}%" title="${esc(tooltip)}"></div>`;
  }
  stackedBar.innerHTML = stackedHtml;
  stackedSummary.textContent = t('admin.activity.apps_logged', { count: apps.length });

  let html = `<div class="table-responsive"><table><thead><tr><th style="min-width:90px">${t('admin.table.user')}</th><th style="min-width:140px">${t('admin.activity.col_process')}</th><th style="min-width:180px">${t('admin.activity.col_title')}</th><th style="min-width:110px">${t('admin.activity.col_share')}</th><th style="min-width:80px">${t('admin.activity.col_duration')}</th></tr></thead><tbody>`;
  for (let i = 0; i < apps.length; i++) {
    const a = apps[i];
    const series = `series-${i % SERIES_COUNT}`;
    const title = esc(a.windowTitle || '-');
    html += `<tr>
      <td><strong>${esc(a.username)}</strong></td>
      <td>
        <div style="display:flex;align-items:center;gap:0.4rem">
          <span class="${series}" style="width:10px;height:10px;border-radius:2px;display:inline-block"></span>
          <code>${esc(a.processName)}</code>
        </div>
      </td>
      <td class="text" style="max-width:280px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap" title="${title}">${title}</td>
      <td style="width:150px">
        <div class="muted" style="font-size:0.75rem;margin-bottom:2px">${a.percentage}%</div>
        <div class="progress-track">
          <div class="progress-fill ${series}" style="width:${a.percentage}%"></div>
        </div>
      </td>
      <td><strong>${formatMinutes(a.minutes)}</strong></td>
    </tr>`;
  }
  html += '</tbody></table></div>';
  c.innerHTML = html;
}

function renderManagedUsers(users) {
  const c = $('usersScheduleContainer');
  if (!users || users.length === 0) {
    c.innerHTML = `<div class="empty">${t('admin.users.none')}</div>`;
    return;
  }
  let html = `<div class="table-responsive"><table><thead><tr><th style="min-width:100px">${t('admin.table.user')}</th><th style="min-width:110px">${t('admin.users.col_quota')}</th><th style="min-width:110px">${t('admin.users.col_curfew')}</th><th style="min-width:130px">${t('admin.users.col_overrides')}</th><th style="min-width:130px">${t('admin.users.col_action')}</th></tr></thead><tbody>`;
  for (const u of users) {
    const customBadge = u.customCount > 0
      ? `<span class="badge badge-info">${t('admin.users.custom_days', { count: u.customCount })}</span>`
      : `<span class="badge badge-neutral">${t('admin.users.all_standard')}</span>`;
    html += `<tr>
      <td><strong>${esc(u.username)}</strong></td>
      <td><strong class="info">${t('admin.users.quota_minutes', { m: u.baseMinutes })}</strong></td>
      <td>${esc(u.baseStart)} – ${esc(u.baseEnd)}</td>
      <td>${customBadge}</td>
      <td>${actionButton('btn-primary', 'open-schedule', { user: u.id, username: u.username }, t('admin.users.manage'))}</td>
    </tr>`;
  }
  html += '</tbody></table></div>';
  c.innerHTML = html;
}

// ═══ SESSION ACTIONS ═══

// Run an action, tell the admin if it failed, then reload.
async function runAction(request) {
  try {
    await request();
  } catch (e) {
    console.error('Action failed:', e);
    alert(e.serverMessage || t('admin.error.action'));
  }
  loadDashboard();
}

function grantTime(userId, minutes) {
  const question = minutes > 0
    ? t('admin.grant.confirm_add', { minutes })
    : t('admin.grant.confirm_take', { minutes: -minutes });
  if (!confirm(question)) return;
  runAction(() => postJson('/api/admin/grant', { userId, minutes }));
}

function forceLogoff(sessionId) {
  if (!confirm(t('admin.logoff.confirm', { id: sessionId }))) return;
  runAction(() => postJson('/api/admin/force-logoff', { sessionId }));
}

function openLockModal(sessionId, username) {
  targetLockSessionId = sessionId;
  $('lockIntro').innerHTML = t('admin.lock.intro', { user: `<strong>${esc(username)}</strong>` });
  $('lockModal').style.display = 'flex';
}

function closeLockModal() {
  $('lockModal').style.display = 'none';
  targetLockSessionId = null;
}

function confirmLockSession() {
  if (!targetLockSessionId) return;
  const delaySeconds = parseInt($('lockDelaySelect').value, 10);
  const sessionId = targetLockSessionId;
  closeLockModal();
  runAction(() => postJson('/api/admin/lock-session', { sessionId, delaySeconds }));
}

function openPromptModal(username) {
  targetPromptUsername = username;
  $('modalPromptUser').textContent = username;
  $('promptMessageInput').value = '';
  $('promptCustomOptionsInput').value = '';
  $('promptModal').style.display = 'flex';
}

function closePromptModal() {
  $('promptModal').style.display = 'none';
  targetPromptUsername = null;
}

async function confirmSendPrompt() {
  if (!targetPromptUsername) return;
  const message = $('promptMessageInput').value.trim();
  if (!message) {
    alert(t('admin.prompt.empty'));
    return;
  }
  const targetDisplay = parseInt($('promptMonitorSelect').value, 10);
  const urgency = $('promptUrgencySelect').value;
  const customOptions = $('promptCustomOptionsInput').value.trim() || null;
  const username = targetPromptUsername;
  closePromptModal();

  try {
    await postJson('/api/admin/prompt/send', { username, message, urgency, targetDisplay, customOptions });
    alert(t('admin.prompt.sent', { user: username }));
    loadDashboard();
  } catch (e) {
    alert(t('admin.prompt.failed', { error: e.serverMessage || t('admin.error.generic') }));
  }
}

function resolveRequest(requestId, action, minutes) {
  runAction(() => postJson('/api/admin/resolve-request', { requestId, action, minutes }));
}

// ═══ SCREEN CAPTURE ═══

function captureTarget(fallback) {
  const target = currentFilter.user;
  if (target && target !== 'all') return target;
  return activeSessionUsernames.length > 0 ? activeSessionUsernames[0] : fallback;
}

async function captureSessionScreen(username) {
  const btn = $('btnSnapScreen');
  btn.textContent = t('admin.capture.snapping');
  try {
    await postJson('/api/admin/capture/request', { username, mode: 'single' });
    setTimeout(loadLatestCapture, 2000);
    setTimeout(loadLatestCapture, 4500);
    setTimeout(loadLatestCapture, 7000);
  } catch (e) {
    console.error('Error requesting capture:', e);
    alert(e.serverMessage || t('admin.capture.request_failed'));
  } finally {
    btn.textContent = t('admin.capture.now');
  }
}

function captureCurrentScreen() {
  const target = captureTarget('');
  if (!target) {
    alert(t('admin.capture.no_target'));
    return;
  }
  captureSessionScreen(target);
}

function renderWatchButton() {
  const btn = $('btnToggleWatch');
  btn.classList.toggle('btn-danger', watchModeActive);
  btn.classList.toggle('btn-secondary', !watchModeActive);
  btn.textContent = watchModeActive ? t('admin.capture.stop_watch') : t('admin.capture.watch');
  $('watchBadge').hidden = !watchModeActive;
}

function stopWatchTimers() {
  clearInterval(watchIntervalId);
  clearInterval(watchHeartbeatId);
  watchIntervalId = null;
  watchHeartbeatId = null;
}

async function toggleWatchMode() {
  const target = captureTarget('');
  if (!target) {
    alert(t('admin.capture.no_watch_target'));
    return;
  }

  watchModeActive = !watchModeActive;
  const enableWatch = watchModeActive;
  renderWatchButton();
  stopWatchTimers();

  try {
    await postJson('/api/admin/capture/request', { username: target, mode: 'watch', enableWatch });
  } catch (e) {
    console.error('Error toggling watch mode:', e);
    if (enableWatch) {
      watchModeActive = false;
      renderWatchButton();
    }
    alert(e.serverMessage || t('admin.capture.watch_failed'));
    return;
  }

  if (!enableWatch || !watchModeActive) return;
  stopWatchTimers();
  loadLatestCapture();
  watchIntervalId = setInterval(loadLatestCapture, 10000);
  watchHeartbeatId = setInterval(() => {
    api(`/api/admin/capture/heartbeat?user=${encodeURIComponent(target)}`, { method: 'POST' })
      .catch(e => console.error('Watch heartbeat failed:', e));
  }, 60000);
}

function triggerLabel(trigger) {
  if (trigger === 'MANUAL') return t('admin.capture.trigger_manual');
  if (trigger === 'WATCH') return t('admin.capture.trigger_watch');
  return trigger;
}

async function loadLatestCapture() {
  const target = captureTarget('all');
  try {
    const data = await api(`/api/admin/captures/latest?user=${encodeURIComponent(target)}`);
    if (data && data.capture) {
      const c = data.capture;
      currentCaptureId = c.id;
      currentCaptureUrl = c.url;

      const img = $('captureImg');
      img.src = `${c.url}?t=${Date.now()}`;
      img.style.display = 'block';
      $('capturePlaceholder').hidden = true;
      $('captureMetaBar').hidden = false;

      $('captureMetaUserTime').innerHTML = `<strong>👤 ${esc(c.username)}</strong> &bull; ⏰ ${esc(c.timestamp)}`;
      const kb = Math.round(c.fileSizeBytes / 1024);
      $('captureMetaDetails').textContent = `${c.width}×${c.height} • ${kb} KB • ${triggerLabel(c.triggerType)}`;
    }
    loadRecentCaptures(target);
  } catch (e) {
    console.error('Error loading latest capture:', e);
  }
}

async function loadRecentCaptures(targetUser) {
  try {
    const data = await api(`/api/admin/captures/recent?user=${encodeURIComponent(targetUser || currentFilter.user)}&limit=10`);
    recentCaptures = data.captures || [];
    renderRecentCaptures();
  } catch (e) {
    console.error('Error loading recent captures:', e);
  }
}

function renderRecentCaptures() {
  const strip = $('captureThumbnails');
  const countBadge = $('captureCountBadge');
  if (recentCaptures.length === 0) {
    strip.innerHTML = `<span class="muted" style="font-size:0.75rem;font-style:italic">${t('admin.capture.none')}</span>`;
    countBadge.textContent = t('admin.capture.count_zero');
    return;
  }

  countBadge.textContent = t('admin.capture.count_recent', { count: recentCaptures.length });
  strip.innerHTML = recentCaptures.map(item => `
    <div style="display:flex;flex-direction:column;align-items:center;gap:2px">
      <img src="${esc(item.url)}" alt="" class="cap-thumb ${item.id === currentCaptureId ? 'active' : ''}" title="${esc(`${item.username} @ ${item.timestamp} (${item.width}x${item.height})`)}" data-action="select-capture" data-capture="${item.id}">
      <span class="muted" style="font-size:0.65rem">${esc(item.timestamp)}</span>
    </div>`).join('');
}

function selectCapture(id) {
  const item = recentCaptures.find(c => c.id === id);
  if (!item) return;
  currentCaptureId = item.id;
  currentCaptureUrl = item.url;
  $('captureImg').src = `${item.url}?t=${Date.now()}`;
  $('captureMetaUserTime').textContent = `${item.username} • ⏰ ${item.timestamp}`;
  $('captureMetaDetails').textContent = `${item.width}×${item.height} • ${Math.round(item.fileSizeBytes / 1024)} KB`;
  document.querySelectorAll('.cap-thumb').forEach(el => el.classList.remove('active'));
}

function openCaptureLightbox() {
  if (!currentCaptureUrl) return;
  $('lightboxImg').src = currentCaptureUrl;
  $('lightboxModal').style.display = 'flex';
}

async function sendCurrentCaptureToTelegram() {
  if (!currentCaptureId) {
    alert(t('admin.capture.nothing_to_send'));
    return;
  }
  const btn = $('btnSendTelegram');
  btn.textContent = t('admin.capture.sending');
  try {
    const data = await api(`/api/admin/capture/telegram?id=${currentCaptureId}`, { method: 'POST' });
    if (data && data.success) {
      alert(t('admin.capture.telegram_sent'));
    } else {
      alert((data && data.error) || t('admin.capture.telegram_failed'));
    }
  } catch (e) {
    console.error('Error sending capture to Telegram:', e);
    alert(e.serverMessage || t('admin.capture.telegram_failed'));
  } finally {
    btn.textContent = t('admin.capture.send_telegram');
  }
}

// ═══ SCHEDULE ═══

// The server sends Indonesian day names; the label follows the chosen language instead.
function dayLabel(dayOfWeek) {
  return [
    t('admin.day.sun'),
    t('admin.day.mon'),
    t('admin.day.tue'),
    t('admin.day.wed'),
    t('admin.day.thu'),
    t('admin.day.fri'),
    t('admin.day.sat')
  ][dayOfWeek];
}

async function openScheduleModal(userId, username) {
  $('schModalUserId').value = userId;
  $('schModalUsername').textContent = username;
  $('schFeedback').hidden = true;

  try {
    const data = await api(`/api/admin/schedule?userId=${userId}`);
    $('baseMinutes').value = data.baseDailyMinutes;
    $('baseStart').value = data.baseScheduleStart;
    $('baseEnd').value = data.baseScheduleEnd;

    currentSchDays = data.days;
    currentSchExceptions = data.upcomingExceptions || [];
    renderScheduleDaysTable();
    renderScheduleExceptionsTable();
    const tomorrow = new Date(Date.now() + 86400000).toISOString().split('T')[0];
    if (!$('newExcDate').value) $('newExcDate').value = tomorrow;
    $('scheduleModal').style.display = 'flex';
  } catch (e) {
    console.error('Error opening schedule modal:', e);
    alert(t('admin.schedule.load_failed'));
  }
}

function renderScheduleDaysTable() {
  let html = '';
  for (let i = 0; i < currentSchDays.length; i++) {
    const d = currentSchDays[i];
    const disabledAttr = d.isCustom ? '' : 'disabled';
    const opacityStyle = d.isCustom ? 'opacity:1' : 'opacity:0.45';
    const day = dayLabel(d.dayOfWeek);

    html += `
      <tr>
        <td style="padding:0.5rem;font-weight:600">${day}</td>
        <td style="padding:0.5rem;text-align:center">
          <input type="checkbox" aria-label="${day}" ${d.isCustom ? 'checked' : ''} data-change="custom" data-index="${i}">
        </td>
        <td style="padding:0.5rem">
          <input type="number" class="field" value="${d.dailyMinutes}" min="1" max="1440" style="width:75px;padding:0.25rem 0.4rem;${opacityStyle}" ${disabledAttr} data-change="dailyMinutes" data-index="${i}">
        </td>
        <td style="padding:0.5rem">
          <div style="display:flex;gap:0.3rem;align-items:center;${opacityStyle}">
            <input type="time" class="field" value="${esc(d.scheduleStart)}" style="padding:0.25rem 0.4rem" ${disabledAttr} data-change="scheduleStart" data-index="${i}">
            <span class="muted">–</span>
            <input type="time" class="field" value="${esc(d.scheduleEnd)}" style="padding:0.25rem 0.4rem" ${disabledAttr} data-change="scheduleEnd" data-index="${i}">
          </div>
        </td>
      </tr>`;
  }
  $('schDaysTableBody').innerHTML = html;
}

function onScheduleDayChange(input) {
  const day = currentSchDays[Number(input.dataset.index)];
  const field = input.dataset.change;
  if (field === 'custom') {
    day.isCustom = input.checked;
    if (!day.isCustom) {
      day.dailyMinutes = parseInt($('baseMinutes').value) || 120;
      day.scheduleStart = $('baseStart').value || '08:00';
      day.scheduleEnd = $('baseEnd').value || '22:00';
    }
    renderScheduleDaysTable();
  } else if (field === 'dailyMinutes') {
    day.dailyMinutes = parseInt(input.value) || 120;
  } else {
    day[field] = input.value;
  }
}

function renderScheduleExceptionsTable() {
  const tbody = $('schExceptionsTableBody');
  if (currentSchExceptions.length === 0) {
    tbody.innerHTML = `<tr><td colspan="4" class="muted" style="text-align:center;padding:0.5rem">${t('admin.exceptions.none')}</td></tr>`;
    return;
  }
  tbody.innerHTML = currentSchExceptions.map(e => `
    <tr>
      <td class="strong" style="padding:0.4rem;font-weight:600">${esc(e.date)}</td>
      <td style="padding:0.4rem">${t('admin.unit.min', { m: e.dailyMinutes })}</td>
      <td style="padding:0.4rem">${esc(e.scheduleStart)} – ${esc(e.scheduleEnd)}</td>
      <td style="padding:0.4rem;text-align:center">
        <button type="button" class="btn btn-secondary btn-delete" style="font-size:0.7rem;padding:0.15rem 0.4rem" data-action="delete-exception" data-exception="${e.id}">${t('admin.exceptions.delete')}</button>
      </td>
    </tr>`).join('');
}

async function addScheduleException() {
  const userId = parseInt($('schModalUserId').value);
  const date = $('newExcDate').value;
  const dailyMinutes = parseInt($('newExcMinutes').value) || 120;
  const scheduleStart = $('newExcStart').value || '08:00';
  const scheduleEnd = $('newExcEnd').value || '22:00';
  if (!date) {
    alert(t('admin.exceptions.pick_date'));
    return;
  }

  try {
    await postJson('/api/admin/schedule-exception', { userId, date, dailyMinutes, scheduleStart, scheduleEnd });
    openScheduleModal(userId, $('schModalUsername').textContent);
  } catch (e) {
    alert(e.serverMessage || t('admin.exceptions.add_failed'));
  }
}

async function deleteScheduleException(id) {
  if (!confirm(t('admin.exceptions.confirm_delete'))) return;
  const userId = parseInt($('schModalUserId').value);
  try {
    await api(`/api/admin/schedule-exception?id=${id}`, { method: 'DELETE' });
    openScheduleModal(userId, $('schModalUsername').textContent);
  } catch (e) {
    alert(e.serverMessage || t('admin.exceptions.delete_failed'));
  }
}

function applySchedulePreset(type) {
  const baseM = parseInt($('baseMinutes').value) || 120;
  const baseS = $('baseStart').value || '08:00';
  const baseE = $('baseEnd').value || '22:00';
  const set = (d, isCustom, dailyMinutes, scheduleStart, scheduleEnd) =>
    Object.assign(d, { isCustom, dailyMinutes, scheduleStart, scheduleEnd });

  for (const d of currentSchDays) {
    if (type === 'school') {
      if (d.dayOfWeek >= 1 && d.dayOfWeek <= 5) set(d, true, 90, '15:00', '20:00');
    } else if (type === 'weekend') {
      if (d.dayOfWeek === 0 || d.dayOfWeek === 6) set(d, true, 240, '08:00', '22:00');
    } else if (type === 'reset') {
      set(d, false, baseM, baseS, baseE);
    }
  }
  renderScheduleDaysTable();
}

function closeScheduleModal() {
  $('scheduleModal').style.display = 'none';
}

function showScheduleError(text) {
  const fb = $('schFeedback');
  fb.textContent = text;
  fb.hidden = false;
}

async function saveScheduleModal() {
  const userId = parseInt($('schModalUserId').value);
  const baseM = parseInt($('baseMinutes').value);
  const baseS = $('baseStart').value;
  const baseE = $('baseEnd').value;

  if (!baseM || baseM < 1 || baseM > 1440) {
    showScheduleError(t('admin.schedule.invalid_minutes'));
    return;
  }
  if (!baseS || !baseE || baseS >= baseE) {
    showScheduleError(t('admin.schedule.invalid_window'));
    return;
  }

  const btn = $('btnSaveSchedule');
  btn.textContent = t('admin.saving');
  btn.disabled = true;

  try {
    const data = await postJson('/api/admin/schedule', {
      userId,
      baseDailyMinutes: baseM,
      baseScheduleStart: baseS,
      baseScheduleEnd: baseE,
      days: currentSchDays
    });
    if (data && data.success) {
      closeScheduleModal();
      loadDashboard();
    } else {
      showScheduleError((data && data.error) || t('admin.schedule.save_failed'));
    }
  } catch (e) {
    showScheduleError(e.serverMessage || t('admin.schedule.save_failed'));
  } finally {
    btn.textContent = t('admin.schedule.save');
    btn.disabled = false;
  }
}

// ═══ UPDATES ═══

function renderUpdateNotice() {
  const notice = $('btnUpdateNotice');
  notice.hidden = !latestUpdateVersion;
  if (latestUpdateVersion) notice.textContent = t('admin.update.notice', { version: latestUpdateVersion });
}

async function checkAppUpdates() {
  try {
    const data = await api('/api/admin/update/check');
    if (data.currentVersion) $('versionBadge').textContent = data.currentVersion;
    latestUpdateVersion = data.hasUpdate ? data.latestVersion : null;
    renderUpdateNotice();
    openUpdateModal(data);
  } catch (e) {
    console.error('Error checking updates:', e);
    alert(t('admin.update.check_failed', { error: e.serverMessage || t('admin.error.generic') }));
  }
}

function formatReleaseNotes(notes) {
  const lines = (notes || '').split('\n').filter(l => l.trim().length > 0 && !l.startsWith('##'));
  let html = '';
  for (const raw of lines) {
    const line = raw.trim();
    if (line.startsWith('**Full Changelog**')) continue;
    const text = line.startsWith('* ') || line.startsWith('- ') ? `• ${line.substring(2)}` : line;
    html += `<div style="margin-bottom:0.25rem">${esc(text)}</div>`;
  }
  return html || `<div>${t('admin.update.default_notes')}</div>`;
}

function openUpdateModal(data) {
  const body = $('updateModalBody');
  const applyBtn = $('btnApplyUpdate');

  if (data.error) {
    body.innerHTML = `<div class="banner banner-danger">${t('admin.update.check_failed', { error: esc(data.error) })}</div>`;
    applyBtn.hidden = true;
  } else if (data.hasUpdate) {
    pendingUpdateDownloadUrl = data.downloadUrl;
    body.innerHTML = `
      <div style="margin-bottom:0.75rem">
        <span class="badge badge-approved">${t('admin.update.available')}</span>
        <div class="strong" style="font-size:1.1rem;font-weight:700;margin-top:0.4rem">${esc(data.releaseTitle || 'v' + data.latestVersion)}</div>
        <div class="muted" style="font-size:0.8rem">${t('admin.update.versions', { current: esc(data.currentVersion), latest: esc(data.latestVersion) })}</div>
      </div>
      <div class="panel text" style="padding:0.75rem;font-size:0.8rem;max-height:180px;overflow-y:auto;margin-bottom:0.75rem">${formatReleaseNotes(data.releaseNotes)}</div>
      <p class="warning" style="font-size:0.8rem">${t('admin.update.restart_warning')}</p>`;
    applyBtn.hidden = false;
  } else {
    body.innerHTML = `
      <div class="banner banner-success">${t('admin.update.latest', { version: `<strong>${esc(data.currentVersion)}</strong>` })}</div>`;
    applyBtn.hidden = true;
  }
  $('updateModal').style.display = 'flex';
}

async function applyAppUpdate() {
  if (!pendingUpdateDownloadUrl) {
    alert(t('admin.update.no_url'));
    return;
  }
  const applyBtn = $('btnApplyUpdate');
  applyBtn.disabled = true;
  applyBtn.textContent = t('admin.update.applying');

  try {
    const data = await postJson('/api/admin/update/apply', { downloadUrl: pendingUpdateDownloadUrl });
    alert((data && data.message) || t('admin.update.running'));
    $('updateModal').style.display = 'none';
  } catch (e) {
    alert(t('admin.update.apply_failed', { error: e.serverMessage || t('admin.error.generic') }));
  } finally {
    applyBtn.disabled = false;
    applyBtn.textContent = t('admin.update.apply');
  }
}

// ═══ SETTINGS ═══

async function openSettingsModal() {
  try {
    const data = await api('/api/admin/settings');
    $('cfgNotifySignIn').checked = data.telegramNotifySignIn;
    $('cfgNotifySignOut').checked = data.telegramNotifySignOut;
    $('cfgNotifyAdminLogon').checked = data.telegramNotifyAdminLogon;
    $('cfgPromptPresets').value = data.promptResponsePresets || '';
    $('settingsTelegramWarning').hidden = data.telegramConfigured;
    $('settingsModal').style.display = 'flex';
  } catch (e) {
    // Do not open an unfilled form: saving it would overwrite the stored settings.
    console.error('Error fetching settings:', e);
    alert(t('admin.settings.load_failed'));
  }
}

function closeSettingsModal() {
  $('settingsModal').style.display = 'none';
}

async function saveSettingsModal() {
  const saveBtn = $('btnSaveSettings');
  saveBtn.disabled = true;
  saveBtn.textContent = t('admin.saving');
  try {
    await postJson('/api/admin/settings', {
      telegramNotifySignIn: $('cfgNotifySignIn').checked,
      telegramNotifySignOut: $('cfgNotifySignOut').checked,
      telegramNotifyAdminLogon: $('cfgNotifyAdminLogon').checked,
      promptResponsePresets: $('cfgPromptPresets').value
    });
    alert(t('admin.settings.saved'));
    closeSettingsModal();
  } catch (e) {
    alert(e.serverMessage || t('admin.settings.save_failed'));
  } finally {
    saveBtn.disabled = false;
    saveBtn.textContent = t('admin.settings.save');
  }
}

// ═══ BOOT ═══

// Text that applyI18n cannot fill: markup inside a sentence, or text that changes with state.
function renderLocalized() {
  $('btnLang').textContent = currentLang() === 'en' ? t('common.lang.en') : t('common.lang.id');
  $('capturePlaceholder').innerHTML = t('admin.capture.placeholder', {
    capture: `<strong>${t('admin.capture.now')}</strong>`,
    watch: `<strong>${t('admin.capture.watch')}</strong>`
  });
  $('captureImg').alt = t('admin.capture.alt');
  $('lightboxImg').alt = t('admin.capture.alt');
  renderWatchButton();
  renderRecentCaptures();
  renderUpdateNotice();
  if (lastDashboard) {
    renderDashboard();
  } else {
    $('statTotalTime').textContent = t('admin.activity.total_active', { time: formatMinutes(0) });
    $('timelineSelectedLabel').textContent = t('admin.activity.today_label');
  }
}

const ACTIONS = {
  'refresh': () => loadDashboard(),
  'toggle-lang': async () => {
    await setLang(currentLang() === 'en' ? 'id' : 'en');
    renderLocalized();
    loadLatestCapture();
  },
  'check-update': () => checkAppUpdates(),
  'close-update': () => { $('updateModal').style.display = 'none'; },
  'apply-update': () => applyAppUpdate(),
  'open-settings': () => openSettingsModal(),
  'close-settings': () => closeSettingsModal(),
  'save-settings': () => saveSettingsModal(),
  'open-prompt': el => openPromptModal(el.dataset.username),
  'close-prompt': () => closePromptModal(),
  'send-prompt': () => confirmSendPrompt(),
  'open-lock': el => openLockModal(Number(el.dataset.session), el.dataset.username),
  'close-lock': () => closeLockModal(),
  'confirm-lock': () => confirmLockSession(),
  'force-logoff': el => forceLogoff(Number(el.dataset.session)),
  'grant': el => grantTime(Number(el.dataset.user), Number(el.dataset.minutes)),
  'resolve': el => resolveRequest(Number(el.dataset.request), el.dataset.decision, Number(el.dataset.minutes)),
  'capture-session': el => captureSessionScreen(el.dataset.username),
  'capture-now': () => captureCurrentScreen(),
  'toggle-watch': () => toggleWatchMode(),
  'send-telegram': () => sendCurrentCaptureToTelegram(),
  'select-capture': el => selectCapture(Number(el.dataset.capture)),
  'open-lightbox': () => openCaptureLightbox(),
  'close-lightbox': () => { $('lightboxModal').style.display = 'none'; },
  'user-filter': el => { currentFilter.user = el.dataset.user; loadDashboard(); },
  'date-preset': el => setDatePreset(el.dataset.preset),
  'open-schedule': el => openScheduleModal(Number(el.dataset.user), el.dataset.username),
  'close-schedule': () => closeScheduleModal(),
  'preset': el => applySchedulePreset(el.dataset.preset),
  'add-exception': () => addScheduleException(),
  'delete-exception': el => deleteScheduleException(Number(el.dataset.exception)),
  'save-schedule': () => saveScheduleModal()
};

document.addEventListener('click', e => {
  const el = e.target.closest('[data-action]');
  if (el) ACTIONS[el.dataset.action]?.(el);
});

document.addEventListener('change', e => {
  if (e.target.id === 'dateInput') onDateInputChange(e.target.value);
  else if (e.target.id === 'themeSelect') setTheme(e.target.value);
  else if (e.target.dataset.change) onScheduleDayChange(e.target);
});

async function boot() {
  initTheme();
  $('themeSelect').value = getTheme();
  let preset = 'id';
  try {
    preset = (await api('/api/admin/settings')).languagePreset;
  } catch (e) {
    console.error('Error loading language preset:', e);
  }
  await initI18n(preset);
  renderLocalized();

  $('dateInput').value = currentFilter.date;
  loadDashboard();
  setInterval(loadDashboard, 10000);
}

boot();
