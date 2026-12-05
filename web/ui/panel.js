const locale = document.documentElement.lang;
const $ = id => document.getElementById(id);
const sessionKey = 'wot-panel-token';
function storedToken() {
  try { return sessionStorage.getItem(sessionKey) ?? ''; }
  catch { return ''; }
}
function rememberToken(value) {
  try {
    if (value) sessionStorage.setItem(sessionKey, value);
    else sessionStorage.removeItem(sessionKey);
  } catch {
    // Storage can be disabled. This page still supports an in-memory login.
  }
}
let token = '';
let session = 0;
let things = [];
let sources = null;
const message = (element, value, error = false) => {
  element.hidden = !value;
  element.textContent = value;
  element.dataset.state = error ? 'error' : 'ok';
};
function node(tag, value = '', className = '') {
  const el = document.createElement(tag);
  el.textContent = value;
  el.className = className;
  return el;
}
function button(label, fn) {
  const b = node('button', label);
  b.type = 'button';
  b.addEventListener('click', fn);
  return b;
}
async function request(path, method = 'GET', body, probeToken) {
  const current = session;
  const credential = probeToken ?? token;
  const headers = { Accept: 'application/json' };
  if (credential) headers.Authorization = 'Bearer ' + credential;
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), 15000);
  const response = await fetch(path, {
    method, headers, body: body === undefined ? undefined : JSON.stringify(body),
    redirect: 'error', credentials: 'omit', signal: controller.signal,
  }).finally(() => clearTimeout(timeout));
  if (probeToken === undefined && current !== session) throw new Error('登录状态已变更。');
  if (!response.ok) {
    if (probeToken === undefined && response.status === 401) showLogin('登录已失效，请重新输入管理令牌。');
    const data = await response.json().catch(() => ({}));
    const error = new Error(data.error || data.detail || `HTTP ${response.status}`);
    error.status = response.status;
    throw error;
  }
  return response;
}
function showLogin(text = '') {
  token = '';
  rememberToken('');
  ++session;
  things = [];
  sources = null;
  $('search').value = '';
  $('list').replaceChildren();
  $('detail').replaceChildren();
  $('count').textContent = '';
  message($('announcement'), '');
  $('registry-dialog').close();
  $('description').value = '';
  $('panel').hidden = true;
  $('login').hidden = false;
  $('retry').hidden = true;
  $('login-submit').disabled = false;
  $('token').value = '';
  message($('login-message'), text, Boolean(text));
  $('token').focus();
}
async function checkAccess(credential = '') {
  const anonymous = credential === '';
  const submit = $('login-submit');
  submit.disabled = true;
  $('retry').hidden = true;
  message($('login-message'), '正在检查访问权限…');
  try {
    const list = await (await request('/things', 'GET', undefined, credential)).json();
    if (!Array.isArray(list)) throw new Error('Invalid registry response');
    token = credential;
    rememberToken(credential);
    ++session;
    $('token').value = '';
    $('logout').hidden = anonymous;
    $('advanced').hidden = anonymous;
    $('login').hidden = true;
    $('panel').hidden = false;
    await renderThings(list);
  } catch (error) {
    if (error.status === 401) {
      if (!anonymous) {
        rememberToken('');
        $('token').value = '';
      }
      message($('login-message'), anonymous ? '' : '管理令牌无效，请重试。', !anonymous);
      if (!anonymous) $('token').focus();
    } else {
      message($('login-message'), '暂时无法连接注册中心，请重试。', true);
      $('retry').hidden = !anonymous && !storedToken();
    }
  } finally {
    submit.disabled = !$('retry').hidden && !storedToken();
  }
}
function sourceLabel(id) {
  const origin = sources?.[id];
  if (!origin) return sources === null ? '来源未确认' : '未绑定来源';
  if (id.startsWith('urn:zigbee-go:')) return 'Zigbee 网关';
  if (id.startsWith('urn:mihome-go:')) return '米家网关';
  return origin;
}
const propertyLabels = { temperature: '温度', humidity: '湿度', on: '开关', contact: '门窗状态', brightness: '亮度' };
function renderList() {
  const needle = $('search').value.toLocaleLowerCase(locale).trim();
  const shown = things.filter(td => [td.title, td.id, sourceLabel(td.id)].join(' ').toLocaleLowerCase(locale).includes(needle));
  $('count').textContent = things.length ? (needle ? `${shown.length} / ${things.length} 台设备` : `${things.length} 台设备`) : '';
  $('search').disabled = !things.length;
  $('list').replaceChildren();
  if (!shown.length) {
    const empty = node('div', '', 'empty');
    const noSources = sources !== null && !Object.keys(sources).length;
    const title = things.length ? '没有匹配的设备' :
      sources === null ? '暂时无法确认网关来源' : noSources ? '尚未接入网关' : '暂无已注册设备';
    empty.append(node('h2', title));
    if (things.length) empty.append(button('清除搜索', () => { $('search').value = ''; renderList(); }));
    else if (noSources) empty.append(node('p', '管理员接入 Zigbee 或米家网关后，获准的设备会显示在这里。', 'muted'));
    else if (sources !== null) empty.append(node('p', '已配置网关来源，正在等待设备注册。', 'muted'));
    $('list').append(empty);
    return;
  }
  const groups = new Map();
  for (const td of shown) {
    const origin = sources?.[td.id] ?? '';
    if (!groups.has(origin)) groups.set(origin, []);
    groups.get(origin).push(td);
  }
  for (const devices of groups.values()) {
    const group = node('section', '', 'source-group');
    const heading = node('h2', sourceLabel(devices[0].id));
    const grid = node('div', '', 'device-grid');
    for (const td of devices.sort((a,b) => a.title.localeCompare(b.title, locale))) {
      const row = node('a', '', 'device-row');
      row.href = '#/device/' + encodeURIComponent(td.id);
      const names = Object.keys(td.properties || {}).map(name => propertyLabels[name] || name);
      const summary = names.length ? names.join(' · ') : '设备描述';
      const label = node('div');
      label.append(node('strong', td.title), node('span', summary, 'muted'));
      const arrow = node('span', '›', 'arrow');
      arrow.setAttribute('aria-hidden', 'true');
      row.append(label, arrow);
      grid.append(row);
    }
    group.append(heading, grid);
    $('list').append(group);
  }
}
function renderRoute() {
  if ($('panel').hidden) return;
  let id = '';
  if (location.hash.startsWith('#/device/')) {
    try { id = decodeURIComponent(location.hash.slice('#/device/'.length)); } catch { /* invalid route */ }
  }
  const td = things.find(d => d.id === id);
  $('overview').hidden = Boolean(td);
  $('detail').hidden = !td;
  if (td) showThing(td);
  else {
    $('detail').replaceChildren();
    renderList();
  }
}
async function renderThings(list) {
  things = list;
  const current = session;
  try {
    const grouped = await (await request('/api/sources')).json();
    if (current !== session) return;
    sources = grouped;
  } catch {
    if (current !== session) return;
    sources = null;
    message($('announcement'), '未能加载网关来源。请刷新列表重试。', true);
  }
  renderRoute();
}
async function refresh() {
  const current = session;
  const control = $('refresh-list');
  control.disabled = true;
  try {
    message($('announcement'), '正在刷新设备列表…');
    const list = await (await request('/things')).json();
    if (current !== session) return;
    message($('announcement'), '');
    await renderThings(list);
  } catch {
    if (current === session) message($('announcement'), '无法加载设备列表。请刷新重试。', true);
  } finally {
    control.disabled = false;
  }
}
function inputFor(schema, label) {
  if (!schema) return { value: () => null };
  let input;
  let value;
  if (Array.isArray(schema.enum) || schema.type === 'boolean') {
    const options = schema.enum ?? [false, true];
    input = document.createElement('select');
    options.forEach((v, i) => {
      const option = node('option', JSON.stringify(v));
      option.value = i;
      input.append(option);
    });
    value = () => options[Number(input.value)];
  } else if (schema.type === 'number' || schema.type === 'integer') {
    input = document.createElement('input');
    input.type = 'number';
    for (const bound of ['min', 'max']) {
      const v = schema[bound === 'min' ? 'minimum' : 'maximum'];
      if (typeof v === 'number') input[bound] = v;
    }
    input.step = schema.type === 'integer' ? '1' : 'any';
    input.required = true;
    value = () => input.valueAsNumber;
  } else if (schema.type === 'string') {
    input = document.createElement('input');
    value = () => input.value;
  } else {
    input = document.createElement('textarea');
    input.rows = 3;
    input.placeholder = schema.type === 'array' ? '[]' : 'JSON';
    value = () => JSON.parse(input.value);
  }
  input.setAttribute('aria-label', label);
  return {
    input,
    value: () => {
      if (!input.reportValidity()) throw new Error('请输入符合描述的值。');
      return value();
    },
  };
}
function affordance(name, spec, kind, base, enabled) {
  const card = node('article', '', 'affordance');
  const label = spec.title || propertyLabels[name] || name;
  card.append(node('h3', label));
  if (spec.description) card.append(node('p', spec.description, 'muted'));
  if (kind === 'events') return card;
  const endpoint = base + '/' + kind + '/' + encodeURIComponent(name);
  const output = node('output');
  output.setAttribute('role', 'status');
  const operations = node('div', '', 'operations');
  const perform = (label, operation) => {
    const execute = async () => {
      const buttons = [...operations.querySelectorAll('button')];
      buttons.forEach(b => b.disabled = true);
      message(output, '请求中…');
      try {
        const response = await operation();
        const data = response.status === 204 ? undefined : await response.json();
        const unit = { 'degree Celsius': '°C', percent: '%' }[spec.unit] || spec.unit || '';
        const value = data === undefined ? '已保存' : typeof data.value === 'number' ? `${data.value}${unit ? ' ' + unit : ''}` : JSON.stringify(data.value);
        message(output, value);
        if (label === '刷新读数') message(freshness, '最近读取 ' + new Date().toLocaleTimeString(locale, { hour: '2-digit', minute: '2-digit' }) + ' · 设备上报时间未知');
      } catch (error) {
        message(output, label === '刷新读数' ? '暂时无法读取，请重试。' : error.message, true);
        if (label === '刷新读数') message(freshness, '');
      } finally {
        buttons.forEach(b => b.disabled = !enabled);
      }
    };
    const control = button(label, execute);
    control.disabled = !enabled;
    operations.append(control);
    return execute;
  };
  const freshness = node('p', '', 'muted freshness');
  let initialRead;
  if (kind === 'properties') {
    if (!spec.writeOnly) initialRead = perform('刷新读数', () => request(endpoint));
    if (!spec.readOnly) {
      const field = inputFor(spec, label);
      card.append(field.input);
      perform('写入', () => request(endpoint, 'PUT', field.value()));
    }
  } else {
    const field = inputFor(spec.input, label);
    if (field.input) card.append(field.input);
    perform('执行', () => request(endpoint, 'POST', field.value()));
  }
  card.append(output, freshness, operations);
  if (enabled && name === 'temperature' && initialRead) initialRead();
  if (kind === 'properties') output.classList.add('reading');
  return card;
}
function showThing(td) {
  const hero = node('header', '', 'detail-header');
  const back = node('a', '‹ 返回设备', 'back');
  back.href = '#/';
  hero.append(back, node('h1', td.title), node('p', sourceLabel(td.id), 'muted'));
  if (td.description) hero.append(node('p', td.description));
  const enabled = Boolean(sources?.[td.id]);
  if (!enabled) hero.append(node('p', '此设备暂时只能查看描述。', 'muted'));
  $('detail').replaceChildren(hero);
  for (const [kind, title] of [['properties', '属性'], ['actions', '操作'], ['events', '事件定义']]) {
    const entries = Object.entries(td[kind] || {});
    if (!entries.length) continue;
    const cards = node('div', '', 'cards');
    cards.append(...entries.map(([key, spec]) => affordance(key, spec, kind, '/api/things/' + encodeURIComponent(td.id), enabled)));
    $('detail').append(node('h2', title), cards);
  }
  if (token) {
    const advanced = node('details', '', 'advanced');
    advanced.append(node('summary', '高级设置'), node('p', td.id, 'muted'),
      button('编辑 TD', () => edit(td)), button('删除注册记录', async () => {
        if (!window.confirm('删除这条设备注册记录？')) return;
        try {
          await request('/things/' + encodeURIComponent(td.id), 'DELETE');
          location.hash = '#/';
          await refresh();
        } catch (error) {
          message($('announcement'), error.message, true);
        }
      }));
    $('detail').append(advanced);
  }
}
function edit(td) {
  $('registry-title').textContent = td ? '编辑 TD' : '手动导入 TD';
  $('description').value = td ? JSON.stringify(td, null, 2) : '';
  message($('registry-error'), '');
  $('registry-dialog').showModal();
}
$('new').addEventListener('click', () => edit(null));
$('search').addEventListener('input', renderList);
$('logout').addEventListener('click', () => showLogin());
$('retry').addEventListener('click', () => checkAccess(storedToken()));
$('refresh-list').addEventListener('click', refresh);
window.addEventListener('hashchange', renderRoute);
$('login-form').addEventListener('submit', event => {
  event.preventDefault();
  if (!$('login-submit').disabled) checkAccess($('token').value);
});
for (const b of document.querySelectorAll('[data-close]')) b.addEventListener('click', () => b.closest('dialog').close());
$('registry-form').addEventListener('submit', async event => {
  event.preventDefault();
  const save = event.submitter;
  save.disabled = true;
  try {
    const td = JSON.parse($('description').value);
    if (!td || typeof td !== 'object' || Array.isArray(td) || (td.id !== undefined && typeof td.id !== 'string')) {
      throw new Error('请输入有效的 TD JSON 对象。');
    }
    const response = await request(td.id ? '/things/' + encodeURIComponent(td.id) : '/things', td.id ? 'PUT' : 'POST', td);
    const registrationLocation = response.headers.get('Location');
    const id = td.id ?? (registrationLocation ? decodeURIComponent(registrationLocation.slice('/things/'.length)) : '');
    $('registry-dialog').close();
    $('advanced').open = false;
    await refresh();
    if (id) location.hash = '#/device/' + encodeURIComponent(id);
  } catch (error) {
    message($('registry-error'), error.message, true);
  } finally {
    save.disabled = false;
  }
});
checkAccess(storedToken());
