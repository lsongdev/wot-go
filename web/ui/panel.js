import { label, sourceName, format, supports, filterThings, groups, supportsLive } from './model.mjs';
import { readLive, delay } from './live.mjs';

const $ = id => document.getElementById(id);
const sessionKey = 'wot-panel-token';
const state = { token: '', session: 0, things: [], sources: null, gateways: [], route: null, query: '', filter: '', loading: false };
let pageScope = new AbortController();
let editedID;
const el = (tag, text = '', cls = '') => {
  const n = document.createElement(tag);
  n.textContent = text;
  if (cls) n.className = cls;
  return n;
};
const box = (cls, ...children) => {
  const n = el('div', '', cls);
  n.append(...children);
  return n;
};
const button = (text, run, cls = '') => {
  const b = el('button', text, cls);
  b.type = 'button';
  b.addEventListener('click', run);
  return b;
};
const link = (text, href, cls = '') => {
  const a = el('a', text, cls);
  a.href = href;
  return a;
};
const badge = (text, cls = '') => el('span', text, 'badge ' + cls);
const empty = text => el('div', text, 'empty');
const msg = (n, text, error = false) => {
  n.textContent = text;
  n.hidden = !text;
  n.classList.toggle('error', error);
};
const notice = (text, error = false) => msg($('notice'), text, error);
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
  $('panel').hidden = true;
  $('login').hidden = false;
  $('login-submit').disabled = false;
  $('retry').hidden = true;
  $('token').value = '';
  msg($('login-message'), text, Boolean(text));
  $('token').focus();
}
async function login(credential) {
  $('login-submit').disabled = true;
  $('retry').hidden = true;
  msg($('login-message'), '正在连接…');
  try {
    const { data } = await request('/things', { credential });
    if (!Array.isArray(data)) throw new Error('目录响应无效');
    ++state.session;
    state.token = credential;
    state.things = data;
    rememberToken(credential);
    $('token').value = '';
    $('login').hidden = true;
    $('panel').hidden = false;
    $('logout').hidden = !credential;
    await loadSources();
    route();
  } catch (e) {
    if (e.status === 401) {
      rememberToken('');
      msg($('login-message'), credential ? '管理令牌无效，请重试。' : '');
    } else {
      msg($('login-message'), '无法连接注册中心，请重试。', true);
      $('retry').hidden = false;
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
    if (session !== state.session) return;
    if (silent !== true || state.sources === null) notice(state.sources === null ? '未能读取来源配置。' : '', state.sources === null);
    route();
  } catch (e) {
    if (session === state.session && silent !== true) notice(e.message, true);
  } finally {
    if (session === state.session) state.loading = false;
  }
}
function header(title, subtitle, actions = [], back) {
  const text = box('stack compact');
  if (back) text.append(link('‹ 设备', '#/', 'back'));
  text.append(el('h1', title), el('p', subtitle, 'muted'));
  return box('page-header', text, box('toolbar', ...actions));
}
function stat(label, value, hint = '') {
  return box('card stat', el('span', label, 'muted'), el('strong', String(value)), el('span', hint, 'muted'));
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
  for (const a of document.querySelectorAll('[data-nav]')) {
    if (a.dataset.nav === section) a.setAttribute('aria-current', 'page');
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
  const bound = state.things.filter(d => state.sources?.[d.id]).length;
  page.append(header('设备', '统一查看和控制已注册的 WoT 设备', [button('刷新', refresh)]),
    box('stats', stat('已注册', state.things.length, 'Thing Descriptions'), stat('已绑定', state.sources === null ? '—' : bound, '已配置控制来源'), stat('来源', state.sources === null ? '—' : new Set(Object.values(state.sources)).size, '网关地址')));
  const search = el('input');
  search.type = 'search';
  search.placeholder = '搜索名称、能力或来源';
  search.setAttribute('aria-label', '搜索设备');
  search.value = state.query;
  const filters = box('segmented');
  const list = box('stack');
  function update() {
    list.replaceChildren();
    for (const b of filters.children) b.setAttribute('aria-pressed', String(b.dataset.value === state.filter));
    const visible = filterThings(state.things, state.sources, state.query, state.filter);
    if (!visible.length) {
      list.append(empty(state.things.length ? '没有匹配的设备' : '暂无设备。前往目录导入 TD，或接入网关来源。'));
      if (!state.things.length) list.append(box('toolbar', link('打开目录', '#/registry', 'button'), link('查看来源', '#/sources', 'button')));
      return;
    }
    for (const [origin, devices] of groups(visible, state.sources)) {
      const title = sourceName(origin, devices[0].id);
      const grid = box('device-grid');
      for (const d of devices) {
        const a = link('', detailURL(d.id), 'card device-card');
        const properties = Object.entries(d.properties || {});
        const capabilities = properties.slice(0, 4).map(([name,schema]) => label(name,schema));
        const count = properties.length + Object.keys(d.actions || {}).length + Object.keys(d.events || {}).length;
        a.append(box('device-head', box('stack compact', el('strong', d.title), el('span', title, 'muted')), el('span', '›', 'arrow')),
          el('p', capabilities.join(' · ') || (count ? count + ' 项能力' : '设备描述'), 'capabilities'),
          box('device-foot', badge(origin ? '已绑定' : state.sources === null ? '来源未知' : '未绑定', origin ? 'good' : ''), el('span', count + ' 项能力', 'muted')));
        grid.append(a);
      }
      list.append(box('group-head', el('h2', title), el('span', origin || '', 'muted')), grid);
    }
  }
  for (const [value,text] of [['','全部'],['bound','已绑定'],['unbound','未绑定']]) {
    const b = button(text, () => { state.filter = value; update(); });
    b.dataset.value = value;
    filters.append(b);
  }
  search.addEventListener('input', () => { state.query = search.value; update(); });
  page.append(box('toolbar', search, filters), list);
  update();
}
const ownerOf = id => state.gateways.find(g => g.ids?.includes(id));
function sourcesPage(page) {
  page.append(header('来源', '设备控制使用管理员配置的受信任网关', [button('刷新', refresh)]));
  if (state.sources === null) { page.append(empty('无法读取来源配置，请刷新。')); return; }
  for (const gateway of state.gateways) {
    const sync = button('同步设备',async()=>{
      sync.disabled = true;
      notice('正在同步 ' + gateway.name + '…');
      try {
        const {data} = await request('/api/gateways/'+encodeURIComponent(gateway.name)+'/sync',{method:'POST'});
        await refresh();
        notice('同步完成：' + data.imported + ' 个设备，移除 ' + data.removed + ' 个' + (data.skipped ? '，跳过 ' + data.skipped + ' 个不可用设备' : ''));
      } catch(e) { notice(e.message,true); }
      finally { sync.disabled = false; }
    },'primary');
    sync.disabled = !state.token;
    const card = box('card stack',box('group-head',box('stack compact',el('h2',gateway.name),el('p',gateway.url,'mono muted')),sync),badge(gateway.count + ' 个已同步设备'));
    if (gateway.last_sync) card.append(el('p','最近同步：' + new Date(gateway.last_sync).toLocaleString('zh-CN'),'muted'));
    if (gateway.error) card.append(el('p','同步失败：' + gateway.error,'error'));
    else if (gateway.skipped) card.append(el('p','部分设备暂不可描述：' + gateway.skipped,'muted'));
    for (const id of gateway.ids || []) {
      const d = state.things.find(t => t.id === id);
      if (d) card.append(box('list-row',link(d.title,detailURL(id)),el('span',Object.keys(d.properties || {}).length+' 项属性','muted')));
    }
    page.append(card);
  }
  const entries = Object.entries(state.sources).filter(([id])=>!ownerOf(id));
  const origins = new Map();
  for (const [id,origin] of entries) {
    if (!origins.has(origin)) origins.set(origin, []);
    origins.get(origin).push(id);
  }
  if (!entries.length && !state.gateways.length) page.append(empty('尚未配置来源。请在服务端 panel.json 中配置受信任的设备地址、证书与凭据。'));
  for (const [origin,ids] of origins) {
    const card = box('card stack', box('group-head', el('h2', sourceName(origin, ids[0])), badge(ids.length + ' 个绑定')), el('p', origin, 'mono muted'));
    for (const id of ids) {
      const d = state.things.find(t => t.id === id);
      card.append(box('list-row', d ? link(d.title, detailURL(id)) : el('span', id, 'mono'), badge(d ? '已注册' : '待注册', d ? 'good' : '')));
    }
    page.append(card);
  }
  page.append(box('card stack compact', el('h2', '来源与目录'), el('p', '已绑定只表示控制地址已获授权，不表示设备在线。来源配置由服务端管理。已配置网关可以直接同步设备，单独导入 TD 则在目录页完成。', 'muted')));
}
function registryPage(page) {
  const actions = [button('刷新', refresh)];
  if (state.token) actions.push(button('导入 TD', () => edit(null), 'primary'));
  page.append(header('目录', state.token ? '管理注册记录，不会删除物理设备' : '只读目录 · 未配置管理令牌', actions));
  if (!state.things.length) { page.append(empty('暂无注册记录')); return; }
  const card = box('card list');
  for (const d of [...state.things].sort((a,b) => a.title.localeCompare(b.title, 'zh-CN'))) {
    const controls = box('toolbar');
    const owner = ownerOf(d.id);
    if (owner) controls.append(badge(owner.name + ' · 自动同步'));
    else if (state.token) controls.append(button('编辑', () => edit(d)), button('删除', () => remove(d), 'danger quiet'));
    card.append(box('list-row', box('stack compact grow', link(d.title, detailURL(d.id)), el('span', d.id, 'mono muted')), controls));
  }
  page.append(card);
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
  input.setAttribute('aria-label', name);
  return { input, set, read: () => { if (!input.reportValidity()) throw new Error('请输入有效值'); return read(); } };
}
function section(title, content) {
  return box('stack', el('h2', title), content);
}
function detailPage(page, thing, signal) {
  const enabled = Boolean(state.token && state.sources?.[thing.id]);
  const source = state.sources?.[thing.id] || '';
  const properties = Object.entries(thing.properties || {});
  const actions = Object.entries(thing.actions || {});
  const events = Object.entries(thing.events || {});
  const loaders = [];
  const liveHandlers = new Map();
  const liveStatus = el('span','等待连接','muted');
  const log = box('list');
  const logEmpty = el('p','暂无实时事件','muted');
  log.append(logEmpty);
  let refreshing = false;
  async function loadAll() {
    if (refreshing || signal.aborted) return;
    refreshing = true;
    let index = 0;
    await Promise.all(Array.from({ length: Math.min(4,loaders.length) }, async () => {
      while (index < loaders.length && !signal.aborted) await loaders[index++]();
    }));
    refreshing = false;
  }
  page.append(header(thing.title, sourceName(source, thing.id) + ' · ' + (enabled ? '已绑定控制来源' : '仅查看描述'), [button('刷新状态', loadAll)], true));
  if (!enabled) page.append(box('card muted', el('span', '尚未授权设备控制，当前仅显示 TD 中的能力。')));
  const controls = box('card stack');
  const states = box('card list');
  const columns = box('detail-columns');
  const left = box('stack'), right = box('stack');
  for (const [name,schema] of properties) {
    const title = label(name,schema);
    const readable = supports(schema,'readproperty');
    const writable = supports(schema,'writeproperty');
    const row = box('list-row', box('stack compact grow', el('strong', title), el('span', name, 'mono muted')));
    const value = el('strong','—','value');
    const meta = el('span', readable ? (enabled ? '尚未读取' : '未绑定') : '不可读取','muted');
    row.append(box('stack compact align-end',value,meta));
    states.append(row);
    let field, toggle, busy = false, revision = 0;
    const observable = supportsLive(schema,'observeproperty');
    const liveMeta = el('span',observable ? '待订阅' : '', 'muted');
    row.lastChild.append(liveMeta);
    const control = box('property-control stack compact');
    const status = el('p','','muted');
    const inputs = box('toolbar');
    function showValue(v, fromLive = false) {
      ++revision;
      value.textContent = format(v,schema);
      msg(meta, (fromLive ? '更新于 ' : '读取于 ') + new Date().toLocaleTimeString('zh-CN',{hour12:false}));
      if (field && !field.input.matches(':focus') && !field.dirty) field.set(v);
      if (toggle && typeof v === 'boolean') {
        toggle.setAttribute('aria-checked',String(v));
        toggle.textContent = v ? '开启' : '关闭';
        toggle.disabled = !enabled || busy;
      }
    }
    const endpoint = apiURL(thing.id) + '/properties/' + encodeURIComponent(name);
    async function read(force = false) {
      if ((!force && busy) || signal.aborted || !enabled || !readable) return;
      const started = revision;
      msg(meta,'读取中…');
      try {
        const { data } = await request(endpoint,{signal});
        if (!signal.aborted && started === revision) showValue(data.value);
      } catch (e) {
        if (!signal.aborted && started === revision) { msg(meta,'读取失败：' + e.message,true); if (toggle) { toggle.removeAttribute('aria-checked'); toggle.textContent = '状态未知'; toggle.disabled = true; } }
      }
    }
    async function write(getValue) {
      if (busy || !enabled || signal.aborted) return;
      let payload;
      try { payload = getValue(); } catch(e) { msg(status,e.message,true); return; }
      busy = true;
      for (const input of inputs.querySelectorAll('button,input,select,textarea')) input.disabled = true;
      msg(status,'正在写入…');
      try {
        await request(endpoint,{method:'PUT',body:payload,signal});
        if (!signal.aborted) {
          msg(status,'写入请求成功');
          if (field) field.dirty = false;
          if (readable) await read(true);
        }
      } catch (e) { if (!signal.aborted) msg(status,e.message,true); }
      finally {
        busy = false;
        for (const input of inputs.querySelectorAll('button,input,select,textarea')) input.disabled = !enabled;
        if (toggle && !['true','false'].includes(toggle.getAttribute('aria-checked'))) toggle.disabled = true;
      }
    }
    if (writable) {
      control.append(box('group-head',el('strong',title),schema.unit ? el('span',schema.unit,'muted') : el('span','')));
      if (schema.type === 'boolean' && readable && !schema.enum) {
        toggle = button('等待读取',()=>write(()=>toggle.getAttribute('aria-checked') !== 'true'),'toggle');
        toggle.setAttribute('role','switch');
        toggle.setAttribute('aria-label',title);
        toggle.disabled = true;
        inputs.append(toggle);
      } else {
        field = fieldFor(schema,title);
        field.input.addEventListener('input',()=>{field.dirty=true;});
        const save = button('写入',()=>write(()=>field.read()),'primary');
        field.input.disabled = save.disabled = !enabled;
        inputs.append(field.input,save);
      }
      control.append(inputs,status);
      controls.append(control);
    }
    if (readable && enabled) loaders.push(read);
    if (observable && enabled) {
      liveHandlers.set('properties:'+name, m => {
        if (m.status === 'value') { showValue(m.value,true); msg(liveMeta,'实时'); }
        else if (m.status === 'connected') { msg(liveMeta,'实时'); if (readable) read(); }
        else { msg(liveMeta,'订阅中断',true); }
      });
    }
  }
  if (controls.childElementCount) left.append(section('控制',controls));
  if (properties.length) left.append(section('状态',states));
  if (actions.length) {
    const card = box('card stack');
    for (const [name,schema] of actions) {
      const row = box('property-control stack compact',el('strong',label(name,schema)));
      if (schema.description) row.append(el('p',schema.description,'muted'));
      const field = schema.input ? fieldFor(schema.input,label(name,schema)) : null;
      const output = el('p','','muted');
      const allowed = enabled && supports(schema,'invokeaction') && schema.synchronous !== false;
      const run = button('执行',async()=>{
        run.disabled = true;
        msg(output,'执行中…');
        try {
          const {data} = await request(apiURL(thing.id)+'/actions/'+encodeURIComponent(name),{method:'POST',body:field ? field.read() : null,signal});
          if (!signal.aborted) msg(output,data?.value == null ? '执行成功' : format(data.value,schema.output));
        } catch(e) { if (!signal.aborted) msg(output,e.message,true); }
        finally { run.disabled = !allowed; }
      },'primary');
      run.disabled = !allowed;
      if(field) field.input.disabled = !allowed;
      row.append(box('toolbar',...(field ? [field.input,run] : [run])),output);
      card.append(row);
    }
    left.append(section('动作',card));
  }
  const info = box('card list');
  for (const [key,val] of [['Thing ID',thing.id],['来源',source || '未绑定'],['类型',Array.isArray(thing['@type']) ? thing['@type'].join(', ') : thing['@type'] || '—'],['描述',thing.description || '—']]) {
    info.append(box('list-row',el('span',key,'muted'),el('span',val || '—','wrap')));
  }
  right.append(section('设备信息',info));
  if (events.length) {
    const card = box('card list');
    for (const [name,schema] of events) {
      const supported = supportsLive(schema,'subscribeevent');
      const status = badge(supported && enabled ? '待订阅' : '仅定义');
      card.append(box('list-row',box('stack compact',el('strong',label(name,schema)),el('span',name,'mono muted')),status));
      if (supported && enabled) liveHandlers.set('events:'+name,m=>{
        if (m.status === 'connected') status.textContent = '已订阅';
        else if (m.status === 'disconnected') status.textContent = '订阅中断';
        else if (m.status === 'value') {
          logEmpty.remove();
          log.prepend(box('list-row',box('stack compact grow',el('strong',label(name,schema)),el('span',format(m.value,schema.data),'wrap')),el('time',new Date().toLocaleTimeString('zh-CN',{hour12:false}),'muted')));
          while(log.childElementCount > 100) log.lastChild.remove();
        }
      });
    }
    card.append(el('p','仅记录本次打开页面期间收到的事件，断线期间不补发。','muted'));
    card.append(box('group-head',el('h3','实时记录'),button('清空',()=>{log.replaceChildren(logEmpty);},'quiet')),log);
    right.append(section('事件',card));
  }
  const raw = el('details','','card');
  raw.append(el('summary','Thing Description'),el('pre',JSON.stringify(thing,null,2)));
  if (state.token && !ownerOf(thing.id)) raw.append(button('在目录中编辑',()=>edit(thing)));
  else if (ownerOf(thing.id)) raw.append(link('在来源页同步描述','#/sources'));
  right.append(raw);
  if (!left.childElementCount) left.append(empty('此设备没有可操作的属性或动作。'));
  columns.append(left,right);
  page.append(columns);
  loadAll();
  if (liveHandlers.size) {
    page.insertBefore(box('toolbar',el('strong','实时订阅'),liveStatus),columns);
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
$('retry').addEventListener('click',()=>login(storedToken()));
$('cancel-edit').addEventListener('click',()=>$('registry-dialog').close());
window.addEventListener('hashchange',route);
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
login(storedToken());
setInterval(() => {
  if ($('panel').hidden || document.hidden || $('registry-dialog').open ||
      state.route?.id || document.activeElement?.matches('input,textarea,select,button')) return;
  refresh(true);
}, 15000);
