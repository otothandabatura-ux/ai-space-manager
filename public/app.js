'use strict';

const DAY_MS = 24 * 60 * 60 * 1000;
const DAY_OPTIONS = [30, 60, 90, 180];
const DAY_KEY = 'awmPortableStaleDays';
const SORT_OPTIONS = ['recent', 'name', 'size'];
const SORT_KEY = 'awmPortableSort';
const SCAN_POLL_MS = 700;
const PHASE_LABELS = {
  detect: '遍历目录',
  sizes: '统计文件大小',
  sessions: '解析本地会话',
};
const TAG_COLORS = {
  dsh: '#0a84ff',
  workbuddy: '#34c759',
  claudecode: '#ff9f0a',
  cursor: '#af52de',
  codex: '#5856d6',
  gemini: '#ff375f',
  kimi: '#5ac8fa',
  chatgpt: '#00a67e',
  doubao: '#ff6b5a',
  'ai-sdk': '#8e8e93',
  agent: '#636366',
  'ai-generic': '#8e8e93',
};
const TAG_LABELS = {
  dsh: 'DSH',
  workbuddy: 'WorkBuddy',
  claudecode: 'Claude Code',
  cursor: 'Cursor',
  codex: 'Codex',
  gemini: 'Gemini',
  kimi: 'Kimi',
  chatgpt: 'ChatGPT',
  doubao: '豆包',
  'ai-sdk': 'AI SDK',
  agent: 'Agent',
  'ai-generic': 'AI',
};
const LOCK_SVG = '<svg viewBox="0 0 24 24" aria-hidden="true" focusable="false"><rect x="5" y="11" width="14" height="10" rx="2.5"></rect><path d="M8 11V8a4 4 0 0 1 8 0v3"></path></svg>';
const UNLOCK_SVG = '<svg viewBox="0 0 24 24" aria-hidden="true" focusable="false"><rect x="5" y="11" width="14" height="10" rx="2.5"></rect><path d="M8 11V8a4 4 0 0 1 7.4-2.2"></path></svg>';

const state = {
  payload: null,
  data: null,
  view: 'projects',
  category: 'all',
  search: '',
  statusFilter: 'all',
  days: loadDays(),
  sort: loadSort(),
  gaugePercent: 0,
  drawer: null,
  lastFocus: null,
  overlayOpen: false,
  overlayRequired: false,
  overlaySimple: false,
  rootsDraft: [],
  rootInput: '',
  rootsError: '',
  rootsSubmitting: false,
  sessionDirsDraft: [],
  sessionDirInput: '',
  sessionDirsError: '',
  pollTimer: null,
  pollBusy: false,
  booted: false,
  trash: null,
  trashLoading: false,
  trashError: '',
  trashBusy: false,
  lockBusy: false,
  modal: null,
  modalConfirm: '',
  modalAck: false,
  modalError: '',
  modalBusy: false,
  modalLastFocus: null,
  tooltipTimer: null,
  tooltipProjectId: null,
  tooltipX: 0,
  tooltipY: 0,
};

function loadDays() {
  try {
    const value = Number(localStorage.getItem(DAY_KEY));
    return DAY_OPTIONS.includes(value) ? value : 90;
  } catch {
    return 90;
  }
}

function loadSort() {
  try {
    const value = localStorage.getItem(SORT_KEY) || 'recent';
    return SORT_OPTIONS.includes(value) ? value : 'recent';
  } catch {
    return 'recent';
  }
}

function $(selector, root = document) {
  return root.querySelector(selector);
}

function esc(value) {
  return String(value ?? '').replace(/[&<>"']/g, (char) => {
    const map = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };
    return map[char];
  });
}

function formatNum(value) {
  return Number(value || 0).toLocaleString('zh-CN');
}

function formatBytes(bytes) {
  const value = Number(bytes) || 0;
  if (value < 1024) return `${Math.round(value)} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let size = value;
  let unitIndex = -1;
  do {
    size /= 1024;
    unitIndex += 1;
  } while (size >= 1024 && unitIndex < units.length - 1);
  const digits = size >= 100 ? 0 : size >= 10 ? 1 : 2;
  return `${size.toFixed(digits)} ${units[unitIndex]}`;
}

function pad(value) {
  return String(value).padStart(2, '0');
}

function formatDate(ms) {
  if (!ms) return '—';
  const date = new Date(ms);
  if (Number.isNaN(date.getTime())) return '—';
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

function relativeTime(ms) {
  if (!ms) return '—';
  const diff = Date.now() - Number(ms);
  if (diff < 60000) return '刚刚';
  const minutes = Math.floor(diff / 60000);
  if (minutes < 60) return `${minutes} 分钟前`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours} 小时前`;
  const days = Math.floor(hours / 24);
  if (days <= 60) return `${days} 天前`;
  return formatDate(ms).slice(0, 10);
}

function idleDays(ms) {
  if (!ms) return 0;
  return Math.max(0, Math.floor((Date.now() - Number(ms)) / DAY_MS));
}

function isStaleTs(ms) {
  return Boolean(ms) && idleDays(ms) >= state.days;
}

function itemStale(item) {
  if (state.view === 'sessions') return isStaleTs(item.lastActive);
  return isStaleTs(item.lastChange);
}

function normalizePath(value) {
  return String(value || '').trim().replace(/[\\/]+$/, '').toLowerCase();
}

function sessionSourceKindLabel(kind) {
  const value = String(kind || '').toLowerCase();
  if (value === 'dsh' || value.startsWith('dsh')) return 'DSH 会话库';
  if (value === 'workbuddy' || value.startsWith('workbuddy')) return 'WorkBuddy 会话';
  if (value === 'auto' || value.startsWith('custom:')) return '自动识别 JSONL';
  return '本地会话';
}

function sessionSourceSummary(sessions) {
  const payload = state.payload || {};
  const labels = [];
  const add = (label) => {
    if (label && !labels.includes(label)) labels.push(label);
  };
  for (const session of sessions || []) add(session.sourceLabel || session.source);
  if (!labels.length) {
    for (const source of payload.sessionSources || []) {
      if (source.exists) add(source.label);
    }
  }
  if (!labels.length) return '未发现会话';
  return labels.length <= 2 ? labels.join(' / ') : `${labels.slice(0, 2).join(' / ')} 等`;
}

function trimTrailingSeparators(value) {
  return String(value || '').replace(/[\\/]+$/, '');
}

function pathLabel(value) {
  const clean = trimTrailingSeparators(value);
  if (!clean) return '—';
  const parts = clean.split(/[\\/]/).filter(Boolean);
  return parts[parts.length - 1] || clean;
}

function shortPath(full) {
  if (!full) return '—';
  const roots = ((state.data && state.data.roots) || [])
    .map((root) => root.path)
    .filter(Boolean)
    .sort((a, b) => b.length - a.length);
  for (const root of roots) {
    const cleanRoot = trimTrailingSeparators(root);
    const keyRoot = cleanRoot.toLowerCase();
    const keyFull = full.toLowerCase();
    if (keyFull === keyRoot) return pathLabel(cleanRoot);
    if (keyFull.startsWith(`${keyRoot}\\`) || keyFull.startsWith(`${keyRoot}/`)) {
      const rest = full.slice(cleanRoot.length).replace(/^[\\/]+/, '');
      return rest ? `${pathLabel(cleanRoot)}\\${rest}` : pathLabel(cleanRoot);
    }
  }
  return full;
}

function tagColor(id) {
  return TAG_COLORS[id] || '#8e8e93';
}

function tagLabel(id) {
  const tags = (state.data && state.data.tags) || [];
  const tag = tags.find((item) => item.id === id);
  return (tag && tag.label) || TAG_LABELS[id] || id;
}

function aiBadges(ids) {
  return (ids || [])
    .map((id) => `<span class="ai-tag" style="--ai-color:${esc(tagColor(id))}">${esc(tagLabel(id))}</span>`)
    .join('');
}

function copyText(text) {
  if (!text) return;
  if (navigator.clipboard && navigator.clipboard.writeText) {
    navigator.clipboard.writeText(text).then(
      () => showToast('已复制路径'),
      () => copyFallback(text),
    );
    return;
  }
  copyFallback(text);
}

function copyFallback(text) {
  const area = document.createElement('textarea');
  area.value = text;
  area.style.position = 'fixed';
  area.style.opacity = '0';
  document.body.appendChild(area);
  area.select();
  try {
    document.execCommand('copy');
    showToast('已复制路径');
  } catch {
    showToast('复制失败，请手动选择路径', true);
  }
  area.remove();
}

function showToast(message, isError = false) {
  const element = $('#toast');
  if (!element) return;
  element.textContent = message;
  element.classList.toggle('is-error', Boolean(isError));
  element.classList.add('is-visible');
  clearTimeout(showToast.timer);
  showToast.timer = setTimeout(() => element.classList.remove('is-visible'), 2800);
}

async function apiState() {
  const response = await fetch('/api/state', { cache: 'no-store' });
  const text = await response.text();
  let payload = null;
  try {
    payload = text ? JSON.parse(text) : null;
  } catch {
    throw new Error('本地服务返回了无法解析的数据');
  }
  if (!response.ok || !payload) {
    throw new Error((payload && payload.error) || `本地服务返回错误（${response.status}）`);
  }
  return payload;
}

async function postJson(path, body) {
  const response = await fetch(path, {
    method: 'POST',
    cache: 'no-store',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body || {}),
  });
  const text = await response.text();
  let payload = {};
  try {
    payload = text ? JSON.parse(text) : {};
  } catch {
    payload = {};
  }
  if (!response.ok || payload.ok === false) {
    throw new Error(payload.error || `请求失败（${response.status}）`);
  }
  return payload;
}

async function fetchTrash() {
  state.trashLoading = true;
  state.trashError = '';
  if (state.drawer && state.drawer.type === 'trash') renderDrawer();
  try {
    const response = await fetch('/api/trash', { cache: 'no-store' });
    const text = await response.text();
    let payload = {};
    try {
      payload = text ? JSON.parse(text) : {};
    } catch {
      throw new Error('回收站数据无法解析');
    }
    if (!response.ok) throw new Error(payload.error || `读取回收站失败（${response.status}）`);
    state.trash = payload;
  } catch (error) {
    state.trashError = error.message || '读取回收站失败';
  } finally {
    state.trashLoading = false;
    if (state.drawer && state.drawer.type === 'trash') renderDrawer();
  }
}

async function reloadStateAfterAction() {
  const payload = await apiState();
  applyState(payload, 'action');
  if (state.drawer && state.drawer.type === 'trash') await fetchTrash();
  renderAll();
}

async function toggleProjectLock(projectId) {
  if (!projectId || state.lockBusy) return;
  const project = projectById(projectId);
  if (!project) return;
  if (project.protected) {
    showToast('受保护项目始终锁定，不能修改', true);
    return;
  }
  const scanning = Boolean(state.payload && state.payload.scan && state.payload.scan.state === 'scanning');
  if (scanning) {
    showToast('扫描进行中，无法修改锁定状态', true);
    return;
  }
  hideProjectTooltip();
  state.lockBusy = true;
  const nextLocked = !project.manualLocked;
  try {
    await postJson('/api/projects/lock', { projectId, locked: nextLocked });
    await reloadStateAfterAction();
    showToast(nextLocked ? '已锁定项目' : '已解锁项目');
  } catch (error) {
    showToast(error.message || '修改锁定状态失败', true);
  } finally {
    state.lockBusy = false;
  }
}

function applyState(payload, source) {
  const previous = state.payload;
  const previousScanState = previous && previous.scan ? previous.scan.state : null;
  state.payload = payload;
  state.data = payload.data || null;
  if (state.category.startsWith('tag:') && state.data) {
    const tagId = state.category.slice(4);
    if (!(state.data.tags || []).some((tag) => tag.id === tagId)) state.category = 'all';
  }
  const nextScan = payload.scan || { state: 'idle' };
  if (source !== 'init' && previousScanState === 'scanning' && nextScan.state !== 'scanning') {
    if (nextScan.state === 'done') showToast(`扫描完成：发现 ${formatNum(nextScan.projectsFound)} 个项目`);
    else if (nextScan.state === 'error') showToast(`扫描失败：${nextScan.error || '请重试'}`, true);
    else if (nextScan.state === 'cancelled') showToast('扫描已取消');
  }
}

function categoryLabel() {
  if (state.view === 'sessions') return '全部会话';
  if (state.category === 'all') return '全部项目';
  if (state.category === 'ai') return 'AI 相关项目';
  if (state.category === 'unclassified') return '未分类目录';
  if (state.category.startsWith('tag:')) return tagLabel(state.category.slice(4));
  return '全部项目';
}

function categoryProjects() {
  const projects = (state.data && state.data.projects) || [];
  if (state.category === 'ai') return projects.filter((project) => project.isAI);
  if (state.category === 'unclassified') return projects.filter((project) => !project.isAI);
  if (state.category.startsWith('tag:')) {
    const tagId = state.category.slice(4);
    return projects.filter((project) => (project.aiTags || []).includes(tagId));
  }
  return projects;
}

function gaugeReading() {
  const payload = state.payload || {};
  const scan = payload.scan || { state: 'idle' };
  const data = state.data;
  if (scan.state === 'scanning') {
    const phase = scan.phase || 'detect';
    const total = Math.max(0, Number(scan.rootsTotal) || 0);
    const done = Math.max(0, Number(scan.rootsDone) || 0);
    const ratio = total > 0 ? Math.min(1, done / total) : 0;
    let percent = 4 + ratio * 14;
    if (phase === 'sizes') percent = 18 + ratio * 62;
    else if (phase === 'sessions') percent = 92;
    return {
      percent: Math.max(0, Math.min(100, percent)),
      label: '扫描进度',
      sub: `${PHASE_LABELS[phase] || phase || '扫描中'} · 目录 ${formatNum(done)}/${formatNum(total)}`,
      tone: 'scan',
    };
  }
  if (!data) {
    return { percent: 0, label: '空间概览', sub: '等待首次扫描', tone: 'idle' };
  }
  if (state.view === 'sessions') {
    const sessions = data.sessions || [];
    const stale = sessions.filter((session) => isStaleTs(session.lastActive)).length;
    const percent = sessions.length ? (stale / sessions.length) * 100 : 0;
    return {
      percent,
      label: '闲置会话占比',
      sub: `${formatNum(stale)} / ${formatNum(sessions.length)} 个会话 · ${state.days} 天`,
      tone: stale > 0 ? 'stale' : 'ok',
    };
  }
  const projects = categoryProjects();
  const totalBytes = projects.reduce((total, project) => total + (Number(project.bytes) || 0), 0);
  const staleBytes = projects
    .filter((project) => isStaleTs(project.lastChange))
    .reduce((total, project) => total + (Number(project.bytes) || 0), 0);
  const percent = totalBytes > 0 ? (staleBytes / totalBytes) * 100 : 0;
  return {
    percent,
    label: '闲置空间占比',
    sub: `${formatBytes(staleBytes)} / ${formatBytes(totalBytes)} · ${state.days} 天`,
    tone: staleBytes > 0 ? 'stale' : 'ok',
  };
}

function matchesProject(project, query) {
  if (!query) return true;
  return [
    project.name,
    project.description,
    project.path,
    project.root,
    project.aiLabel,
    ...(project.aiTags || []),
    ...(project.markers || []),
    ...(project.reasons || []),
  ]
    .filter(Boolean)
    .join(' ')
    .toLowerCase()
    .includes(query);
}

function matchesSession(session, query) {
  if (!query) return true;
  return [
    session.title,
    session.cwd,
    session.workspace,
    session.firstPrompt,
    session.id,
    session.source,
    session.sourceLabel,
    session.sourcePath,
  ]
    .filter(Boolean)
    .join(' ')
    .toLowerCase()
    .includes(query);
}

function matchesStatus(item) {
  if (state.statusFilter === 'stale') return itemStale(item);
  if (state.statusFilter === 'normal') return !itemStale(item);
  return true;
}

function renderRail() {
  const data = state.data;
  const payload = state.payload;
  const app = payload && payload.app;
  const roots = (payload && payload.config && payload.config.roots) || [];
  const sessionDirs = (payload && payload.config && payload.config.sessionDirs) || [];
  const trash = payload && payload.trash;
  const projects = (data && data.projects) || [];
  const stats = (data && data.stats) || {};
  const aiProjects = projects.filter((project) => project.isAI);
  const unclassified = projects.filter((project) => !project.isAI);
  const sumBytes = (items) => items.reduce((total, item) => total + (Number(item.bytes) || 0), 0);
  const items = [];

  $('#rootsCount').textContent = String(roots.length);
  const sessionDirsCount = $('#sessionDirsCount');
  if (sessionDirsCount) sessionDirsCount.textContent = String(sessionDirs.length);
  $('#railRoot').textContent = app
    ? `v${app.version} · ${app.portable ? '便携模式' : '本地模式'} · 可清理`
    : '可清理';
  $('#railRoot').title = app ? app.dataDir : '';

  if (state.view === 'sessions') {
    items.push(`<button type="button" class="ai-item is-active" data-session-nav="1" style="--ai-color:var(--accent)">
      <span class="ai-badge">SS</span>
      <span class="ai-copy">
        <span class="ai-name">全部会话</span>
        <span class="ai-meta">${formatNum(stats.sessionCount || 0)} 个会话 · ${esc(sessionSourceSummary(data ? data.sessions : []))}</span>
      </span>
      <span class="ai-size">${formatBytes(stats.sessionBytes || 0)}</span>
    </button>`);
  } else {
  items.push(aiItem('all', 'AW', '全部项目', `${formatNum(stats.projectCount || projects.length)} 个项目`, formatBytes(stats.totalBytes || 0)));
    items.push(aiItem('ai', 'AI', 'AI 相关', `${formatNum(aiProjects.length)} 个项目`, formatBytes(sumBytes(aiProjects))));
    items.push(aiItem('unclassified', '—', '未分类目录', `${formatNum(unclassified.length)} 个项目`, formatBytes(sumBytes(unclassified))));
    const tags = ((data && data.tags) || []).filter((tag) => tag.projects > 0);
    if (tags.length) {
      items.push('<div class="nav-divider">AI 标签</div>');
      for (const tag of tags) {
        const key = `tag:${tag.id}`;
        const active = state.category === key;
        items.push(`<button type="button" class="tag-item ${active ? 'is-active' : ''}" data-category="${esc(key)}" style="--tag-color:${esc(tagColor(tag.id))}" title="${esc(tag.label)}">
          <span class="tag-dot"></span>
          <span class="tag-name">${esc(tag.label)}</span>
          <span class="tag-count">${formatNum(tag.projects)}</span>
        </button>`);
      }
    }
  }
  $('#railNav').innerHTML = items.join('');
  $('#railLabel').textContent = state.view === 'sessions' ? '会话索引' : '空间分类';
  const trashCount = $('#trashCount');
  if (trashCount) trashCount.textContent = String((trash && trash.count) || 0);
}

function aiItem(category, badge, name, meta, size) {
  const active = state.view === 'projects' && state.category === category;
  return `<button type="button" class="ai-item ${active ? 'is-active' : ''}" data-category="${esc(category)}" style="--ai-color:var(--accent)">
    <span class="ai-badge">${esc(badge)}</span>
    <span class="ai-copy">
      <span class="ai-name">${esc(name)}</span>
      <span class="ai-meta">${esc(meta)}</span>
    </span>
    <span class="ai-size">${esc(size)}</span>
  </button>`;
}

function renderHero() {
  const data = state.data;
  const payload = state.payload;
  const stats = (data && data.stats) || {};
  const scan = (payload && payload.scan) || { state: 'idle' };
  const roots = (payload && payload.config && payload.config.roots) || [];
  const projects = (data && data.projects) || [];
  const sessions = (data && data.sessions) || [];
  const title = state.view === 'sessions' ? '本地会话' : categoryLabel();
  const kicker = '本地空间索引 · 可清理';
  let sub = '尚未扫描本地目录。选择扫描目录后开始扫描；扫描只读取项目标记与文件信息，删除需手动确认。';
  let cards = [];

  if (data) {
    if (state.view === 'sessions') {
      const staleCount = sessions.filter((session) => isStaleTs(session.lastActive)).length;
      const workspaces = new Set(sessions.map((session) => session.workspace || '未登记工作区')).size;
      sub = `自动检测与自定义会话目录（只读） · 最近扫描 ${formatDate(data.generatedAt)}`;
      cards = [
        { label: '会话总数', value: formatNum(stats.sessionCount || sessions.length), sub: sessionSourceSummary(sessions) },
        { label: '占用空间', value: formatBytes(stats.sessionBytes || 0), sub: '本地会话文件' },
        { label: '闲置会话', value: formatNum(staleCount), sub: `阈值 ${state.days} 天`, warn: staleCount > 0 },
        { label: '工作区', value: formatNum(workspaces), sub: '按会话工作目录统计' },
      ];
    } else if (state.category === 'all') {
      const staleCount = projects.filter((project) => isStaleTs(project.lastChange)).length;
      sub = `已扫描 ${formatNum(roots.length)} 个目录 · 共 ${formatNum(projects.length)} 个项目 · 最近扫描 ${formatDate(data.generatedAt)}`;
      cards = [
        { label: '项目总数', value: formatNum(stats.projectCount || projects.length), sub: `已扫描 ${formatNum(roots.length)} 个目录` },
        { label: 'AI 相关', value: formatNum(stats.aiCount || 0), sub: `未分类 ${formatNum(stats.unclassifiedCount || 0)} 个` },
        { label: '占用空间', value: formatBytes(stats.totalBytes || 0), sub: `${formatNum(stats.totalFiles || 0)} 个文件` },
        { label: '闲置项目', value: formatNum(staleCount), sub: `阈值 ${state.days} 天`, warn: staleCount > 0 },
      ];
    } else {
      const base = categoryProjects();
      const staleCount = base.filter((project) => isStaleTs(project.lastChange)).length;
      const bytes = base.reduce((total, project) => total + (Number(project.bytes) || 0), 0);
      const files = base.reduce((total, project) => total + (Number(project.files) || 0), 0);
      sub = `${categoryLabel()} · 最近扫描 ${formatDate(data.generatedAt)}`;
      cards = [
        { label: '当前分类', value: formatNum(base.length), sub: categoryLabel() },
        { label: '占用空间', value: formatBytes(bytes), sub: `${formatNum(files)} 个文件` },
        { label: '闲置项目', value: formatNum(staleCount), sub: `阈值 ${state.days} 天`, warn: staleCount > 0 },
        { label: '扫描目录', value: formatNum(roots.length), sub: `共 ${formatNum(projects.length)} 个项目` },
      ];
    }
  } else if (scan.state === 'scanning') {
    sub = '正在扫描所选目录，完成后会自动显示项目列表。';
  }

  const statsHtml = cards
    .map(
      (card) => `<div class="stat">
        <div class="stat-label">${esc(card.label)}</div>
        <div class="stat-value ${card.warn ? 'is-warn' : ''}">${esc(card.value)}</div>
        <div class="stat-sub" title="${esc(card.sub)}">${esc(card.sub)}</div>
      </div>`,
    )
    .join('');

  const gauge = gaugeReading();
  const targetPercent = Math.max(0, Math.min(100, Number(gauge.percent) || 0));
  const startPercent = Math.max(0, Math.min(100, Number(state.gaugePercent) || 0));
  const targetAngle = -90 + (targetPercent / 100) * 180;
  const startAngle = -90 + (startPercent / 100) * 180;
  const gaugeHtml = `<div class="stat gauge-tile tone-${esc(gauge.tone || 'ok')}" role="group" aria-label="${esc(gauge.label)} ${Math.round(targetPercent)}%">
      <div class="stat-label">${esc(gauge.label)}</div>
      <svg class="gauge-svg" viewBox="0 0 180 96" role="img" aria-label="${esc(gauge.label)} ${Math.round(targetPercent)}%">
        <path class="gauge-track" d="M 28 86 A 62 62 0 0 1 152 86"></path>
        <path class="gauge-fill" id="gaugeArc" pathLength="100" d="M 28 86 A 62 62 0 0 1 152 86" style="stroke-dasharray:${startPercent.toFixed(1)} 100"></path>
        <g class="gauge-needle" id="gaugeNeedle" style="transform:rotate(${startAngle.toFixed(1)}deg)">
          <line x1="90" y1="86" x2="90" y2="39"></line>
        </g>
        <circle class="gauge-hub" cx="90" cy="86" r="5"></circle>
      </svg>
      <div class="gauge-value" id="gaugeValue">${Math.round(targetPercent)}<span>%</span></div>
      <div class="stat-sub gauge-sub" title="${esc(gauge.sub)}">${esc(gauge.sub)}</div>
    </div>`;

  $('#hero').innerHTML = `<div class="hero-copy">
      <div class="hero-kicker">${esc(kicker)}</div>
      <h1 class="hero-title">${esc(title)}</h1>
      <p class="hero-sub">${esc(sub)}</p>
    </div>
    <div class="hero-art" aria-hidden="true">
      <div class="hero-art-track">
        <img src="/assets/ai-girls-strip-small.webp" alt="" width="720" height="165" decoding="async" draggable="false">
        <img src="/assets/ai-girls-strip-small.webp" alt="" width="720" height="165" decoding="async" draggable="false">
      </div>
    </div>
    <div class="hero-stats">${gaugeHtml}${statsHtml}</div>`;
  state.gaugePercent = targetPercent;
  if (Math.abs(targetPercent - startPercent) > 0.01) {
    requestAnimationFrame(() => {
      requestAnimationFrame(() => {
        const needle = document.getElementById('gaugeNeedle');
        const arc = document.getElementById('gaugeArc');
        if (needle) needle.style.transform = `rotate(${targetAngle.toFixed(1)}deg)`;
        if (arc) arc.style.strokeDasharray = `${targetPercent.toFixed(1)} 100`;
      });
    });
  }
  $('#crumbCurrent').textContent = title;
}

function renderZoneStrip() {
  const element = $('#zoneStrip');
  const data = state.data;
  if (!data || state.view === 'sessions') {
    element.hidden = true;
    element.innerHTML = '';
    return;
  }
  const roots = data.roots || [];
  if (!roots.length) {
    element.hidden = true;
    element.innerHTML = '';
    return;
  }
  element.hidden = false;
  element.style.gridTemplateColumns = 'repeat(auto-fit, minmax(190px, 1fr))';
  const maxBytes = Math.max(1, ...roots.map((root) => root.bytes || 0));
  element.innerHTML = roots
    .map((root) => {
      const percent = root.bytes ? Math.max(2, Math.round((root.bytes / maxBytes) * 100)) : 0;
      const label = pathLabel(root.path);
      return `<button type="button" class="zone-card" data-roots-edit="1" style="--ai-color:${root.exists ? 'var(--accent)' : 'var(--muted)'}" title="${esc(root.path)}">
        <span class="zone-top">
          <span class="zone-name"><span class="zone-dot"></span>${esc(label)}</span>
          <span class="zone-adapter">${root.exists ? '扫描目录' : '目录不存在'}</span>
        </span>
        <span class="zone-size">${formatBytes(root.bytes || 0)}</span>
        <span class="zone-meta">${formatNum(root.projectCount || 0)} 个项目 · ${formatNum(root.files || 0)} 个文件</span>
        <span class="zone-bar"><i style="width:${percent}%"></i></span>
      </button>`;
    })
    .join('');
}

function renderScanBanner() {
  const element = $('#scanBanner');
  const scan = (state.payload && state.payload.scan) || { state: 'idle' };
  const button = $('#scanBtn');
  const label = $('#scanBtnLabel');
  const scanning = scan.state === 'scanning';
  if (button) {
    button.disabled = false;
    button.title = scanning ? '取消当前扫描' : '重新扫描已配置的目录';
    if (label) label.textContent = scanning ? '取消' : '扫描';
  }
  if (scanning) {
    element.className = 'scan-banner';
    element.hidden = false;
    const phase = PHASE_LABELS[scan.phase] || scan.phase || '扫描中';
    const meta = [
      scan.current ? `当前：${scan.current}` : '',
      `目录 ${formatNum(scan.rootsDone || 0)}/${formatNum(scan.rootsTotal || 0)}`,
      `项目 ${formatNum(scan.projectsFound || 0)}`,
      `${formatNum(scan.filesScanned || 0)} 文件 · ${formatBytes(scan.bytesScanned || 0)}`,
    ].filter(Boolean).join(' · ');
    element.innerHTML = `<div class="scan-spinner" aria-hidden="true"></div>
      <div class="scan-copy"><strong>正在扫描 · ${esc(phase)}</strong><span class="scan-meta" title="${esc(meta)}">${esc(meta)}</span></div>
      <button type="button" class="btn" id="scanCancelBtn">取消扫描</button>`;
    return;
  }
  if (scan.state === 'error') {
    element.className = 'scan-banner is-error';
    element.hidden = false;
    element.innerHTML = `<div class="scan-copy"><strong>扫描未完成</strong><span class="scan-meta" title="${esc(scan.error || '')}">${esc(scan.error || '未知错误')}</span></div>
      <button type="button" class="btn" id="scanRetryBtn">重新扫描</button>`;
    return;
  }
  if (scan.state === 'cancelled') {
    element.className = 'scan-banner is-cancelled';
    element.hidden = false;
    element.innerHTML = `<div class="scan-copy"><strong>扫描已取消</strong><span class="scan-meta">已保留上次结果（如有）</span></div>
      <button type="button" class="btn" id="scanRetryBtn">重新扫描</button>`;
    return;
  }
  element.hidden = true;
  element.className = 'scan-banner';
  element.innerHTML = '';
}

function renderRefreshFab() {
  const button = $('#fabRefresh');
  if (!button) return;
  const payload = state.payload;
  const scanning = Boolean(payload && payload.scan && payload.scan.state === 'scanning');
  button.disabled = !payload || scanning;
  button.classList.toggle('is-scanning', scanning);
  button.title = scanning ? '正在扫描…' : '重新扫描当前目录';
  button.setAttribute('aria-label', scanning ? '正在扫描' : '刷新扫描');
  button.setAttribute('aria-busy', scanning ? 'true' : 'false');
}

function renderContent() {
  hideProjectTooltip();
  const data = state.data;
  const toolbar = $('#toolbar');
  const notice = $('#notice');
  const head = $('#tableHead');
  const rows = $('#rows');
  const empty = $('#emptyState');
  if (notice) {
    notice.hidden = true;
    notice.innerHTML = '';
  }

  if (!data) {
    toolbar.hidden = true;
    head.hidden = true;
    head.innerHTML = '';
    rows.innerHTML = '';
    renderEmpty();
    return;
  }
  toolbar.hidden = false;
  const baseItems = state.view === 'projects' ? categoryProjects() : (data.sessions || []);
  const query = state.search.trim().toLowerCase();
  const items = baseItems.filter((item) => {
    const matchesQuery = state.view === 'projects' ? matchesProject(item, query) : matchesSession(item, query);
    return matchesQuery && matchesStatus(item);
  });
  items.sort((left, right) => {
    if (state.sort === 'name') {
      const a = state.view === 'projects' ? left.name : left.title;
      const b = state.view === 'projects' ? right.name : right.title;
      return String(a || '').localeCompare(String(b || ''), 'zh-CN');
    }
    if (state.sort === 'size') return (Number(right.bytes) || 0) - (Number(left.bytes) || 0);
    const timeKey = state.view === 'projects' ? 'lastChange' : 'lastActive';
    return (Number(right[timeKey]) || 0) - (Number(left[timeKey]) || 0);
  });
  renderToolbar(baseItems, items);

  if (!items.length) {
    head.hidden = true;
    head.innerHTML = '';
    rows.innerHTML = '';
    renderEmpty();
    return;
  }
  empty.hidden = true;
  empty.innerHTML = '';
  head.hidden = false;
  if (state.view === 'projects') {
    head.className = 'table-head project-grid';
    head.innerHTML = `<div>项目</div><div class="col-secondary">分类</div><div class="col-third">路径</div><div class="col-fourth">大小</div><div class="col-activity">最近活动</div><div class="col-arrow"></div>`;
    rows.innerHTML = renderProjectRows(items);
  } else {
    head.className = 'table-head session-grid';
    head.innerHTML = `<div>会话</div><div class="col-secondary">工作区</div><div class="col-third">人类消息</div><div class="col-fourth">大小</div><div class="col-activity">最近活动</div><div class="col-arrow"></div>`;
    rows.innerHTML = renderSessionRows(items);
  }
}

function renderToolbar(baseItems, items) {
  const chipsElement = $('#statusChips');
  const staleCount = baseItems.filter((item) => itemStale(item)).length;
  const options = [
    { id: 'all', label: '全部', count: baseItems.length },
    { id: 'normal', label: '正常', count: baseItems.length - staleCount },
    { id: 'stale', label: '闲置', count: staleCount },
  ];
  if (!options.some((option) => option.id === state.statusFilter)) state.statusFilter = 'all';
  chipsElement.innerHTML = options
    .map(
      (option) => `<button type="button" class="chip ${state.statusFilter === option.id ? 'is-active' : ''}" data-status="${esc(option.id)}">
        ${esc(option.label)}<span class="chip-count">${formatNum(option.count)}</span>
      </button>`,
    )
    .join('');
  const daySelect = $('#daySelect');
  if (daySelect) daySelect.value = String(state.days);
  const sortSelect = $('#sortSelect');
  if (sortSelect) sortSelect.value = state.sort;
  const label = state.view === 'projects' ? '项目' : '会话';
  const unit = state.view === 'projects' ? '项' : '条';
  const filtered = state.search.trim() !== '' || state.statusFilter !== 'all';
  $('#resultCount').textContent =
    filtered && items.length !== baseItems.length
      ? `${label} ${formatNum(items.length)} ${unit} / 共 ${formatNum(baseItems.length)} ${unit}`
      : `共 ${formatNum(items.length)} ${unit}`;
}

function activityHtml(item, timeKey) {
  const timestamp = item[timeKey];
  const stale = isStaleTs(timestamp);
  const days = idleDays(timestamp);
  return `<div class="activity-main ${stale ? 'is-stale' : ''}" title="${esc(formatDate(timestamp))}"><span class="activity-dot" aria-hidden="true"></span>${esc(relativeTime(timestamp))}</div>
    ${stale ? `<div class="activity-sub is-stale">闲置 ${formatNum(days)} 天</div>` : ''}`;
}

function projectById(id) {
  return ((state.data && state.data.projects) || []).find((project) => project.id === id) || null;
}

function clearProjectTooltipTimer() {
  if (state.tooltipTimer) {
    window.clearTimeout(state.tooltipTimer);
    state.tooltipTimer = null;
  }
}

function hideProjectTooltip() {
  clearProjectTooltipTimer();
  state.tooltipProjectId = null;
  const tooltip = $('#projectTooltip');
  if (tooltip) tooltip.hidden = true;
}

function moveProjectTooltip(x, y) {
  const tooltip = $('#projectTooltip');
  if (!tooltip || tooltip.hidden) return;
  const margin = 12;
  const gap = 14;
  const rect = tooltip.getBoundingClientRect();
  let left = x + gap;
  if (left + rect.width > window.innerWidth - margin) left = x - rect.width - gap;
  left = Math.max(margin, Math.min(left, window.innerWidth - rect.width - margin));
  let top = y + gap;
  if (top + rect.height > window.innerHeight - margin) top = y - rect.height - gap;
  top = Math.max(margin, top);
  tooltip.style.left = `${left}px`;
  tooltip.style.top = `${top}px`;
}

function showProjectTooltip(project, x, y) {
  const tooltip = $('#projectTooltip');
  if (!tooltip) return;
  if (!project || !project.description) {
    hideProjectTooltip();
    return;
  }
  tooltip.innerHTML = `<strong>${esc(project.name)}</strong><span>${esc(project.description)}</span>`;
  tooltip.hidden = false;
  moveProjectTooltip(x, y);
}

function scheduleProjectTooltip(project, x, y) {
  if (!project || !project.description) {
    hideProjectTooltip();
    return;
  }
  const tooltip = $('#projectTooltip');
  if (!tooltip) return;
  state.tooltipX = x;
  state.tooltipY = y;
  if (state.tooltipProjectId === project.id) {
    if (!tooltip.hidden) moveProjectTooltip(x, y);
    return;
  }
  clearProjectTooltipTimer();
  state.tooltipProjectId = project.id;
  tooltip.hidden = true;
  state.tooltipTimer = window.setTimeout(() => {
    state.tooltipTimer = null;
    if (state.tooltipProjectId !== project.id) return;
    const current = projectById(project.id);
    if (!current || !current.description) return;
    showProjectTooltip(current, state.tooltipX, state.tooltipY);
  }, 250);
}

function renderProjectRows(projects) {
  return projects
    .map((project) => {
      const badges = aiBadges(project.aiTags);
      const markers = (project.markers || []).slice(0, 3).join(' · ');
      const subline = markers || (project.isGit ? 'Git 仓库' : '项目目录');
      const scanning = Boolean(state.payload && state.payload.scan && state.payload.scan.state === 'scanning');
      const isLocked = Boolean(project.manualLocked);
      const isProtected = Boolean(project.protected);
      const lockTitle = isProtected
        ? '受保护项目始终锁定'
        : scanning
          ? '扫描进行中，无法修改锁定状态'
          : isLocked
            ? '解锁项目'
            : '锁定项目';
      const tagCell = project.isAI
        ? `<div class="ai-tags">${badges || `<span class="ai-tag" style="--ai-color:${esc(tagColor('ai-generic'))}">AI</span>`}</div>`
        : '<span class="micro-tag">未分类</span>';
      return `<div class="table-row project-grid ${isLocked ? 'is-locked' : ''}" tabindex="0" data-project-id="${esc(project.id)}" aria-label="${esc(project.name)} 详情">
        <div class="col-main">
          <div class="main-line"><span class="item-title" title="${esc(project.name)}">${esc(project.name)}</span>${isProtected ? '<span class="micro-tag lock-text">受保护</span>' : isLocked ? '<span class="micro-tag lock-text">已锁定</span>' : ''}</div>
          <div class="item-sub" title="${esc(subline)}">${esc(subline)}${project.scanErrors ? ` · ${formatNum(project.scanErrors)} 个读取错误` : ''}</div>
        </div>
        <div class="col-secondary">${tagCell}</div>
        <div class="col-third">
          <div class="loc-main" title="${esc(project.path)}">${esc(shortPath(project.path))}</div>
          <div class="loc-sub" title="${esc(project.root)}">${esc(pathLabel(project.root))}</div>
        </div>
        <div class="col-fourth">
          <div class="num-main">${formatBytes(project.bytes)}</div>
          <div class="num-sub">${formatNum(project.files)} 文件</div>
        </div>
        <div class="col-activity">${activityHtml(project, 'lastChange')}</div>
        <div class="col-arrow row-actions">
          <button type="button" class="lock-btn" data-lock-project="${esc(project.id)}" aria-label="${esc(lockTitle)}" title="${esc(lockTitle)}" ${isProtected || scanning ? 'disabled' : ''}>${project.locked ? LOCK_SVG : UNLOCK_SVG}</button>
          <span class="row-chevron" aria-hidden="true">›</span>
        </div>
      </div>`;
    })
    .join('');
}

function renderSessionRows(sessions) {
  return sessions
    .map(
      (session) => `<div class="table-row session-grid" role="button" tabindex="0" data-session-id="${esc(session.id)}" aria-label="${esc(session.title)} 详情">
        <div class="col-main">
          <div class="main-line"><span class="item-title" title="${esc(session.title)}">${esc(session.title)}</span><span class="micro-tag session-source-tag">${esc(session.sourceLabel || '本地会话')}</span></div>
          <div class="item-sub" title="${esc(session.firstPrompt || '')}">${esc(session.firstPrompt || '无首条消息')}${session.parseError ? ' · 解析异常' : ''}</div>
        </div>
        <div class="col-secondary">
          <div class="loc-main">${esc(pathLabel(session.workspace) || session.workspace || '未登记工作区')}</div>
          <div class="loc-sub" title="${esc(session.cwd || '')}">${esc(shortPath(session.cwd))}</div>
        </div>
        <div class="col-third">
          <div class="num-main">${formatNum(session.humanMessages)}</div>
          <div class="num-sub">共 ${formatNum(session.messages)} 条</div>
        </div>
        <div class="col-fourth"><div class="num-main">${formatBytes(session.bytes)}</div></div>
        <div class="col-activity">${activityHtml(session, 'lastActive')}</div>
        <div class="col-arrow" aria-hidden="true">›</div>
      </div>`,
    )
    .join('');
}

function renderEmpty() {
  const element = $('#emptyState');
  const data = state.data;
  const scan = (state.payload && state.payload.scan) || { state: 'idle' };
  const filtered = state.search.trim() !== '' || state.statusFilter !== 'all';
  let title = '没有匹配的结果';
  let description = '试试清除搜索词或筛选条件。';
  let action = '<button type="button" class="btn" data-clear-filters>清除筛选</button>';

  if (!data) {
    if (scan.state === 'scanning') {
      title = '正在扫描本地目录';
      description = '扫描完成后会自动更新项目列表。';
      action = '';
    } else {
      title = '还没有扫描数据';
      description = '选择要扫描的本地目录，程序只读取项目标记与文件大小。';
      action = '<button type="button" class="btn primary" data-open-roots>选择扫描目录</button>';
    }
  } else if (state.view === 'sessions') {
    if (!filtered && !(data.sessions || []).length) {
      title = '暂无本地会话';
      description = '自动检测与自定义会话目录中都没有发现可读会话。程序支持 DSH、WorkBuddy 以及包含 JSONL/NDJSON 文件的会话目录。';
      action = '<div class="action-bar" style="justify-content:center"><button type="button" class="btn" data-session-dirs-edit>配置会话目录</button><button type="button" class="btn" data-view-switch="projects">查看项目</button></div>';
    }
  } else if (!filtered) {
    if (state.category !== 'all' && !categoryProjects().length) {
      title = '这个分类下暂无项目';
      description = '可以切换左侧分类，或更改扫描目录后重新扫描。';
      action = '<button type="button" class="btn" data-clear-filters>查看全部项目</button>';
    } else if (!(data.projects || []).length) {
      title = '没有发现本地 AI 项目';
      description = '所选目录中没有识别到项目标记（.git、package.json、AGENTS.md 等）。可以增加扫描目录后重试。';
      action = '<button type="button" class="btn primary" data-open-roots>更改扫描目录</button>';
    }
  } else if (state.search.trim()) {
    description = `没有匹配「${state.search.trim()}」的结果。试试清除搜索词或筛选条件。`;
  }

  element.innerHTML = `<div class="empty-icon" aria-hidden="true">◌</div><h3>${esc(title)}</h3><p>${esc(description)}</p>${action}`;
  element.hidden = false;
}

function renderFooter() {
  const element = $('#pageFoot');
  if (!element) return;
  const data = state.data;
  const app = state.payload && state.payload.app;
  const parts = ['本地扫描', '删除需确认', '默认移入回收站'];
  if (data) parts.push(`最近扫描 ${formatDate(data.generatedAt)}`);
  if (app) parts.push(`${app.name} v${app.version}${app.portable ? ' 便携版' : ''}`);
  element.textContent = parts.join(' · ');
  element.title = app ? app.dataDir : '';
}

function renderAll() {
  if (!state.payload) return;
  hideProjectTooltip();
  document.querySelectorAll('#viewSwitch [data-view]').forEach((button) => {
    const active = button.dataset.view === state.view;
    button.classList.toggle('is-active', active);
    button.setAttribute('aria-selected', active ? 'true' : 'false');
  });
  renderScanBanner();
  renderRefreshFab();
  renderRail();
  renderHero();
  renderZoneStrip();
  renderContent();
  renderFooter();
  renderDrawer();
}

function openDrawer(type, id) {
  if (!state.data) return;
  hideProjectTooltip();
  state.lastFocus = document.activeElement;
  state.drawer = { type, id };
  renderDrawer();
  const closeButton = $('#drawerClose');
  if (closeButton) closeButton.focus();
}

function closeDrawer() {
  state.drawer = null;
  renderDrawer();
  if (state.lastFocus && typeof state.lastFocus.focus === 'function') {
    try {
      state.lastFocus.focus();
    } catch {
      // ignore
    }
  }
  state.lastFocus = null;
}

function renderDrawer() {
  const drawer = $('#drawer');
  const backdrop = $('#drawerBackdrop');
  if (!drawer || !backdrop) return;
  if (!state.drawer || (state.drawer.type !== 'trash' && !state.data)) {
    drawer.hidden = true;
    drawer.setAttribute('aria-hidden', 'true');
    backdrop.hidden = true;
    document.body.classList.remove('has-drawer');
    return;
  }
  if (state.drawer.type === 'trash') {
    $('#drawerKicker').textContent = '回收站';
    $('#drawerTitle').textContent = '已删除项目';
    $('#drawerBody').innerHTML = trashDrawerHtml();
    drawer.hidden = false;
    backdrop.hidden = false;
    drawer.setAttribute('aria-hidden', 'false');
    document.body.classList.add('has-drawer');
    return;
  }
  let item = null;
  if (state.drawer.type === 'project') {
    item = (state.data.projects || []).find((project) => project.id === state.drawer.id);
  } else {
    item = (state.data.sessions || []).find((session) => session.id === state.drawer.id);
  }
  if (!item) {
    state.drawer = null;
    drawer.hidden = true;
    drawer.setAttribute('aria-hidden', 'true');
    backdrop.hidden = true;
    document.body.classList.remove('has-drawer');
    return;
  }
  const isProject = state.drawer.type === 'project';
  $('#drawerKicker').textContent = isProject ? '项目详情' : '会话详情';
  $('#drawerTitle').textContent = isProject ? item.name : item.title;
  $('#drawerBody').innerHTML = isProject ? projectDrawerHtml(item) : sessionDrawerHtml(item);
  drawer.hidden = false;
  backdrop.hidden = false;
  drawer.setAttribute('aria-hidden', 'false');
  document.body.classList.add('has-drawer');
}

function projectDrawerHtml(project) {
  const days = idleDays(project.lastChange);
  const stale = isStaleTs(project.lastChange);
  const scanning = Boolean(state.payload && state.payload.scan && state.payload.scan.state === 'scanning');
  const badges = [
    project.isAI ? '<span class="pill tone-active">AI 项目</span>' : '<span class="pill">未分类</span>',
    stale ? `<span class="pill stale">闲置 ${formatNum(days)} 天</span>` : '',
    project.protected ? '<span class="pill stale">受保护</span>' : '',
    project.manualLocked ? '<span class="pill lock">已锁定</span>' : '',
    project.isGit ? '<span class="micro-tag">Git 仓库</span>' : '',
  ].filter(Boolean).join('');
  const tags = aiBadges(project.aiTags);
  const reasonList = (project.reasons || []).length
    ? `<ul class="reason-list">${project.reasons.map((reason) => `<li>${esc(reason)}</li>`).join('')}</ul>`
    : '<p class="muted">没有识别到 AI 标记。</p>';
  const markers = (project.markers || []).length
    ? `<div class="ai-tags">${project.markers.map((marker) => `<span class="micro-tag">${esc(marker)}</span>`).join('')}</div>`
    : '<p class="muted">没有项目标记。</p>';
  const reasons = project.protectedReasons || [];
  const cleanupSection = `<section class="drawer-section">
      <h3>清理项目</h3>
      <div class="action-bar">
        <button type="button" class="btn" data-lock-project="${esc(project.id)}" ${project.protected || scanning ? 'disabled' : ''}>${project.protected ? '受保护锁定' : project.manualLocked ? '解锁项目' : '锁定项目'}</button>
        <button type="button" class="btn danger" data-delete-project="${esc(project.id)}" ${project.deletable ? '' : 'disabled'}>删除项目</button>
      </div>
      ${
        project.manualLocked
          ? '<p class="lock-note">项目已锁定，解锁后才能删除。</p>'
          : project.protected
            ? `<p class="lock-note">受保护，不能删除：${esc(reasons.join('、') || '系统保护路径')}</p>`
            : project.deletable
              ? '<p class="action-hint">删除前需输入完整项目名确认；默认移入回收站，可随时还原。</p>'
              : '<p class="lock-note">扫描进行中，暂时不能删除。</p>'
      }
    </section>`;

  return `<div class="drawer-badges">${badges}</div>
    ${tags ? `<div class="ai-tags">${tags}</div>` : ''}
    ${project.description ? `<section class="drawer-section"><h3>项目简介</h3><p class="drawer-description">${esc(project.description)}</p></section>` : ''}
    <section class="drawer-section">
      <h3>识别信息</h3>
      <p class="drawer-text">${esc(project.aiLabel || '未分类目录')}</p>
      ${reasonList}
    </section>
    <section class="drawer-section">
      <h3>路径</h3>
      <div class="path-row">
        <div class="path-code">
          <code>${esc(project.path || '—')}</code>
          ${project.path ? `<button type="button" class="copy-btn" data-copy="${esc(project.path)}">复制</button>` : ''}
        </div>
        <div class="path-meta">扫描目录：${esc(project.root || '—')}</div>
      </div>
    </section>
    <section class="drawer-section">
      <h3>空间信息</h3>
      <div class="kv-grid">
        <div class="kv-item"><div class="kv-label">大小</div><div class="kv-value">${formatBytes(project.bytes)} · ${formatNum(project.files)} 文件</div></div>
        <div class="kv-item"><div class="kv-label">最近活动</div><div class="kv-value">${project.lastChange ? `${formatDate(project.lastChange)} · ${relativeTime(project.lastChange)}` : '—'}</div></div>
        <div class="kv-item"><div class="kv-label">类型</div><div class="kv-value">${project.isGit ? 'Git 仓库' : '项目目录'}</div></div>
        <div class="kv-item"><div class="kv-label">闲置状态</div><div class="kv-value">${stale ? `已闲置 ${formatNum(days)} 天` : `正常（${formatNum(days)} 天）`}</div></div>
      </div>
    </section>
    <section class="drawer-section">
      <h3>项目标记 <span class="section-count">${formatNum((project.markers || []).length)}</span></h3>
      ${markers}
    </section>
    ${cleanupSection}
    ${project.scanErrors ? `<section class="drawer-section"><h3>扫描提示</h3><p class="drawer-text error-text">读取过程中遇到 ${formatNum(project.scanErrors)} 个错误，结果可能不完整。</p></section>` : ''}`;
}

function sessionDrawerHtml(session) {
  const stale = isStaleTs(session.lastActive);
  const days = idleDays(session.lastActive);
  const badges = [
    `<span class="pill">${esc(session.sourceLabel || '本地会话')}</span>`,
    stale ? `<span class="pill stale">闲置 ${formatNum(days)} 天</span>` : '<span class="pill tone-active">近期活动</span>',
    session.parseError ? '<span class="pill stale">解析异常</span>' : '',
  ].filter(Boolean).join('');
  return `<div class="drawer-badges">${badges}</div>
    ${session.firstPrompt ? `<section class="drawer-section"><h3>首条用户消息</h3><blockquote class="quote">${esc(session.firstPrompt)}</blockquote></section>` : ''}
    <section class="drawer-section">
      <h3>会话信息</h3>
      <div class="kv-grid">
        <div class="kv-item"><div class="kv-label">人类消息</div><div class="kv-value">${formatNum(session.humanMessages)} 条</div></div>
        <div class="kv-item"><div class="kv-label">消息总数</div><div class="kv-value">${formatNum(session.messages)} 条</div></div>
        <div class="kv-item"><div class="kv-label">会话大小</div><div class="kv-value">${formatBytes(session.bytes)}</div></div>
        <div class="kv-item"><div class="kv-label">创建时间</div><div class="kv-value">${formatDate(session.createdAt)}</div></div>
        <div class="kv-item"><div class="kv-label">最近活动</div><div class="kv-value">${formatDate(session.lastActive)}</div></div>
        <div class="kv-item"><div class="kv-label">闲置天数</div><div class="kv-value">${formatNum(days)} 天</div></div>
      </div>
    </section>
    <section class="drawer-section">
      <h3>工作区</h3>
      <div class="path-row">
        <div class="path-code">
          <code>${esc(session.cwd || session.workspace || '—')}</code>
          ${(session.cwd || session.workspace) ? `<button type="button" class="copy-btn" data-copy="${esc(session.cwd || session.workspace)}">复制</button>` : ''}
        </div>
        <div class="path-meta">${esc(session.workspace || '未登记工作区')}</div>
      </div>
    </section>
    <section class="drawer-section">
      <h3>来源</h3>
      <div class="kv-grid">
        <div class="kv-item"><div class="kv-label">会话库</div><div class="kv-value">${esc(session.sourceLabel || '—')}</div></div>
        <div class="kv-item"><div class="kv-label">来源类型</div><div class="kv-value">${esc(sessionSourceKindLabel(session.source || ''))}</div></div>
      </div>
      ${
        session.sourcePath
          ? `<div class="path-row" style="margin-top:10px">
              <div class="path-code">
                <code>${esc(session.sourcePath)}</code>
                <button type="button" class="copy-btn" data-copy="${esc(session.sourcePath)}">复制</button>
              </div>
            </div>`
          : ''
      }
    </section>
    <section class="drawer-section">
      <h3>会话标识</h3>
      <div class="path-row">
        <div class="path-code">
          <code>${esc(session.id)}</code>
          <button type="button" class="copy-btn" data-copy="${esc(session.id)}">复制</button>
        </div>
      </div>
    </section>
    ${session.parseError ? `<section class="drawer-section"><h3>解析异常</h3><p class="drawer-text error-text">${esc(session.parseError)}</p></section>` : ''}`;
}

function trashDrawerHtml() {
  if (state.trashLoading && !state.trash) {
    return '<div class="empty trash-empty-card"><div class="empty-icon" aria-hidden="true">◌</div><h3>正在读取回收站…</h3></div>';
  }
  if (state.trashError) {
    return `<div class="form-error">${esc(state.trashError)}</div>
      <div class="action-bar" style="margin-top:12px"><button type="button" class="btn" data-trash-refresh>重试</button></div>`;
  }
  const entries = (state.trash && state.trash.entries) || [];
  if (!entries.length) {
    return `<div class="empty trash-empty-card"><div class="empty-icon" aria-hidden="true">◌</div><h3>回收站为空</h3><p>从项目详情里删除的项目会先进入这里，可以还原到原位置。</p></div>`;
  }
  const rows = entries
    .map(
      (entry) => `<div class="trash-row">
        <div class="trash-main">
          <div class="main-line"><span class="item-title">${esc(entry.name)}</span></div>
          <div class="item-sub trash-entry-path" title="${esc(entry.originalPath)}">原位置：${esc(entry.originalPath)}</div>
          <div class="item-sub">删除于 ${esc(formatDate(entry.deletedAt))} · ${formatBytes(entry.bytes)} · ${formatNum(entry.files)} 文件</div>
        </div>
        <div class="action-bar">
          <button type="button" class="btn" data-trash-restore="${esc(entry.id)}" ${state.trashBusy ? 'disabled' : ''}>还原</button>
          <button type="button" class="btn danger" data-trash-delete="${esc(entry.id)}" ${state.trashBusy ? 'disabled' : ''}>永久删除</button>
        </div>
      </div>`,
    )
    .join('');
  return `<div class="trash-head-actions"><button type="button" class="btn danger" id="trashEmptyBtn" ${state.trashBusy ? 'disabled' : ''}>清空回收站</button></div>
    <div class="trash-list">${rows}</div>
    <p class="action-hint">还原会恢复到原位置；如果原位置已有同名目录，会拒绝还原。</p>`;
}

function openTrashDrawer() {
  state.lastFocus = document.activeElement;
  state.drawer = { type: 'trash' };
  state.trash = null;
  state.trashError = '';
  renderDrawer();
  const closeButton = $('#drawerClose');
  if (closeButton) closeButton.focus();
  fetchTrash();
}

function modalProject() {
  if (!state.modal || state.modal.kind !== 'delete-project' || !state.data) return null;
  return (state.data.projects || []).find((project) => project.id === state.modal.projectId) || null;
}

function modalTrashEntry() {
  if (!state.modal || state.modal.kind !== 'delete-trash' || !state.trash) return null;
  return (state.trash.entries || []).find((entry) => entry.id === state.modal.entryId) || null;
}

function openDeleteProjectModal(projectId) {
  const project = state.data ? (state.data.projects || []).find((item) => item.id === projectId) : null;
  if (!project) return;
  if (!project.deletable) {
    showToast(project.protected ? '受保护项目不能删除' : '扫描进行中，暂时不能删除', true);
    return;
  }
  state.modalLastFocus = document.activeElement;
  state.modal = { kind: 'delete-project', projectId, mode: 'trash' };
  state.modalConfirm = '';
  state.modalAck = false;
  state.modalError = '';
  state.modalBusy = false;
  renderModal();
  const input = $('#modalConfirmInput');
  if (input) input.focus();
}

function openTrashDeleteModal(entryId) {
  const entry = (state.trash && state.trash.entries || []).find((item) => item.id === entryId);
  if (!entry) return;
  state.modalLastFocus = document.activeElement;
  state.modal = { kind: 'delete-trash', entryId };
  state.modalConfirm = '';
  state.modalAck = false;
  state.modalError = '';
  state.modalBusy = false;
  renderModal();
  const input = $('#modalConfirmInput');
  if (input) input.focus();
}

function openEmptyTrashModal() {
  const entries = (state.trash && state.trash.entries) || [];
  if (!entries.length) return;
  state.modalLastFocus = document.activeElement;
  state.modal = { kind: 'empty-trash' };
  state.modalConfirm = '';
  state.modalAck = false;
  state.modalError = '';
  state.modalBusy = false;
  renderModal();
  const input = $('#modalConfirmInput');
  if (input) input.focus();
}

function closeModal() {
  state.modal = null;
  state.modalError = '';
  state.modalBusy = false;
  const modal = $('#actionModal');
  const backdrop = $('#modalBackdrop');
  if (modal) modal.hidden = true;
  if (backdrop) backdrop.hidden = true;
  document.body.classList.remove('has-modal');
  const last = state.modalLastFocus;
  state.modalLastFocus = null;
  if (last && typeof last.focus === 'function') {
    try {
      last.focus();
    } catch {
      // ignore detached focus targets
    }
  }
}

function renderModal() {
  const modal = $('#actionModal');
  const backdrop = $('#modalBackdrop');
  if (!modal || !backdrop) return;
  if (!state.modal) {
    modal.hidden = true;
    backdrop.hidden = true;
    document.body.classList.remove('has-modal');
    return;
  }
  let kicker = '';
  let title = '';
  let body = '';
  if (state.modal.kind === 'delete-project') {
    const project = modalProject();
    if (!project) {
      closeModal();
      return;
    }
    const permanent = state.modal.mode === 'permanent';
    kicker = '清理项目';
    title = '删除项目';
    body = `<div class="modal-summary">
        <div class="modal-summary-label">项目</div>
        <div class="modal-summary-title">${esc(project.name)}</div>
        <div class="path-row"><div class="path-code"><code>${esc(project.path || '—')}</code></div></div>
        <div class="path-meta">${formatBytes(project.bytes)} · ${formatNum(project.files)} 文件${project.lastChange ? ` · 最近活动 ${esc(formatDate(project.lastChange))}` : ''}</div>
      </div>
      <div class="form-group">
        <span class="field-label">删除方式</span>
        <div class="delete-mode-grid">
          <label class="mode-option ${state.modal.mode === 'trash' ? 'is-selected' : ''}">
            <input type="radio" name="deleteMode" value="trash" ${state.modal.mode === 'trash' ? 'checked' : ''}>
            <span><strong>移入回收站（推荐）</strong><small>目录会移动到回收站，可在本工具内还原。</small></span>
          </label>
          <label class="mode-option ${permanent ? 'is-selected' : ''}">
            <input type="radio" name="deleteMode" value="permanent" ${permanent ? 'checked' : ''}>
            <span><strong>永久删除</strong><small>直接从磁盘移除，删除后无法恢复。</small></span>
          </label>
        </div>
      </div>
      <div class="form-group">
        <label class="field-label" for="modalConfirmInput">输入完整项目名以确认</label>
        <input class="text-input" id="modalConfirmInput" type="text" autocomplete="off" spellcheck="false" placeholder="${esc(project.name)}" value="${esc(state.modalConfirm)}">
      </div>
      ${permanent ? `<label class="check-line"><input type="checkbox" id="modalAck" ${state.modalAck ? 'checked' : ''}> 我确认永久删除该项目，删除后无法恢复</label>` : ''}
      <div class="form-error" id="modalError" ${state.modalError ? '' : 'hidden'}>${esc(state.modalError)}</div>
      <div class="modal-actions">
        <button type="button" class="btn" data-modal-cancel>取消</button>
        <button type="button" class="btn danger" id="modalConfirmBtn" disabled>确认删除</button>
      </div>`;
  } else if (state.modal.kind === 'delete-trash') {
    const entry = modalTrashEntry();
    if (!entry) {
      closeModal();
      return;
    }
    kicker = '回收站';
    title = '永久删除';
    body = `<div class="warning-box"><strong>永久删除后无法恢复</strong><p>这会从磁盘移除回收站中的目录，不会影响其他项目。</p></div>
      <div class="modal-summary">
        <div class="modal-summary-label">回收站项目</div>
        <div class="modal-summary-title">${esc(entry.name)}</div>
        <div class="path-row"><div class="path-code"><code>${esc(entry.originalPath || '—')}</code></div></div>
        <div class="path-meta">${formatBytes(entry.bytes)} · ${formatNum(entry.files)} 文件 · 删除于 ${esc(formatDate(entry.deletedAt))}</div>
      </div>
      <div class="form-group">
        <label class="field-label" for="modalConfirmInput">输入完整项目名以确认</label>
        <input class="text-input" id="modalConfirmInput" type="text" autocomplete="off" spellcheck="false" placeholder="${esc(entry.name)}" value="${esc(state.modalConfirm)}">
      </div>
      <div class="form-error" id="modalError" ${state.modalError ? '' : 'hidden'}>${esc(state.modalError)}</div>
      <div class="modal-actions">
        <button type="button" class="btn" data-modal-cancel>取消</button>
        <button type="button" class="btn danger" id="modalConfirmBtn" disabled>永久删除</button>
      </div>`;
  } else if (state.modal.kind === 'empty-trash') {
    const count = (state.trash && state.trash.entries && state.trash.entries.length) || 0;
    kicker = '回收站';
    title = '清空回收站';
    body = `<div class="warning-box"><strong>清空后无法恢复</strong><p>将永久删除回收站中的 ${formatNum(count)} 个项目及其文件。</p></div>
      <div class="form-group">
        <label class="field-label" for="modalConfirmInput">输入「清空回收站」以确认</label>
        <input class="text-input" id="modalConfirmInput" type="text" autocomplete="off" spellcheck="false" placeholder="清空回收站" value="${esc(state.modalConfirm)}">
      </div>
      <label class="check-line"><input type="checkbox" id="modalAck" ${state.modalAck ? 'checked' : ''}> 我确认清空回收站，所有项目都无法恢复</label>
      <div class="form-error" id="modalError" ${state.modalError ? '' : 'hidden'}>${esc(state.modalError)}</div>
      <div class="modal-actions">
        <button type="button" class="btn" data-modal-cancel>取消</button>
        <button type="button" class="btn danger" id="modalConfirmBtn" disabled>清空回收站</button>
      </div>`;
  }
  $('#modalKicker').textContent = kicker;
  $('#modalTitle').textContent = title;
  $('#modalBody').innerHTML = body;
  modal.hidden = false;
  backdrop.hidden = false;
  document.body.classList.add('has-modal');
  updateModalConfirmState();
}

function updateModalConfirmState() {
  const button = $('#modalConfirmBtn');
  if (!button || !state.modal) return;
  const name = state.modalConfirm.trim();
  let enabled = false;
  if (state.modal.kind === 'delete-project') {
    const project = modalProject();
    enabled = Boolean(project && name === project.name && (state.modal.mode !== 'permanent' || state.modalAck));
    button.textContent = state.modalBusy ? '处理中…' : state.modal.mode === 'permanent' ? '永久删除' : '移入回收站';
  } else if (state.modal.kind === 'delete-trash') {
    const entry = modalTrashEntry();
    enabled = Boolean(entry && name === entry.name);
    button.textContent = state.modalBusy ? '处理中…' : '永久删除';
  } else if (state.modal.kind === 'empty-trash') {
    enabled = name === '清空回收站' && state.modalAck;
    button.textContent = state.modalBusy ? '处理中…' : '清空回收站';
  }
  button.disabled = !enabled || state.modalBusy;
}

async function submitModal() {
  if (!state.modal || state.modalBusy) return;
  const confirmButton = $('#modalConfirmBtn');
  if (confirmButton && confirmButton.disabled) return;
  state.modalBusy = true;
  state.modalError = '';
  updateModalConfirmState();
  try {
    const modal = state.modal;
    const name = state.modalConfirm.trim();
    if (modal.kind === 'delete-project') {
      const project = modalProject();
      if (!project) throw new Error('项目已不存在');
      const permanent = modal.mode === 'permanent';
      await postJson('/api/projects/delete', {
        projectId: project.id,
        confirmName: name,
        mode: permanent ? 'permanent' : 'trash',
        acknowledgePermanent: permanent && state.modalAck,
      });
      state.modalBusy = false;
      closeModal();
      if (state.drawer) closeDrawer();
      await reloadStateAfterAction();
      showToast(permanent ? '已永久删除项目' : '已移入回收站，可随时还原');
    } else if (modal.kind === 'delete-trash') {
      const entry = modalTrashEntry();
      if (!entry) throw new Error('回收站项目已不存在');
      await postJson('/api/trash/delete', { id: entry.id, confirmName: name });
      state.modalBusy = false;
      closeModal();
      await reloadStateAfterAction();
      showToast('已永久删除');
    } else if (modal.kind === 'empty-trash') {
      const result = await postJson('/api/trash/empty', {
        confirm: name,
        acknowledgePermanent: state.modalAck,
      });
      state.modalBusy = false;
      closeModal();
      await reloadStateAfterAction();
      showToast(`已清空回收站：${formatNum(result.removed || 0)} 个项目`);
    }
  } catch (error) {
    state.modalBusy = false;
    state.modalError = error.message || '操作失败';
    renderModal();
  }
}

async function restoreTrashEntry(entryId) {
  if (!entryId || state.trashBusy) return;
  state.trashBusy = true;
  state.trashError = '';
  renderDrawer();
  try {
    await postJson('/api/trash/restore', { id: entryId });
    await reloadStateAfterAction();
    showToast('已还原到原位置');
  } catch (error) {
    state.trashError = error.message || '还原失败';
  } finally {
    state.trashBusy = false;
    if (state.drawer && state.drawer.type === 'trash') renderDrawer();
  }
}

function openRootsOverlay(required) {
  if (!state.payload) return;
  const configured = (state.payload.config && state.payload.config.roots) || [];
  const configuredSessionDirs = (state.payload.config && state.payload.config.sessionDirs) || [];
  const suggestions = state.payload.suggestions || [];
  const seed = configured.length
    ? configured
    : suggestions.filter((item) => item.exists && item.recommended).map((item) => item.path);
  state.rootsDraft = [];
  for (const root of seed) {
    if (!state.rootsDraft.some((item) => normalizePath(item) === normalizePath(root))) {
      state.rootsDraft.push(root);
    }
  }
  state.sessionDirsDraft = [];
  for (const dir of configuredSessionDirs) {
    if (!state.sessionDirsDraft.some((item) => normalizePath(item) === normalizePath(dir))) {
      state.sessionDirsDraft.push(dir);
    }
  }
  state.overlayOpen = true;
  const hasTrash = Boolean(state.payload.trash && state.payload.trash.count > 0);
  state.overlayRequired = Boolean(required) && !hasTrash;
  state.overlaySimple = Boolean(required);
  state.rootsError = '';
  state.rootInput = '';
  state.sessionDirsError = '';
  state.sessionDirInput = '';
  $('#rootsOverlay').hidden = false;
  $('#rootsClose').hidden = state.overlayRequired;
  renderRootsOverlay();
  const focusTarget = $('#rootCustomInput') || $('#rootsSubmitBtn');
  if (focusTarget) focusTarget.focus();
}

function closeRootsOverlay() {
  if (state.overlayRequired) return;
  state.overlayOpen = false;
  state.overlayRequired = false;
  state.overlaySimple = false;
  state.rootsDraft = [];
  state.rootInput = '';
  state.rootsError = '';
  state.sessionDirsDraft = [];
  state.sessionDirInput = '';
  state.sessionDirsError = '';
  $('#rootsOverlay').hidden = true;
  $('#rootsForm').innerHTML = '';
}

function renderRootsOverlay() {
  if (!state.overlayOpen || !state.payload) return;
  const suggestions = state.payload.suggestions || [];
  const draftKeys = new Set(state.rootsDraft.map((root) => normalizePath(root)));
  const scanning = state.payload.scan && state.payload.scan.state === 'scanning';
  const busy = state.rootsSubmitting || scanning;
  const simple = Boolean(state.overlaySimple);
  const titleEl = $('#rootsTitle');
  const subEl = document.querySelector('#rootsOverlay .setup-sub');
  if (titleEl) titleEl.textContent = simple ? '开始使用 AI Space Manager' : '选择扫描目录';
  if (subEl) {
    subEl.textContent = simple
      ? '先扫描这台电脑上的 AI 项目和会话。只读取信息，不会修改任何文件。'
      : '只读取这些目录下的项目结构，不修改、不上传任何文件。程序不会自动扫描，请确认目录后点击「开始扫描」。';
  }
  if (simple) {
    const submitLabel = state.rootsSubmitting ? '正在开始…' : scanning ? '扫描进行中…' : '开始扫描';
    const rootsHtml = state.rootsDraft.length
      ? `<div class="root-chips">${state.rootsDraft
          .map((root) => `<span class="root-chip"><code>${esc(root)}</code></span>`)
          .join('')}</div>`
      : '<p class="root-empty">还没有选择目录，请先自定义扫描位置。</p>';
    const closeButton = $('#rootsClose');
    if (closeButton) closeButton.hidden = true;
    $('#rootsForm').innerHTML = `<p class="welcome-copy">点击开始扫描即可。扫描完成后结果会显示在这里，之后可以随时手动重新扫描。</p>
      <div>
        <div class="root-section-title">将扫描的位置 · ${formatNum(state.rootsDraft.length)}</div>
        ${rootsHtml}
      </div>
      ${state.rootsError ? `<div class="form-error" role="alert">${esc(state.rootsError)}</div>` : ''}
      <div class="setup-actions welcome-actions">
        <button type="button" class="btn" id="rootsChangeBtn" ${busy ? 'disabled' : ''}>自定义扫描位置与会话目录</button>
        <button type="button" class="btn primary" id="rootsSubmitBtn" ${busy ? 'disabled' : ''}>${esc(submitLabel)}</button>
      </div>`;
    return;
  }
  const submitLabel = state.rootsSubmitting
    ? '正在开始…'
    : scanning
      ? '扫描进行中…'
      : state.overlayRequired
        ? '开始扫描'
        : '保存并扫描';
  const suggestionHtml = suggestions.length
    ? `<div class="suggestion-grid">${suggestions
        .map(
          (suggestion) => `<label class="suggestion-item">
            <input type="checkbox" data-root-suggest="${esc(suggestion.path)}" ${draftKeys.has(normalizePath(suggestion.path)) ? 'checked' : ''}>
            <span><strong>${esc(suggestion.label)}</strong><small>${esc(suggestion.path)}</small></span>
          </label>`,
        )
        .join('')}</div>`
    : '<p class="root-empty">没有找到常见的建议目录，请在下方手动添加。</p>';
  const chips = state.rootsDraft.length
    ? `<div class="root-chips">${state.rootsDraft
        .map(
          (root, index) => `<span class="root-chip" title="${esc(root)}">
            <code>${esc(root)}</code>
            <button type="button" data-root-remove="${index}" aria-label="移除 ${esc(root)}">✕</button>
          </span>`,
        )
        .join('')}</div>`
    : '<p class="root-empty">还没有选择目录。</p>';
  const autoSources = (state.payload.sessionSources || []).filter((source) => source.builtin);
  const autoSourcesHtml = autoSources.length
    ? `<div class="session-source-list">${autoSources
        .map(
          (source) => `<div class="session-source-item${source.exists ? '' : ' is-missing'}">
            <span class="session-source-dot" aria-hidden="true"></span>
            <span class="session-source-copy">
              <strong>${esc(source.label)}</strong>
              <small title="${esc(source.path)}">${esc(source.path)}</small>
            </span>
            <span class="session-source-state">${source.exists ? '已检测' : '未发现'}</span>
          </div>`,
        )
        .join('')}</div>`
    : '<p class="root-empty">未找到内置会话库；你仍然可以添加自定义会话目录。</p>';
  const sessionChips = state.sessionDirsDraft.length
    ? `<div class="root-chips">${state.sessionDirsDraft
        .map(
          (dir, index) => `<span class="root-chip" title="${esc(dir)}">
            <code>${esc(dir)}</code>
            <button type="button" data-session-dir-remove="${index}" aria-label="移除 ${esc(dir)}">✕</button>
          </span>`,
        )
        .join('')}</div>`
    : '<p class="root-empty">未配置自定义会话目录。DSH 与 WorkBuddy 会自动检测。</p>';
  const closeButton = $('#rootsClose');
  if (closeButton) closeButton.hidden = state.overlayRequired;
  $('#rootsForm').innerHTML = `<div>
      <div class="root-section-title">建议扫描目录</div>
      ${suggestionHtml}
    </div>
    <div>
      <div class="root-section-title">已选目录 · ${formatNum(state.rootsDraft.length)}</div>
      ${chips}
    </div>
    <div>
      <label class="field-label" for="rootCustomInput">添加自定义目录</label>
      <div class="root-custom-row">
        <input id="rootCustomInput" class="text-input" type="text" autocomplete="off" spellcheck="false" placeholder="例如 D:\\Projects 或 C:\\Users\\你\\code" value="${esc(state.rootInput)}">
        <button type="button" class="btn" id="rootAddBtn">添加</button>
      </div>
      <p class="field-hint">支持绝对路径与 ~；提交时会校验目录是否存在，子目录会自动合并到上级目录。</p>
    </div>
    <div class="session-dir-block">
      <div class="root-section-title">自动检测会话库</div>
      ${autoSourcesHtml}
      <div class="root-section-title">自定义会话目录 · ${formatNum(state.sessionDirsDraft.length)}</div>
      ${sessionChips}
      <label class="field-label" for="sessionDirCustomInput">添加自定义会话目录</label>
      <div class="root-custom-row">
        <input id="sessionDirCustomInput" class="text-input" type="text" autocomplete="off" spellcheck="false" placeholder="例如 D:\\chats\\sessions 或 ~/.workbuddy/projects" value="${esc(state.sessionDirInput)}">
        <button type="button" class="btn" id="sessionDirAddBtn">添加</button>
      </div>
      <p class="field-hint">可选。支持 DSH、WorkBuddy 或包含 JSONL/NDJSON 会话文件的目录；移除该配置不会删除磁盘上的会话。</p>
      ${state.sessionDirsError ? `<div class="form-error" role="alert">${esc(state.sessionDirsError)}</div>` : ''}
    </div>
    ${state.rootsError ? `<div class="form-error" role="alert">${esc(state.rootsError)}</div>` : ''}
    <div class="setup-actions">
      ${state.overlayRequired ? '' : '<button type="button" class="btn" data-roots-cancel>取消</button>'}
      <button type="button" class="btn primary" id="rootsSubmitBtn" ${busy ? 'disabled' : ''}>${esc(submitLabel)}</button>
    </div>`;
}

function addCustomRoot() {
  const value = (state.rootInput || '').trim();
  if (!value) {
    state.rootsError = '请输入要添加的目录路径';
    renderRootsOverlay();
    return;
  }
  if (state.rootsDraft.some((root) => normalizePath(root) === normalizePath(value))) {
    state.rootsError = '这个目录已经在列表中';
    renderRootsOverlay();
    return;
  }
  state.rootsDraft.push(value);
  state.rootInput = '';
  state.rootsError = '';
  renderRootsOverlay();
  const input = $('#rootCustomInput');
  if (input) input.focus();
}

function removeRoot(index) {
  if (!Number.isInteger(index) || index < 0 || index >= state.rootsDraft.length) return;
  state.rootsDraft.splice(index, 1);
  state.rootsError = '';
  renderRootsOverlay();
}

function addCustomSessionDir() {
  const value = (state.sessionDirInput || '').trim();
  if (!value) {
    state.sessionDirsError = '请输入要添加的会话目录路径';
    renderRootsOverlay();
    return;
  }
  if (state.sessionDirsDraft.some((dir) => normalizePath(dir) === normalizePath(value))) {
    state.sessionDirsError = '这个会话目录已经在列表中';
    renderRootsOverlay();
    return;
  }
  state.sessionDirsDraft.push(value);
  state.sessionDirInput = '';
  state.sessionDirsError = '';
  renderRootsOverlay();
  const input = $('#sessionDirCustomInput');
  if (input) input.focus();
}

function removeSessionDir(index) {
  if (!Number.isInteger(index) || index < 0 || index >= state.sessionDirsDraft.length) return;
  state.sessionDirsDraft.splice(index, 1);
  state.sessionDirsError = '';
  renderRootsOverlay();
}

async function submitRoots() {
  if (state.rootsSubmitting) return;
  const extra = (state.rootInput || '').trim();
  const roots = [...state.rootsDraft];
  if (extra && !roots.some((root) => normalizePath(root) === normalizePath(extra))) roots.push(extra);
  if (!roots.length) {
    state.rootsError = '请至少选择一个扫描目录';
    renderRootsOverlay();
    return;
  }
  const extraSessionDir = (state.sessionDirInput || '').trim();
  const sessionDirs = [...state.sessionDirsDraft];
  if (extraSessionDir && !sessionDirs.some((dir) => normalizePath(dir) === normalizePath(extraSessionDir))) {
    sessionDirs.push(extraSessionDir);
  }
  state.rootsSubmitting = true;
  state.rootsError = '';
  state.sessionDirsError = '';
  renderRootsOverlay();
  try {
    await postJson('/api/scan', { roots, sessionDirs });
    state.rootsSubmitting = false;
    state.overlayOpen = false;
    state.overlayRequired = false;
    state.overlaySimple = false;
    state.rootsDraft = [];
    state.rootInput = '';
    state.sessionDirsDraft = [];
    state.sessionDirInput = '';
    state.sessionDirsError = '';
    $('#rootsOverlay').hidden = true;
    $('#rootsForm').innerHTML = '';
    const payload = await apiState();
    applyState(payload, 'scan-start');
    renderAll();
    ensurePolling();
    showToast('已开始扫描本地目录');
  } catch (error) {
    state.rootsSubmitting = false;
    state.rootsError = error.message || '无法开始扫描';
    renderRootsOverlay();
  }
}

async function startScan() {
  const roots = (state.payload && state.payload.config && state.payload.config.roots) || [];
  if (!roots.length) {
    openRootsOverlay(true);
    return;
  }
  const sessionDirs = (state.payload.config && state.payload.config.sessionDirs) || [];
  try {
    await postJson('/api/scan', { roots, sessionDirs });
    showToast('已开始扫描本地目录');
    const payload = await apiState();
    applyState(payload, 'scan-start');
    renderAll();
    ensurePolling();
  } catch (error) {
    showToast(error.message || '无法开始扫描', true);
  }
}

async function cancelScan() {
  try {
    await postJson('/api/scan/cancel', {});
    showToast('正在取消扫描…');
    const payload = await apiState();
    applyState(payload, 'cancel');
    renderAll();
    ensurePolling();
  } catch (error) {
    showToast(error.message || '无法取消扫描', true);
  }
}

function ensurePolling() {
  const scanning = Boolean(state.payload && state.payload.scan && state.payload.scan.state === 'scanning');
  if (scanning) {
    if (!state.pollTimer) state.pollTimer = setTimeout(pollOnce, SCAN_POLL_MS);
  } else if (state.pollTimer) {
    clearTimeout(state.pollTimer);
    state.pollTimer = null;
  }
  const scanButton = $('#scanBtn');
  if (scanButton) {
    scanButton.disabled = !state.payload;
  }
  renderRefreshFab();
}

async function pollOnce() {
  state.pollTimer = null;
  if (state.pollBusy) {
    ensurePolling();
    return;
  }
  state.pollBusy = true;
  try {
    const payload = await apiState();
    applyState(payload, 'poll');
    renderAll();
  } catch {
    // Transient polling failures are retried while the scan is still running.
  } finally {
    state.pollBusy = false;
    ensurePolling();
  }
}

function setView(view) {
  state.view = view === 'sessions' ? 'sessions' : 'projects';
  state.category = 'all';
  state.statusFilter = 'all';
  state.search = '';
  const searchInput = $('#searchInput');
  if (searchInput) searchInput.value = '';
  state.drawer = null;
  renderAll();
}

function clearFilters() {
  state.search = '';
  state.statusFilter = 'all';
  state.category = 'all';
  const searchInput = $('#searchInput');
  if (searchInput) searchInput.value = '';
  renderAll();
}

function setCategory(category) {
  if (!category) return;
  state.view = 'projects';
  state.category = category;
  state.statusFilter = 'all';
  state.drawer = null;
  renderAll();
}

function setStatusFilter(status) {
  state.statusFilter = status || 'all';
  renderContent();
}

function exportStamp() {
  const now = new Date();
  const pad = (value) => String(value).padStart(2, '0');
  return `${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}-${pad(now.getHours())}${pad(now.getMinutes())}${pad(now.getSeconds())}`;
}

function downloadTextFile(filename, content, mime) {
  const blob = new Blob([content], { type: `${mime};charset=utf-8` });
  const url = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = filename;
  document.body.appendChild(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function exportJSON() {
  if (!state.data) return;
  const payload = {
    exportedAt: new Date().toISOString(),
    app: state.payload ? state.payload.app : null,
    config: state.payload ? state.payload.config : null,
    data: state.data,
  };
  downloadTextFile(`ai-space-scan-${exportStamp()}.json`, JSON.stringify(payload, null, 2), 'application/json');
  showToast('已导出 JSON');
}

function markdownLabel(project) {
  if (!project.isAI) return '未分类';
  const tags = (project.aiTags || []).map((tag) => tagLabel(tag));
  return tags.length ? tags.join('、') : 'AI 相关';
}

function mdEscape(value) {
  return String(value ?? '')
    .replace(/[\r\n]+/g, ' ')
    .replace(/([\\`*_{}\[\]()#+\-.!|>])/g, '\\$1');
}

function mdCode(value) {
  return String(value ?? '').replace(/[\r\n]+/g, ' ').replace(/`/g, '\\`');
}

function exportMarkdown() {
  if (!state.data) return;
  const { data } = state;
  const stats = data.stats || {};
  const staleDays = Number(state.days) || 90;
  const projectIsStale = (project) => Boolean(project.lastChange) && idleDays(project.lastChange) >= staleDays;
  const sessionIsStale = (session) => Boolean(session.lastActive) && idleDays(session.lastActive) >= staleDays;
  const projects = data.projects || [];
  const staleProjectCount = projects.filter(projectIsStale).length;
  const lines = [
    '# AI Space Manager 扫描结果',
    '',
    `生成时间：${formatDate(Date.now())}`,
    `应用版本：${state.payload && state.payload.app ? state.payload.app.version : '—'}`,
    '',
    '> 只读本地扫描结果；不会修改或上传扫描目录中的任何文件。',
    '',
    '## 概览',
    '',
    `- 扫描目录：${(data.roots || []).map((root) => `\`${mdCode(root.path)}\``).join('、') || '—'}`,
    `- 项目总数：${formatNum(stats.projectCount)}（AI 相关 ${formatNum(stats.aiCount)}，未分类 ${formatNum(stats.unclassifiedCount)}，闲置 ${formatNum(staleProjectCount)}）`,
    `- 占用空间：${formatBytes(stats.totalBytes)}（${formatNum(stats.totalFiles)} 个文件）`,
    `- 本地会话：${formatNum(stats.sessionCount)} 条${stats.sessionCount ? `（${formatBytes(stats.sessionBytes)}，${sessionSourceSummary(data.sessions)}）` : ''}`,
    `- 闲置阈值：${formatNum(staleDays)} 天`,
    '',
    '## 项目',
    '',
  ];
  if (!projects.length) lines.push('未发现项目。');
  projects.forEach((project, index) => {
    lines.push(`### ${index + 1}. ${mdEscape(project.name)}`);
    lines.push('');
    lines.push(`- 路径：\`${mdCode(project.path)}\``);
    lines.push(`- 分类：${mdEscape(markdownLabel(project))}`);
    lines.push(`- 识别标记：${mdEscape((project.markers || []).join('、') || '—')}`);
    lines.push(`- 识别原因：${mdEscape((project.reasons || []).join('；') || '—')}`);
    lines.push(`- 大小：${formatBytes(project.bytes)}（${formatNum(project.files)} 个文件）`);
    lines.push(`- 最近活动：${formatDate(project.lastChange)}${projectIsStale(project) ? `（闲置 ${formatNum(idleDays(project.lastChange))} 天）` : ''}`);
    lines.push('');
  });
  if ((data.sessions || []).length) {
    lines.push('## 本地会话', '');
    data.sessions.forEach((session) => {
      lines.push(`- ${mdEscape(session.title)} · ${mdEscape(session.workspace)} · ${formatNum(session.humanMessages)} 条人类消息 · ${formatDate(session.lastActive)}${sessionIsStale(session) ? `（闲置 ${formatNum(idleDays(session.lastActive))} 天）` : ''} · 来源：${mdEscape(session.sourceLabel || '本地会话')}`);
    });
    lines.push('');
  }
  downloadTextFile(`ai-space-scan-${exportStamp()}.md`, lines.join('\n'), 'text/markdown');
  showToast('已导出 Markdown');
}

function bindEvents() {
  document.addEventListener('click', (event) => {
    const target = event.target;
    if (!(target instanceof Element)) return;
    if (target.id === 'modalBackdrop' || target.closest('#modalClose') || target.closest('[data-modal-cancel]')) {
      if (!state.modalBusy) closeModal();
      return;
    }
    if (target.closest('#modalConfirmBtn')) {
      submitModal();
      return;
    }
    if (target.closest('#trashEntry')) {
      openTrashDrawer();
      return;
    }
    const deleteProjectButton = target.closest('[data-delete-project]');
    if (deleteProjectButton) {
      openDeleteProjectModal(deleteProjectButton.dataset.deleteProject);
      return;
    }
    const restoreButton = target.closest('[data-trash-restore]');
    if (restoreButton) {
      restoreTrashEntry(restoreButton.dataset.trashRestore);
      return;
    }
    const deleteTrashButton = target.closest('[data-trash-delete]');
    if (deleteTrashButton) {
      openTrashDeleteModal(deleteTrashButton.dataset.trashDelete);
      return;
    }
    if (target.closest('#trashEmptyBtn')) {
      openEmptyTrashModal();
      return;
    }
    if (target.closest('[data-trash-refresh]')) {
      fetchTrash();
      return;
    }
    if (target.closest('#rootsOverlay') === target && !state.overlayRequired) {
      closeRootsOverlay();
      return;
    }
    if (target.closest('#scanBtn')) {
      const scanning = state.payload && state.payload.scan && state.payload.scan.state === 'scanning';
      if (scanning) cancelScan();
      else startScan();
      return;
    }
    if (target.closest('#fabRefresh')) {
      const scanning = state.payload && state.payload.scan && state.payload.scan.state === 'scanning';
      if (!scanning) startScan();
      return;
    }
    if (target.closest('#exportJsonBtn')) {
      exportJSON();
      return;
    }
    if (target.closest('#exportMdBtn')) {
      exportMarkdown();
      return;
    }
    if (target.closest('#scanCancelBtn')) {
      cancelScan();
      return;
    }
    if (target.closest('#scanRetryBtn')) {
      startScan();
      return;
    }
    if (target.closest('#bootRetry')) {
      boot();
      return;
    }
    if (target.closest('#rootsBtn') || target.closest('[data-open-roots]') || target.closest('[data-roots-edit]')) {
      const roots = (state.payload && state.payload.config && state.payload.config.roots) || [];
      openRootsOverlay(!state.data && roots.length === 0);
      return;
    }
    if (target.closest('#sessionDirsBtn') || target.closest('[data-session-dirs-edit]')) {
      const roots = (state.payload && state.payload.config && state.payload.config.roots) || [];
      openRootsOverlay(!state.data && roots.length === 0);
      state.overlaySimple = false;
      state.sessionDirsError = '';
      renderRootsOverlay();
      return;
    }
    if (target.closest('#rootsClose') || target.closest('[data-roots-cancel]')) {
      closeRootsOverlay();
      return;
    }
    if (target.closest('#rootsChangeBtn')) {
      state.overlaySimple = false;
      state.rootsError = '';
      renderRootsOverlay();
      const input = $('#rootCustomInput');
      if (input) input.focus();
      return;
    }
    if (target.closest('#rootAddBtn')) {
      addCustomRoot();
      return;
    }
    if (target.closest('#sessionDirAddBtn')) {
      addCustomSessionDir();
      return;
    }
    const removeButton = target.closest('[data-root-remove]');
    if (removeButton) {
      removeRoot(Number(removeButton.dataset.rootRemove));
      return;
    }
    const removeSessionButton = target.closest('[data-session-dir-remove]');
    if (removeSessionButton) {
      removeSessionDir(Number(removeSessionButton.dataset.sessionDirRemove));
      return;
    }
    if (target.closest('#rootsSubmitBtn')) {
      submitRoots();
      return;
    }
    if (target.closest('#drawerClose') || target.id === 'drawerBackdrop') {
      closeDrawer();
      return;
    }
    const copyButton = target.closest('[data-copy]');
    if (copyButton) {
      copyText(copyButton.dataset.copy || '');
      return;
    }
    const clearButton = target.closest('[data-clear-filters]');
    if (clearButton) {
      clearFilters();
      return;
    }
    const viewSwitch = target.closest('[data-view-switch]');
    if (viewSwitch) {
      setView(viewSwitch.dataset.viewSwitch);
      return;
    }
    const viewButton = target.closest('#viewSwitch [data-view]');
    if (viewButton) {
      setView(viewButton.dataset.view);
      return;
    }
    const categoryButton = target.closest('#railNav [data-category]');
    if (categoryButton) {
      setCategory(categoryButton.dataset.category);
      return;
    }
    if (target.closest('[data-session-nav]')) {
      setView('sessions');
      return;
    }
    const statusButton = target.closest('#statusChips [data-status]');
    if (statusButton) {
      setStatusFilter(statusButton.dataset.status);
      return;
    }
    const lockButton = target.closest('[data-lock-project]');
    if (lockButton) {
      if (lockButton.disabled) return;
      toggleProjectLock(lockButton.dataset.lockProject);
      return;
    }
    const projectRow = target.closest('.table-row[data-project-id]');
    if (projectRow) {
      openDrawer('project', projectRow.dataset.projectId);
      return;
    }
    const sessionRow = target.closest('.table-row[data-session-id]');
    if (sessionRow) {
      openDrawer('session', sessionRow.dataset.sessionId);
    }
  });

  document.addEventListener('change', (event) => {
    const target = event.target;
    if (!(target instanceof Element)) return;
    if (target.name === 'deleteMode' && state.modal && state.modal.kind === 'delete-project') {
      state.modal.mode = target.value === 'permanent' ? 'permanent' : 'trash';
      state.modalError = '';
      renderModal();
      const input = $('#modalConfirmInput');
      if (input) input.focus();
      return;
    }
    if (target.id === 'modalAck') {
      state.modalAck = target.checked;
      updateModalConfirmState();
      return;
    }
    if (target.id === 'daySelect') {
      const value = Number(target.value);
      if (DAY_OPTIONS.includes(value)) {
        state.days = value;
        try {
          localStorage.setItem(DAY_KEY, String(value));
        } catch {
          // ignore storage failures
        }
        renderAll();
      }
      return;
    }
    if (target.id === 'sortSelect') {
      const value = target.value;
      if (SORT_OPTIONS.includes(value)) {
        state.sort = value;
        try {
          localStorage.setItem(SORT_KEY, value);
        } catch {
          // ignore storage failures
        }
        renderContent();
      }
      return;
    }
    if (target.matches('[data-root-suggest]')) {
      const path = target.dataset.rootSuggest || '';
      if (target.checked) {
        if (path && !state.rootsDraft.some((root) => normalizePath(root) === normalizePath(path))) {
          state.rootsDraft.push(path);
        }
      } else {
        state.rootsDraft = state.rootsDraft.filter((root) => normalizePath(root) !== normalizePath(path));
      }
      state.rootsError = '';
      renderRootsOverlay();
    }
  });

  document.addEventListener('input', (event) => {
    const target = event.target;
    if (!(target instanceof Element)) return;
    if (target.id === 'modalConfirmInput') {
      state.modalConfirm = target.value || '';
      updateModalConfirmState();
      return;
    }
    if (target.id === 'searchInput') {
      state.search = target.value || '';
      renderContent();
      return;
    }
    if (target.id === 'rootCustomInput') {
      state.rootInput = target.value || '';
      return;
    }
    if (target.id === 'sessionDirCustomInput') {
      state.sessionDirInput = target.value || '';
    }
  });

  document.addEventListener('keydown', (event) => {
    if (event.key === 'Escape') {
      hideProjectTooltip();
      if (state.modal) {
        if (!state.modalBusy) closeModal();
      } else if (state.overlayOpen && !state.overlayRequired) {
        closeRootsOverlay();
      } else if (state.drawer) {
        closeDrawer();
      }
      return;
    }
    const target = event.target;
    if (!(target instanceof Element)) return;
    if (event.key === 'Enter' && target.id === 'modalConfirmInput') {
      event.preventDefault();
      submitModal();
      return;
    }
    if (event.key === 'Enter' && target.id === 'rootCustomInput') {
      event.preventDefault();
      addCustomRoot();
      return;
    }
    if (event.key === 'Enter' && target.id === 'sessionDirCustomInput') {
      event.preventDefault();
      addCustomSessionDir();
      return;
    }
    if ((event.key === 'Enter' || event.key === ' ') && target.matches('.table-row')) {
      event.preventDefault();
      target.click();
    }
  });

  document.addEventListener('mouseover', (event) => {
    const target = event.target;
    if (!(target instanceof Element)) return;
    const row = target.closest('#rows .project-grid[data-project-id]');
    if (!row) return;
    scheduleProjectTooltip(projectById(row.dataset.projectId), event.clientX, event.clientY);
  });

  document.addEventListener('mousemove', (event) => {
    state.tooltipX = event.clientX;
    state.tooltipY = event.clientY;
    const tooltip = $('#projectTooltip');
    if (tooltip && !tooltip.hidden) moveProjectTooltip(event.clientX, event.clientY);
  });

  document.addEventListener('mouseout', (event) => {
    const target = event.target;
    if (!(target instanceof Element)) return;
    const row = target.closest('#rows .project-grid[data-project-id]');
    if (!row) return;
    const related = event.relatedTarget;
    if (related instanceof Node && row.contains(related)) return;
    hideProjectTooltip();
  });

  document.addEventListener('scroll', hideProjectTooltip, true);
  window.addEventListener('blur', hideProjectTooltip);
}

function showBootError(message) {
  const spinner = $('#bootSpinner');
  if (spinner) spinner.hidden = true;
  $('#bootTitle').textContent = '无法连接本地服务';
  $('#bootDesc').textContent = '请确认本地程序仍在运行。';
  $('#bootError').hidden = false;
  $('#bootErrorMessage').textContent = message || '未知错误';
}

async function boot() {
  const bootOverlay = $('#bootOverlay');
  if (bootOverlay) bootOverlay.hidden = false;
  const spinner = $('#bootSpinner');
  if (spinner) spinner.hidden = false;
  $('#bootTitle').textContent = '正在启动本地扫描器…';
  $('#bootDesc').textContent = '读取本地配置与缓存';
  $('#bootError').hidden = true;
  try {
    const payload = await apiState();
    applyState(payload, 'init');
    state.booted = true;
    const daySelect = $('#daySelect');
    if (daySelect) daySelect.value = String(state.days);
    const sortSelect = $('#sortSelect');
    if (sortSelect) sortSelect.value = state.sort;
    bootOverlay.hidden = true;
    renderAll();
    ensurePolling();
    const roots = (payload.config && payload.config.roots) || [];
    if (!payload.data && !(payload.scan && payload.scan.state === 'scanning')) openRootsOverlay(true);
  } catch (error) {
    showBootError(error.message || '无法连接本地服务');
  }
}

happyPath();

function happyPath() {
  bindEvents();
  boot();
}
