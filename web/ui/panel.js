const locale = document.documentElement.lang;
const $ = id => document.getElementById(id);
let token = '';
let things = [];
let selected = '';
let selection = 0;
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
async function request(path, method = 'GET', body) {
  const headers = { Accept: 'application/json' };
  if (token) headers.Authorization = 'Bearer ' + token;
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  const response = await fetch(path, {
    method, headers, body: body === undefined ? undefined : JSON.stringify(body),
    redirect: 'error', credentials: 'omit',
  });
  if (!response.ok) {
    const data = await response.json().catch(() => ({}));
    const error = new Error(data.error || data.detail || `HTTP ${response.status}`);
    error.status = response.status;
    throw error;
  }
  return response;
}
function renderList() {
  const needle = $('search').value.toLocaleLowerCase(locale).trim();
  const shown = things.filter(td => (td.title + ' ' + td.id).toLocaleLowerCase(locale).includes(needle));
  $('count').textContent = `${shown.length} 台设备`;
  $('list').replaceChildren(...shown.map(td => {
    const el = button(td.title, () => showThing(td));
    el.className = 'thing';
    el.setAttribute('aria-current', String(td.id === selected));
    return el;
  }));
}
async function refresh(preferred = selected) {
  try {
    things = await (await request('/things')).json();
    const td = things.find(d => d.id === preferred) || things[0];
    if (td) {
      await showThing(td);
    } else {
      ++selection;
      selected = '';
      renderList();
      $('detail').replaceChildren(node('h1', '暂无已注册设备'));
    }
    message($('announcement'), '');
  } catch (error) {
    things = [];
    selected = '';
    ++selection;
    renderList();
    $('detail').replaceChildren();
    message($('announcement'), error.message, true);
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
function affordance(name, spec, kind, base, enabled, state) {
  const card = node('article', '', 'affordance');
  const label = spec.title || name;
  card.append(node('h3', label));
  if (spec.description) card.append(node('p', spec.description, 'muted'));
  if (kind === 'events') return card;
  const endpoint = base + '/' + kind + '/' + encodeURIComponent(name);
  const output = node('output');
  output.setAttribute('role', 'status');
  const operations = node('div', '', 'operations');
  const perform = (label, operation) => {
    const control = button(label, async () => {
      const buttons = [...operations.querySelectorAll('button')];
      buttons.forEach(b => b.disabled = true);
      message(output, '请求中…');
      try {
        const response = await operation();
        const data = response.status === 204 ? undefined : await response.json();
        message(output, data === undefined ? '已保存' : JSON.stringify(data.value));
        state('已连接');
      } catch (error) {
        message(output, error.message, true);
        if (error.status >= 500) state('设备不可用', true);
      } finally {
        buttons.forEach(b => b.disabled = !enabled);
      }
    });
    control.disabled = !enabled;
    operations.append(control);
  };
  if (kind === 'properties') {
    card.append(node('p', [spec.type, spec.unit].filter(Boolean).join(' · '), 'muted'));
    if (!spec.writeOnly) perform('读取', () => request(endpoint));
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
  card.append(operations, output);
  return card;
}
async function showThing(td) {
  selected = td.id;
  const generation = ++selection;
  renderList();
  const hero = node('section', '', 'hero');
  hero.append(node('h1', td.title), node('p', td.id, 'muted'));
  if (td.description) hero.append(node('p', td.description));
  const health = node('p', '正在检查源配置…', 'muted');
  health.setAttribute('role', 'status');
  const state = (text, error = false) => message(health, text, error);
  const edits = node('div', '', 'buttons');
  edits.append(button('编辑描述', () => edit(td)), button('删除设备', async () => {
    if (!window.confirm(`删除 ${td.title} 的注册记录？`)) return;
    try {
      await request('/things/' + encodeURIComponent(td.id), 'DELETE');
      await refresh('');
    } catch (error) {
      message($('announcement'), error.message, true);
    }
  }));
  hero.append(health, edits);
  $('detail').replaceChildren(hero);
  const base = '/api/things/' + encodeURIComponent(td.id);
  let enabled = false;
  try {
    ({ enabled } = await (await request(base)).json());
    state(enabled ? '已配置来源，尚未检查连接' : '仅注册记录，未配置受信任来源');
  } catch (error) {
    state(error.message, true);
  }
  if (generation !== selection) return;
  for (const [kind, title] of [['properties', '属性'], ['actions', '操作'], ['events', '事件']]) {
    const entries = Object.entries(td[kind] || {});
    if (!entries.length) continue;
    const cards = node('div', '', 'cards');
    cards.append(...entries.map(([key, spec]) => affordance(key, spec, kind, base, enabled, state)));
    $('detail').append(node('h2', title), cards);
  }
}
function edit(td) {
  $('description').value = td ? JSON.stringify(td, null, 2) : '';
  message($('registry-error'), '');
  $('registry-dialog').showModal();
}
$('new').addEventListener('click', () => edit(null));
$('search').addEventListener('input', renderList);
$('access').addEventListener('click', () => $('access-dialog').showModal());
$('access-form').addEventListener('submit', event => {
  event.preventDefault();
  token = $('token').value;
  $('token').value = '';
  $('access-dialog').close();
  refresh();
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
    const location = response.headers.get('Location');
    const id = td.id ?? (location ? decodeURIComponent(location.slice('/things/'.length)) : '');
    $('registry-dialog').close();
    await refresh(id);
  } catch (error) {
    message($('registry-error'), error.message, true);
  } finally {
    save.disabled = false;
  }
});
refresh();
