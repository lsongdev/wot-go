import { label, sourceName, format, supports, filterThings, groups, supportsLive, deviceProperties, propertyValue, rgbHex, rgbNumber, isZigbeeButton, buttonActionText } from './model.mjs';
import { readLive, delay } from './live.mjs';

import { byID as $, $$, el, box, button, link, badge, empty, msg, pageHeader as header } from './components.mjs';

// The shared stylesheet follows prefers-color-scheme on its own, so the panel
// sets no data-theme and inherits the system light/dark palette.
const sessionKey = 'wot-panel-token';
const state = { token: '', session: 0, things: [], sources: null, gateways: [], route: null, query: '', filter: '', loading: false };
let pageScope = new AbortController();
let editedID;
const readings = new Map();
const buttonPresses = new Map();
const readQueue = [];
const pendingWrites = new Set();
let activeReads = 0;

function drainReads() {
  while (activeReads < 4 && readQueue.length) {
    const {run, signal, visible, resolve, reject} = readQueue.shift();
    if (signal.aborted || !visible()) {
      resolve(undefined);
      continue;
    }
    activeReads++;
    run().then(resolve, reject).finally(() => {
      activeReads--;
      drainReads();
    });
  }
}

function propertyURL(thing, property) {
  return apiURL(thing.id) + '/properties/' + encodeURIComponent(property.name);
}
function readingKey(thing, property) {
  return JSON.stringify([thing.id, state.sources?.[thing.id], property.name, property.schema]);
}
function storeReading(key, value) {
  readings.delete(key);
  if (readings.size >= 2000) readings.delete(readings.keys().next().value);
  readings.set(key, {value, time: Date.now()});
}
function readProperty(thing, property, signal, visible = () => true) {
  return new Promise((resolve, reject) => {
    readQueue.push({signal, visible, resolve, reject, run: async () => {
      const {data} = await request(propertyURL(thing, property), {signal});
      if (!data || !Object.hasOwn(data, 'value')) throw new Error('设备未返回读数');
      return data;
    }});
    drainReads();
  });
}
// An accepted write can be followed by stale cloud reads. Retry reads only,
// never the write, and stop as soon as a read or live update confirms the target.
async function confirmPower(target, current, read, signal) {
  for (const pause of [0, 300, 600, 1100, 1800, 2600]) {
    if (signal.aborted) return false;
    if (current() === target) return true;
    if (pause) await delay(pause, signal);
    if (signal.aborted) return false;
    if (current() === target) return true;
    await read();
  }
  return !signal.aborted && current() === target;
}
function powerSwitch(label, run) {
  const input = el('input');
  input.type = 'checkbox';
  input.setAttribute('role', 'switch');
  input.setAttribute('aria-label', label);
  const status = el('span', '状态未知', 'muted');
  status.setAttribute('role', 'status');
  const view = el('label', '', 'switch power-toggle');
  view.append(input, status);
  input.addEventListener('click', event => {
    // Keep the thumb on the confirmed value until the device acknowledges it.
    event.preventDefault();
    run();
  });
  return {
    view,
    update(value, disabled, busy = false) {
      const known = typeof value === 'boolean';
      input.checked = value === true;
      input.disabled = disabled || busy || !known;
      input.setAttribute('aria-busy', String(busy));
      if (busy) input.setAttribute('aria-description', '正在写入…');
      else input.removeAttribute('aria-description');
      status.hidden = known || busy;
    },
  };
}
const notice = (text, error = false) => msg($('notice'), text, error);
let feedbackTimer;
function deviceFeedback(text, danger = false) {
  const host = $('device-notifications');
  clearTimeout(feedbackTimer);
  host.replaceChildren();
  if (!text) return;
  host.append(el('div', text, danger ? 'toast toast-danger' : 'toast'));
  feedbackTimer = setTimeout(() => host.replaceChildren(), 6000);
}

const detailURL = id => '#/devices/' + encodeURIComponent(id);
const apiURL = id => '/api/things/' + encodeURIComponent(id);
const tdURL = id => '/things/' + encodeURIComponent(id);
function storedToken() {
  try { return sessionStorage.getItem(sessionKey) || ''; } catch { return ''; }
}
function rememberToken(value) {
  try {
    if (value) sessionStorage.setItem(sessionKey, value);
    else sessionStorage.removeItem(sessionKey);
  } catch { /* in-memory only */ }
}
async function request(path, { method = 'GET', body, credential, signal } = {}) {
  const session = state.session;
  const token = credential ?? state.token;
  const headers = { Accept: 'application/json' };
  if (token) headers.Authorization = 'Bearer ' + token;
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  const c = new AbortController();
  const abort = () => c.abort();
  if (signal?.aborted) c.abort();
  signal?.addEventListener('abort', abort, { once: true });
  const timer = setTimeout(abort, 15000);
  try {
    const response = await fetch(path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body), redirect: 'error', credentials: 'omit', signal: c.signal });
    const data = response.status === 204 ? undefined : await response.json().catch(() => undefined);
    if (session !== state.session || c.signal.aborted) throw new DOMException('Canceled', 'AbortError');
    if (!response.ok) {
      if (response.status === 401 && credential === undefined) showLogin('登录已失效，请重新登录。');
      const err = new Error(data?.error || data?.detail || 'HTTP ' + response.status);
      err.status = response.status;
      throw err;
    }
    return { data, location: response.headers.get('Location') };
  } finally {
    clearTimeout(timer);
    signal?.removeEventListener('abort', abort);
  }
}
function showLogin(text = '') {
  ++state.session;
  pageScope.abort();
  state.token = '';
  readings.clear();
  buttonPresses.clear();
  state.things = [];
  state.sources = null;
  state.gateways = [];
  state.loading = false;
  state.query = '';
  state.filter = '';
  rememberToken('');
  $('registry-dialog').close();
  $('description').value = '';
  $('page').replaceChildren();
  deviceFeedback('');
  $('panel').hidden = true;
  $('session-check').hidden = true;
  $('login').hidden = false;
  $('login-submit').disabled = false;
  $('token').value = '';
  msg($('login-message'), text, Boolean(text));
  $('token').focus();
}
async function login(credential, restoring = false) {
  const status = $(restoring ? 'session-message' : 'login-message');
  const retry = $('session-retry');
  $('login-submit').disabled = true;
  retry.hidden = true;
  if (!restoring || !$('session-check').hidden) msg(status, restoring ? '正在重新连接…' : '正在登录…');
  try {
    const { data } = await request('/things', { credential });
    if (!Array.isArray(data)) throw new Error('目录响应无效');
    ++state.session;
    state.token = credential;
    state.things = data;
    rememberToken(credential);
    $('token').value = '';
    $('login').hidden = true;
    $('session-check').hidden = true;
    $('panel').hidden = false;
    $('account-nav').hidden = !credential;
    await loadSources();
    route();
  } catch (e) {
    if (e.status === 401) {
      showLogin(credential ? (restoring ? '登录已失效，请重新登录。' : '管理令牌无效，请重试。') : '');
    } else {
      msg(status, '无法连接注册中心，请重试。', true);
      if (restoring) {
        $('session-check').hidden = false;
        retry.hidden = false;
      }
    }
  } finally {
    $('login-submit').disabled = false;
  }
}
async function loadSources() {
  const session = state.session;
  try {
    const [sources, gateways] = await Promise.all([request('/api/sources'), request('/api/gateways')]);
    if (session === state.session) {
      const data = sources.data;
      state.sources = data && typeof data === 'object' && !Array.isArray(data) ? data : null;
      state.gateways = Array.isArray(gateways.data) ? gateways.data : [];
    }
  } catch {
    if (session === state.session) { state.sources = null; state.gateways = []; }
  }
}
async function refresh(silent = false) {
  if (state.loading) return;
  const session = state.session;
  state.loading = true;
  if (silent !== true) notice('正在刷新…');
  try {
    const { data } = await request('/things');
    if (!Array.isArray(data)) throw new Error('目录响应无效');
    if (session !== state.session) return;
    state.things = data;
    await loadSources();
    if (session !== state.session || (silent === true && pendingWrites.size)) return;
    if (silent !== true || state.sources === null) notice(state.sources === null ? '未能读取来源配置。' : '', state.sources === null);
    route();
  } catch (e) {
    if (session === state.session && silent !== true) notice(e.message, true);
  } finally {
    if (session === state.session) state.loading = false;
  }
}
function route() {
  if ($('panel').hidden) return;
  pageScope.abort();
  pageScope = new AbortController();
  const raw = location.hash.slice(1) || '/';
  let section = 'devices', id = '';
  if (raw === '/sources') section = 'sources';
  else if (raw === '/registry') section = 'registry';
  else if (raw.startsWith('/devices/') || raw.startsWith('/device/')) {
    try { id = decodeURIComponent(raw.split('/').slice(2).join('/')); } catch { /* invalid route */ }
  }
  state.route = { section, id };
  for (const a of $$('[data-nav]')) {
    a.classList.toggle('active', a.dataset.nav === section);
    const current = a.dataset.nav === section;
    a.classList.toggle('active', current);
    if (current) a.setAttribute('aria-current', 'page');
    else a.removeAttribute('aria-current');
  }
  const page = $('page');
  page.replaceChildren();
  if (section === 'sources') sourcesPage(page);
  else if (section === 'registry') registryPage(page);
  else if (id) {
    const thing = state.things.find(d => d.id === id);
    if (thing) detailPage(page, thing, pageScope.signal);
    else page.append(header('设备不存在', '该设备尚未注册或已被移除。', [button('刷新', refresh)], true));
  } else devicesPage(page);
}
function devicesPage(page) {
  page.append(header('设备', state.things.length + ' 台设备', [button('刷新', () => {
    readings.clear();
    refresh();
  })]));
  const search = el('input', '', 'input');
  search.type = 'search';
  search.placeholder = '搜索名称、能力或来源';
  search.setAttribute('aria-label', '搜索设备');
  search.value = state.query;
  const filters = box('segmented');
  filters.setAttribute('role', 'radiogroup');
  filters.setAttribute('aria-label', '设备来源');
  const list = box('stack');
  const signal = pageScope.signal;
  let cards;
  function update() {
    cards?.abort();
    cards = new AbortController();
    // A card loads only when it enters the viewport. Rebuilding the list cancels its reads.
    const loads = new Map();
    const buttonStreams = visibleButtonStreams(cards.signal);
    const observer = new IntersectionObserver(entries => {
      for (const entry of entries) {
        const {observe, watchButton} = loads.get(entry.target) || {};
        observe?.(entry.isIntersecting);
        if (watchButton) buttonStreams(entry.target, entry.isIntersecting ? watchButton : null);
      }
    });
    cards.signal.addEventListener('abort', () => observer.disconnect(), {once: true});
    list.replaceChildren();
    const visible = filterThings(state.things, state.sources, state.query, state.filter);
    if (!visible.length) {
      list.append(empty(state.things.length ? '没有匹配的设备' : '暂无设备。前往目录导入 TD，或接入网关来源。'));
      if (!state.things.length) list.append(box('toolbar', link('打开目录', '#/registry', 'button'), link('查看来源', '#/sources', 'button')));
      return;
    }
    const sources = [...groups(visible, state.sources)];
    sources.sort(([a], [b]) => Number(Boolean(b)) - Number(Boolean(a)));
    for (const [origin, devices] of sources) {
      const title = sourceName(origin, devices[0].id);
      const grid = box('grid device-grid');
      for (const thing of devices) {
        const {card, observe, watchButton} = deviceCard(thing, origin, cards.signal, signal);
        grid.append(card);
        if (observe || watchButton) {
          loads.set(card, {observe, watchButton});
          observer.observe(card);
        }
      }
      list.append(box('device-group stack', box('group-head', el('h2', title), badge(devices.length + ' 台')), grid));
    }
  }
  for (const [value,text] of [['','全部'],['bound','有来源'],['unbound','未配置来源']]) {
    const radio = el('input');
    radio.type = 'radio';
    radio.name = 'device-source';
    radio.value = value;
    radio.checked = state.filter === value;
    radio.addEventListener('change', () => {
      if (radio.checked) { state.filter = value; update(); }
    });
    const option = el('label');
    option.append(radio, el('span', text));
    filters.append(option);
  }
  signal.addEventListener('abort', () => cards?.abort(), {once: true});
  search.addEventListener('input', () => { state.query = search.value; update(); });
  page.append(box('toolbar device-filters', search, filters), list);
  update();
}
function visibleButtonStreams(signal) {
  const visible = new Map();
  const active = new Map();
  signal.addEventListener('abort', () => {
    for (const stream of active.values()) stream.abort();
    active.clear();
    visible.clear();
  }, {once:true});
  function sync() {
    const selected = new Map(document.hidden ? [] : [...visible].slice(0, 2));
    for (const [node, stream] of active) {
      if (!selected.has(node)) {
        stream.abort();
        active.delete(node);
      }
    }
    for (const [node, start] of selected) {
      if (active.has(node)) continue;
      const stream = new AbortController();
      active.set(node, stream);
      start(stream.signal);
    }
  }
  document.addEventListener('visibilitychange', sync, {signal});
  return (card, watch) => {
    if (signal.aborted) return;
    if (watch) visible.set(card, watch);
    else visible.delete(card);
    sync();
  };
}

function buttonPressKey(thing, origin) {
  return JSON.stringify([thing.id, origin]);
}

function recordButtonPress(key, value) {
  buttonPresses.delete(key);
  if (buttonPresses.size >= 100) buttonPresses.delete(buttonPresses.keys().next().value);
  buttonPresses.set(key, buttonActionText(value));
  return buttonPresses.get(key);
}

async function watchButtonPresses(thing, signal, update) {
  const token = state.token;
  let retry = 1000;
  while (!signal.aborted) {
    let changed = false;
    try {
      await readLive(apiURL(thing.id) + '/live', token, signal, event => {
        if (signal.aborted) return;
        if (event.status === 'changed') changed = true;
        if (event.kind !== 'events' || event.name !== 'action') return;
        if (event.status === 'connected') retry = 1000;
        if (event.status === 'value' && typeof event.value === 'string') update(event.value);
      });
    } catch (e) {
      if (signal.aborted) return;
      if (e.status === 401) { showLogin('登录已失效，请重新登录。'); return; }
      if ([403,404,422].includes(e.status)) return;
    }
    if (changed) return;
    await delay(retry, signal);
    retry = Math.min(retry * 2, 30000);
  }
}

function deviceCard(thing, origin, signal, pageSignal) {
  const options = deviceProperties(thing);
  const powerProperties = options.filter(p => p.kind === 'on' && p.readable && p.schema.type === 'boolean');
  const powerProperty = powerProperties.length === 1 ? powerProperties[0] : null;
  const quick = powerProperty?.quick ? powerProperty : null;
  const metrics = options.filter(p => p.metric || (p === powerProperty && !quick)).slice(0, 4);
  const enabled = Boolean(origin && state.token);
  const title = el('h3');
  title.append(link(thing.title, detailURL(thing.id), 'device-link'));
  const head = box('device-head', title);
  const content = box('device-metrics');
  content.hidden = !enabled || !metrics.length;
  const card = box('card device-card stack', head, content);
  let watchButton;
  if (enabled && isZigbeeButton(thing)) {
    const key = buttonPressKey(thing, origin);
    const recent = buttonPresses.get(key);
    const press = el('p', recent ? '最近按键 · ' + recent : '等待按键', 'muted');
    press.setAttribute('role', 'status');
    card.append(press);
    watchButton = streamSignal => watchButtonPresses(thing, streamSignal, value => {
      press.textContent = '最近按键 · ' + recordButtonPress(key, value);
    });
  }
  let visible = false, busy = false, power, powerTime = 0;
  const toggle = quick ? powerSwitch(thing.title + '开关', changePower) : null;
  const quickKey = quick && readingKey(thing, quick);

  function showPower(value, time = 0) {
    power = typeof value === 'boolean' ? value : undefined;
    powerTime = time;
    toggle.update(power, !enabled || Date.now() - time >= 15000, busy);
  }

  async function changePower() {
    if (busy || !enabled || signal.aborted || power === undefined || pendingWrites.has(quickKey)) return;
    const target = !power;
    const needsRefresh = Date.now() - powerTime >= 15000 || readings.get(quickKey)?.value !== power;
    busy = true;
    pendingWrites.add(quickKey);
    toggle.update(power, true, true);
    try {
      if (needsRefresh) {
        await load(quick, showPower, true);
        if (signal.aborted || power === target) return;
        if (power === undefined) {
          deviceFeedback(thing.title + '：无法读取当前开关状态。', true);
          return;
        }
      }
      await request(propertyURL(thing, quick), {method: 'PUT', body: target, signal: pageSignal});
      readings.delete(quickKey);
      const settled = await confirmPower(target, () => power, () => load(quick, showPower, true), signal);
      if (!signal.aborted && !settled) deviceFeedback(thing.title + '：命令已发送，设备尚未回报新状态。');
    } catch (e) {
      if (!signal.aborted) deviceFeedback(thing.title + '写入失败：' + e.message, true);
    } finally {
      busy = false;
      pendingWrites.delete(quickKey);
      showPower(power, powerTime);
    }
  }

  async function load(property, show, force = false) {
    const key = readingKey(thing, property);
    const cached = readings.get(key);
    if (!force && cached && Date.now() - cached.time < (property.quick ? 15000 : 60000)) {
      show(cached.value, cached.time);
      return;
    }
    try {
      const data = await readProperty(thing, property, signal, () => visible || force);
      if (!signal.aborted && data) {
        storeReading(key, data.value);
        show(data.value, Date.now());
      }
    } catch {
      if (!signal.aborted) {
        readings.delete(key);
        show(undefined);
      }
    }
  }

  const jobs = [];
  if (toggle) {
    showPower(undefined);
    head.append(toggle.view);
    jobs.push(() => load(quick, showPower));
  }
  if (metrics.length && enabled) {
    for (const property of metrics) {
      const value = el('strong', '—', 'text-numeric');
      content.append(box('metric flex-column', el('span', property.title, 'muted'), value));
      jobs.push(() => load(property, v => { value.textContent = propertyValue(property, v); }));
    }
  }
  let started = false;
  return {card, watchButton, observe: enabled && jobs.length ? intersecting => {
    visible = intersecting;
    if (!visible) { started = false; return; }
    if (!started) {
      started = true;
      for (const job of jobs) job();
    }
  } : null};
}
const ownerOf = id => state.gateways.find(g => g.ids?.includes(id));
function relSync(ts) {
  if (!ts) return '从未同步';
  const diff = Date.now() - new Date(ts).getTime();
  if (!Number.isFinite(diff) || diff < 0) return new Date(ts).toLocaleString('zh-CN');
  const min = Math.round(diff / 60000);
  if (min < 1) return '刚刚同步';
  if (min < 60) return min + ' 分钟前';
  const hr = Math.round(min / 60);
  if (hr < 24) return hr + ' 小时前';
  return Math.round(hr / 24) + ' 天前';
}
function statBox(value, caption) {
  return box('metric flex-column', el('strong', String(value), 'text-numeric'), el('span', caption, 'muted'));
}
// A source is a trust anchor the operator configured in panel.json: a gateway we
// can sync on demand, or a standalone control address. This page reports the
// health of those inputs — how many devices each provides and when it last
// synced. The devices themselves, with their descriptions, live in the directory.
function sourcesPage(page) {
  page.append(header('来源', '设备从这些受信任的接入点同步而来', [button('刷新', refresh)]));
  if (state.sources === null) { page.append(empty('无法读取来源配置，请刷新。')); return; }
  const grid = box('source-grid');
  for (const gateway of state.gateways) {
    const sync = button('同步设备', async () => {
      sync.disabled = true;
      notice('正在同步 ' + gateway.name + '…');
      try {
        const {data} = await request('/api/gateways/' + encodeURIComponent(gateway.name) + '/sync', {method: 'POST'});
        await refresh();
        notice('同步完成：' + data.imported + ' 个设备，移除 ' + data.removed + ' 个' + (data.skipped ? '，跳过 ' + data.skipped + ' 个不可用设备' : ''));
      } catch (e) { notice(e.message, true); }
      finally { sync.disabled = false; }
    }, 'primary');
    sync.disabled = !state.token;
    const [status, variant] = gateway.error ? ['同步失败', 'danger']
      : !gateway.last_sync ? ['尚未同步', '']
      : gateway.skipped ? ['部分同步', ''] : ['同步成功', 'success'];
    const card = box('card source-card stack compact',
      box('group-head',
        box('stack compact', el('h2', gateway.name), el('p', gateway.url, 'mono muted')),
        badge(status, variant)));
    card.append(box('source-stats',
      statBox(gateway.count ?? (gateway.ids?.length || 0), '已同步设备'),
      statBox(relSync(gateway.last_sync), '最近同步')));
    if (gateway.error) card.append(el('p', '错误：' + gateway.error, 'error'));
    else if (gateway.skipped) card.append(el('p', '有 ' + gateway.skipped + ' 个设备暂不可描述，已跳过', 'muted'));
    card.append(box('toolbar', sync, link('在目录中查看', '#/registry', 'button')));
    grid.append(card);
  }
  const entries = Object.entries(state.sources).filter(([id]) => !ownerOf(id));
  const origins = new Map();
  for (const [id, origin] of entries) {
    if (!origins.has(origin)) origins.set(origin, []);
    origins.get(origin).push(id);
  }
  for (const [origin, ids] of origins) {
    const registered = ids.filter(id => state.things.some(t => t.id === id)).length;
    const card = box('card source-card stack compact',
      box('group-head',
        box('stack compact', el('h2', sourceName(origin, ids[0])), el('p', origin, 'mono muted')),
        badge('独立地址')));
    card.append(box('source-stats', statBox(ids.length, '绑定地址'), statBox(registered + ' / ' + ids.length, '已登记')));
    grid.append(card);
  }
  if (state.gateways.length || origins.size) page.append(grid);
  else page.append(empty('尚未配置来源。请在服务端 panel.json 中配置受信任的设备地址、证书与凭据。'));
  page.append(box('card stack compact', el('h2', '关于来源'),
    el('p', '来源由服务端 panel.json 管理。网关可直接同步设备；独立地址只表示控制通道已获授权，不代表设备在线。单独导入的 Thing Description 在目录页维护。', 'muted')));
}
// The directory is the authoritative catalog of registered Thing Descriptions.
// Each entry shows where it came from (which gateway, a standalone source, or a
// manual import) and what it can do, and can be inspected, edited, or removed.
function sourceLabel(d) {
  const owner = ownerOf(d.id);
  if (owner) return {text: owner.name, variant: 'success'};
  if (state.sources?.[d.id]) return {text: sourceName(state.sources[d.id], d.id), variant: ''};
  return {text: '手动导入', variant: ''};
}
function capabilityText(d) {
  const parts = [];
  const counts = [[Object.keys(d.properties || {}).length, '属性'], [Object.keys(d.actions || {}).length, '动作'], [Object.keys(d.events || {}).length, '事件']];
  for (const [n, name] of counts) if (n) parts.push(n + ' ' + name);
  return parts.join(' · ') || '无能力描述';
}
function registryPage(page) {
  const actions = [button('刷新', refresh)];
  if (state.token) actions.push(button('导入 TD', () => edit(null), 'primary'));
  page.append(header('目录', state.things.length + ' 条注册记录' + (state.token ? '' : ' · 只读'), actions));
  if (!state.things.length) {
    page.append(empty(state.token ? '暂无注册记录。导入一个 Thing Description，或在来源页同步网关。' : '暂无注册记录'));
    return;
  }
  const search = el('input', '', 'input');
  search.type = 'search';
  search.placeholder = '搜索名称、ID 或来源';
  search.setAttribute('aria-label', '搜索注册记录');
  const list = box('card list');
  function render() {
    const needle = search.value.trim().toLowerCase();
    const rows = [...state.things]
      .sort((a, b) => a.title.localeCompare(b.title, 'zh-CN'))
      .filter(d => !needle || [d.title, d.id, sourceLabel(d).text].join(' ').toLowerCase().includes(needle));
    list.replaceChildren();
    if (!rows.length) { list.append(empty('没有匹配的记录')); return; }
    for (const d of rows) {
      const src = sourceLabel(d);
      const controls = box('toolbar');
      if (ownerOf(d.id)) controls.append(badge('自动同步', 'success'));
      else if (state.token) controls.append(button('编辑', () => edit(d)), button('删除', () => remove(d), 'danger'));
      list.append(box('list-item registry-row',
        box('stack compact list-item-content',
          link(d.title, detailURL(d.id), 'device-link'),
          box('registry-meta', badge(src.text, src.variant), el('span', capabilityText(d), 'muted'), el('span', d.id, 'mono muted'))),
        controls));
    }
  }
  search.addEventListener('input', render);
  page.append(box('toolbar', search), list);
  render();
}
async function remove(d) {
  if (!confirm('删除「' + d.title + '」的注册记录？这不会删除物理设备。')) return;
  try { await request(tdURL(d.id), { method: 'DELETE' }); await refresh(); }
  catch (e) { notice(e.message, true); }
}
function edit(d) {
  editedID = d?.id;
  $('registry-title').textContent = d ? '编辑设备描述' : '导入 Thing Description';
  $('description').value = d ? JSON.stringify(d, null, 2) : '';
  msg($('registry-error'), '');
  $('registry-dialog').showModal();
}
function fieldFor(schema, name) {
  let input, read, set;
  if (Array.isArray(schema.enum) || schema.type === 'boolean') {
    const options = schema.enum ?? [false,true];
    input = el('select');
    input.append(new Option('请选择', ''));
    options.forEach((v,i) => input.append(new Option(schema.type === 'boolean' && !schema.enum ? (v ? '是' : '否') : format(v), String(i))));
    input.required = true;
    read = () => options[Number(input.value)];
    set = value => { const i = options.findIndex(v => JSON.stringify(v) === JSON.stringify(value)); input.value = i < 0 ? '' : String(i); };
  } else if (schema.type === 'number' || schema.type === 'integer') {
    input = el('input');
    input.type = 'number';
    for (const [key,attr] of [['minimum','min'],['maximum','max']]) if (typeof schema[key] === 'number') input[attr] = schema[key];
    input.step = typeof schema.multipleOf === 'number' ? String(schema.multipleOf) : schema.type === 'integer' ? '1' : 'any';
    input.required = true;
    read = () => input.valueAsNumber;
    set = value => { if (typeof value === 'number') input.value = String(value); };
  } else if (schema.type === 'string') {
    input = el('input');
    if (typeof schema.minLength === 'number') input.minLength = schema.minLength;
    if (typeof schema.maxLength === 'number') input.maxLength = schema.maxLength;
    read = () => input.value;
    set = value => { if (typeof value === 'string') input.value = value; };
  } else {
    input = el('textarea');
    input.rows = 3;
    input.placeholder = 'JSON';
    input.required = true;
    read = () => JSON.parse(input.value);
    set = value => { input.value = JSON.stringify(value, null, 2); };
  }
  input.classList.add('input');
  input.setAttribute('aria-label', name);
  return { input, set, read: () => { if (!input.reportValidity()) throw new Error('请输入有效值'); return read(); } };
}
function section(title, content) {
  return box('stack', el('h2', title), content);
}
function adjustmentField(property, slider) {
  const input = el('input');
  input.type = slider ? 'range' : 'color';
  input.classList.add('input');
  input.setAttribute('aria-label', property.title);
  if (slider) Object.assign(input, property.range);
  return {
    input,
    read: () => slider ? input.valueAsNumber : rgbNumber(input.value, property.schema.minimum),
    set: value => { input.value = slider ? String(value) : rgbHex(value) ?? ''; },
  };
}
function actionInput(schema, title) {
  const entries = Object.entries(schema.properties || {});
  if (schema.type === 'object' && entries.length && schema.additionalProperties === false) {
    const required = new Set(schema.required || []);
    const fields = entries.map(([name, spec]) => {
      const text = label(name, spec);
      const field = fieldFor(spec, text);
      const include = el('input');
      include.type = 'checkbox';
      const optional = !required.has(name);
      const row = el('label', '', 'field');
      row.append(el('span', text, 'field-label'), field.input);
      if (optional) field.input.disabled = true;
      const option = el('label', '', 'field-check muted');
      option.append(include, '提供' + text);
      include.addEventListener('change', () => { field.input.disabled = !include.checked; });
      return {name, field, include, optional, node: optional ? box('stack compact', option, row) : row};
    });
    return {
      node: box('stack', ...fields.map(f => f.node)),
      inputs: fields.map(f => f.optional ? f.include : f.field.input),
      read: () => Object.fromEntries(fields.filter(f => !f.optional || f.include.checked).map(f => [f.name, f.field.read()])),
    };
  }
  const field = fieldFor(schema, title);
  return {node: field.input, inputs: [field.input], read: field.read};
}
function detailPage(page, thing, signal) {
  const enabled = Boolean(state.token && state.sources?.[thing.id]);
  const source = state.sources?.[thing.id] || '';
  const properties = deviceProperties(thing);
  const actions = Object.entries(thing.actions || {});
  const events = Object.entries(thing.events || {});
  const commonLoaders = [], advancedLoaders = [];
  const onlyQuick = properties.filter(p => p.kind === 'on' && p.readable && p.schema.type === 'boolean').length === 1;
  const main = box('card list');
  const fields = box('card list');
  const advanced = el('details', '', 'card advanced');
  const advancedBody = box('stack advanced-body');
  advanced.append(el('summary', '高级'), advancedBody);
  const liveHandlers = new Map();
  const liveStatus = el('span', '等待连接', 'muted');
  const log = box('list');
  const logEmpty = el('p', '暂无实时事件', 'muted');
  log.append(logEmpty);
  async function loadAll() {
    await Promise.all([...commonLoaders, ...(advanced.open ? advancedLoaders : [])].map(read => read()));
  }
  const refreshButton = button('刷新状态', loadAll);
  refreshButton.disabled = !enabled;
  page.append(header(thing.title, sourceName(source, thing.id), [refreshButton], true));
  if (!enabled) page.append(box('card muted', el('span', '当前仅显示 TD 中的能力。')));
  for (const property of properties) {
    const {name, schema, title, readable, writable} = property;
    if (!readable && !writable && !supportsLive(schema, 'observeproperty')) continue;
    const row = box('property-row', box('stack compact', el('strong', title)));
    if (property.quick && onlyQuick) row.classList.add('property-switch');
    if (!property.main && name !== title) row.firstChild.append(el('span', name, 'mono muted'));
    const value = el('strong', '—', 'value');
    const meta = el('span', readable ? (enabled ? '尚未读取' : '仅定义') : '只写', 'muted');
    const status = el('p', '', 'muted');
    status.setAttribute('role', 'status');
    const inputs = box('toolbar property-inputs');
    row.firstChild.append(box('property-state', value, meta), status);
    msg(status, '');
    if (writable) row.append(inputs);
    (property.main ? main : fields).append(row);

    let field, toggle, save, preview;
    let confirmed, valid = false, busy = false, reading = false, dirty = false, revision = 0;
    const key = readingKey(thing, property);
    const immediate = property.quick && onlyQuick;
    const slider = property.range && property.main;
    const picker = property.rgb && readable;
    function syncControls() {
      if (toggle) {
        toggle.update(valid ? confirmed : undefined, !enabled, busy);
      }
      if (!field) return;
      const needsValue = picker || slider;
      const adjustable = picker ? rgbHex(confirmed) !== undefined : valid && typeof confirmed === 'number';
      field.input.disabled = !enabled || busy || Boolean(needsValue && (!valid || !adjustable));
      save.disabled = field.input.disabled || Boolean(needsValue && !dirty);
    }
    function showValue(v, fromLive = false) {
      ++revision;
      confirmed = v;
      valid = v !== null && v !== undefined && (!immediate || typeof v === 'boolean');
      storeReading(key, v);
      value.textContent = propertyValue(property, v);
      msg(meta, fromLive ? '实时更新' : '');
      if (field && !dirty) {
        field.set(v);
        if (preview) preview.textContent = '';
      }
      syncControls();
    }
    async function read(force = false) {
      if ((!force && (busy || reading)) || signal.aborted || !enabled || !readable) return;
      const started = revision;
      reading = true;
      msg(meta, '读取中…');
      try {
        const data = await readProperty(thing, property, signal);
        if (data && started === revision) showValue(data.value);
      } catch (e) {
        if (!signal.aborted && started === revision) {
          readings.delete(key);
          valid = false;
          msg(meta, (confirmed === undefined ? '读取失败：' : '上次读数 · 刷新失败：') + e.message, true);
          syncControls();
        }
      } finally {
        reading = false;
      }
    }
    async function write(getValue) {
      if (busy || !enabled || signal.aborted || pendingWrites.has(key) || (toggle && !valid)) return;
      let payload;
      try { payload = getValue(); } catch (e) { msg(status, e.message, true); return; }
      busy = true;
      pendingWrites.add(key);
      ++revision;
      syncControls();
      msg(status, toggle ? '' : '正在写入…');
      try {
        await request(propertyURL(thing, property), {method: 'PUT', body: payload, signal});
        if (signal.aborted) return;
        dirty = false;
        readings.delete(key);
        if (toggle) {
          const settled = await confirmPower(payload, () => valid ? confirmed : undefined, () => read(true), signal);
          if (!signal.aborted && !settled) deviceFeedback(thing.title + '：命令已发送，设备尚未回报新状态。');
        } else {
          if (readable) await read(true);
          msg(status, readable && !valid ? '写入已提交，无法确认当前状态。' : readable ? '状态已刷新' : '写入请求成功');
        }
      } catch (e) {
        if (!signal.aborted) {
          if (toggle) deviceFeedback(thing.title + '写入失败：' + e.message, true);
          else msg(status, '写入失败：' + e.message, true);
          if (field && confirmed !== undefined) {
            dirty = false;
            field.set(confirmed);
          }
        }
      } finally {
        busy = false;
        pendingWrites.delete(key);
        if (preview && !dirty) preview.textContent = '';
        syncControls();
      }
    }
    if (immediate) {
      toggle = powerSwitch(title, () => write(() => !confirmed));
      syncControls();
      inputs.append(toggle.view);
    } else if (writable) {
      if (picker || slider) {
        field = adjustmentField(property, slider);
        preview = el('output', '', 'muted');
      } else {
        field = fieldFor(schema, title);
      }
      save = button(picker || slider ? '应用' : '写入', () => write(field.read), 'primary');
      field.input.addEventListener('input', () => {
        dirty = true;
        if (preview) preview.textContent = picker ? field.input.value.toUpperCase() : propertyValue(property, field.read());
        syncControls();
      });
      inputs.append(field.input);
      if (preview) inputs.append(preview);
      inputs.append(save);
    }
    syncControls();
    if (readable && enabled) {
      (property.main ? commonLoaders : advancedLoaders).push(read);
      const cached = readings.get(key);
      if (cached) {
        value.textContent = propertyValue(property, cached.value);
        msg(meta, '上次读数');
      }
    }
    if (enabled && supportsLive(schema, 'observeproperty')) {
      liveHandlers.set('properties:' + name, m => {
        if (m.status === 'value') showValue(m.value, true);
        else if (m.status === 'connected' && (property.main || advanced.open)) read();
        else if (m.status === 'disconnected' && toggle) {
          valid = false;
          msg(meta, '实时连接中断', true);
          syncControls();
        }
      });
    }
  }
  if (main.childElementCount) page.append(section('常用状态和控制', main));
  else page.append(empty('没有可直接显示的常用状态，展开高级可查看设备能力。'));
  if (fields.childElementCount) advancedBody.append(section('其他属性', fields));
  let loadedAdvanced = false;
  advanced.addEventListener('toggle', () => {
    if (advanced.open && !loadedAdvanced) {
      loadedAdvanced = true;
      for (const read of advancedLoaders) read();
    }
  });
  if (actions.length) {
    const card = box('card stack');
    for (const [name,schema] of actions) {
      const row = el('details', '', 'property-control');
      const body = box('stack compact action-body');
      row.append(el('summary', label(name,schema)), body);
      if (schema.description) body.append(el('p',schema.description,'muted'));
      const field = schema.input ? actionInput(schema.input, label(name, schema)) : null;
      const output = el('p','','muted');
      const allowed = enabled && supports(schema,'invokeaction') && schema.synchronous !== false;
      const run = button('执行',async()=>{
        let payload;
        try { payload = field ? field.read() : null; } catch (e) { msg(output, e.message, true); return; }
        if (!confirm('在「' + thing.title + '」上执行「' + label(name, schema) + '」？')) return;
        run.disabled = true;
        msg(output,'执行中…');
        try {
          const {data} = await request(apiURL(thing.id)+'/actions/'+encodeURIComponent(name),{method:'POST',body:payload,signal});
          if (!signal.aborted) msg(output,data?.value == null ? '执行成功' : format(data.value,schema.output));
        } catch(e) { if (!signal.aborted) msg(output,e.message,true); }
        finally { run.disabled = !allowed; }
      },'primary');
      run.disabled = !allowed;
      if (field) {
        if (!allowed) for (const input of field.inputs) input.disabled = true;
        body.append(field.node);
      }
      body.append(box('toolbar', run), output);
      card.append(row);
    }
    advancedBody.append(section('动作',card));
  }
  const info = el('dl', '', 'card key-value');
  for (const [key,val] of [['Thing ID',thing.id],['来源',source || '未绑定'],['类型',Array.isArray(thing['@type']) ? thing['@type'].join(', ') : thing['@type'] || '—'],['描述',thing.description || '—']]) {
    info.append(el('dt', key), el('dd', val || '—'));
  }
  advancedBody.append(section('设备信息',info));
  if (events.length) {
    const card = box('card list');
    for (const [name,schema] of events) {
      const supported = supportsLive(schema,'subscribeevent');
      const status = badge(supported && enabled ? '待订阅' : '仅定义');
      card.append(box('list-item',box('stack compact',el('strong',label(name,schema)),el('span',name,'mono muted')),status));
      if (supported && enabled) liveHandlers.set('events:'+name,m=>{
        if (m.status === 'connected') status.textContent = '已订阅';
        else if (m.status === 'disconnected') status.textContent = '订阅中断';
        else if (m.status === 'value') {
          logEmpty.remove();
          const value = name === 'action' && isZigbeeButton(thing) && typeof m.value === 'string'
            ? recordButtonPress(buttonPressKey(thing, source), m.value) : format(m.value, schema.data);
          log.prepend(box('list-item',box('stack compact list-item-content',el('strong',label(name,schema)),el('span',value,'wrap')),el('time',new Date().toLocaleTimeString('zh-CN',{hour12:false}),'muted')));
          while(log.childElementCount > 100) log.lastChild.remove();
        }
      });
    }
    card.append(el('p','仅记录本次打开页面期间收到的事件，断线期间不补发。','muted'));
    card.append(box('group-head',el('h3','实时记录'),button('清空',()=>{log.replaceChildren(logEmpty);},'ghost')),log);
    advancedBody.append(section('事件',card));
  }
  const raw = el('details','','card');
  raw.append(el('summary','Thing Description'),el('pre',JSON.stringify(thing,null,2),'log td-preview'));
  if (state.token && !ownerOf(thing.id)) raw.append(button('在目录中编辑',()=>edit(thing)));
  else if (ownerOf(thing.id)) raw.append(link('在来源页同步描述','#/sources'));
  advancedBody.append(raw);
  page.append(advanced);
  loadAll();
  if (liveHandlers.size) {
    advancedBody.prepend(box('toolbar',el('strong','实时订阅'),liveStatus));
    const token = state.token;
    (async()=>{
      let retry = 1000;
      let changed = false;
      while (!signal.aborted && !changed) {
        msg(liveStatus,'连接中…');
        const connected = new Set();
        try {
          await readLive(apiURL(thing.id)+'/live',token,signal,m=>{
            if (signal.aborted) return;
            if (m.status === 'changed') { changed = true; return; }
            const key = m.kind+':'+m.name;
            if (!liveHandlers.has(key)) return;
            if (m.status === 'connected') { connected.add(key); retry=1000; }
            if (m.status === 'disconnected') connected.delete(key);
            msg(liveStatus,connected.size+' / '+liveHandlers.size+' 已订阅',connected.size!==liveHandlers.size);
            liveHandlers.get(key)(m);
          });
        } catch(e) {
          if (signal.aborted) return;
          if (e.status === 401) { showLogin('登录已失效，请重新登录。'); return; }
          if ([403,404,422].includes(e.status)) { msg(liveStatus,'无法订阅，请返回设备列表刷新描述。',true); return; }
        }
        if (signal.aborted) return;
        for (const handle of liveHandlers.values()) handle({status:'disconnected'});
        if (changed) { msg(liveStatus,'设备描述已变化，请返回设备列表刷新。',true); return; }
        msg(liveStatus,'连接中断，正在重试（事件可能遗漏）',true);
        await delay(retry,signal);
        retry=Math.min(retry*2,30000);
      }
    })();
  }
}
$('login-form').addEventListener('submit',e=>{e.preventDefault();login($('token').value);});
$('logout').addEventListener('click',()=>showLogin());
$('session-retry').addEventListener('click',()=>login(storedToken(), true));
$('cancel-edit').addEventListener('click',()=>$('registry-dialog').close());
window.addEventListener('hashchange', () => { notice(''); route(); });
$('registry-form').addEventListener('submit',async e=>{
  e.preventDefault();
  const save = e.submitter;
  save.disabled = true;
  try {
    const td = JSON.parse($('description').value);
    if (!td || typeof td !== 'object' || Array.isArray(td) || (td.id !== undefined && typeof td.id !== 'string')) throw new Error('请输入有效的 TD 对象');
    if (editedID && td.id !== editedID) throw new Error('编辑时不能修改 Thing ID');
    const result = await request(td.id ? tdURL(td.id) : '/things',{method:td.id?'PUT':'POST',body:td});
    $('registry-dialog').close();
    await refresh();
    const id = td.id ?? (result.location?.startsWith('/things/') ? decodeURIComponent(result.location.slice(8)) : '');
    if (id) location.hash = detailURL(id);
  } catch(err) { msg($('registry-error'),err.message,true); }
  finally { save.disabled = false; }
});
login(storedToken(), true);
setInterval(() => {
  if ($('panel').hidden || document.hidden || pendingWrites.size || $('registry-dialog').open ||
      state.route?.id || document.activeElement?.matches('input,textarea,select,button')) return;
  refresh(true);
}, 15000);
