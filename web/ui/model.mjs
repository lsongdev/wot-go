const labels = {
  on: '开关', on_off: '开关', brightness: '亮度', temperature: '温度',
  humidity: '湿度', contact: '门窗状态', occupancy: '占用', motion: '人体移动',
  battery: '电池电量', battery_low: '低电量', illuminance: '光照',
  color_temperature: '色温', color: '颜色', power: '功率', energy: '耗电量',
  voltage: '电压', current: '电流', action: '动作',
};
export function label(name, schema = {}) {
  if (schema.title) return schema.title;
  const type = Array.isArray(schema['@type']) ? schema['@type'][0] : schema['@type'];
  const native = typeof type === 'string' && type.startsWith('urn:miot-spec-v2:')
    ? type.split(':')[3] : '';
  return labels[name] || labels[native] || native || name;
}
export function sourceName(origin, id = '') {
  if (!origin) return '未绑定来源';
  if (id.startsWith('urn:zigbee-go:')) return 'Zigbee';
  if (id.startsWith('urn:mihome-go:')) return 'Mi Home';
  return origin;
}
export function format(value, schema = {}) {
  if (value === undefined) return '—';
  if (value === null) return 'null';
  if (typeof value === 'boolean') return value ? '是' : '否';
  if (typeof value === 'object') return JSON.stringify(value);
  const unit = { 'degree Celsius': '°C', celsius: '°C', percent: '%', percentage: '%' }[schema.unit] || schema.unit || '';
  return String(value) + (typeof value === 'number' && unit ? ' ' + unit : '');
}
export function supports(schema, op) {
  if (op === 'readproperty' && schema.writeOnly) return false;
  if (op === 'writeproperty' && schema.readOnly) return false;
  return (schema.forms || []).some(form => {
    if (form.subprotocol) return false;
    if (typeof form.href !== 'string' || ( /^[a-z][a-z0-9+.-]*:/i.test(form.href) && !/^https?:/i.test(form.href))) return false;
    const type = (form.contentType || 'application/json').split(';')[0].trim();
    if (type !== 'application/json' && !type.endsWith('+json')) return false;
    if (form.op === undefined) return ['readproperty', 'writeproperty', 'invokeaction'].includes(op);
    return (Array.isArray(form.op) ? form.op : [form.op]).includes(op);
  });
}
export function filterThings(things, sources, query = '', filter = '') {
  const needle = query.trim().toLowerCase();
  return things.filter(d => {
    const origin = sources?.[d.id] || '';
    if (filter === 'bound' && !origin || filter === 'unbound' && origin) return false;
    return !needle || [d.title, d.id, d.description, origin, sourceName(origin, d.id), ...Object.entries(d.properties || {}).map(([n,s]) => label(n,s))].join(' ').toLowerCase().includes(needle);
  }).sort((a,b) => a.title.localeCompare(b.title, 'zh-CN'));
}
export function groups(things, sources) {
  const out = new Map();
  for (const d of things) {
    const origin = sources?.[d.id] || '';
    if (!out.has(origin)) out.set(origin, []);
    out.get(origin).push(d);
  }
  return out;
}

export function supportsLive(schema, op) {
  if (op === 'observeproperty' && schema.writeOnly) return false;
  if (op === 'subscribeevent' && schema.subscription !== undefined) return false;
  return (schema.forms || []).some(form => {
    if (form.subprotocol !== 'sse' || typeof form.href !== 'string' ||
        (/^[a-z][a-z0-9+.-]*:/i.test(form.href) && !/^https?:/i.test(form.href))) return false;
    const type = (form.contentType || 'application/json').split(';')[0].trim();
    if (type !== 'application/json' && !type.endsWith('+json') && type !== 'text/event-stream') return false;
    const ops = form.op === undefined ? (op === 'subscribeevent' ? ['subscribeevent'] : []) : (Array.isArray(form.op) ? form.op : [form.op]);
    return ops.includes(op);
  });
}
