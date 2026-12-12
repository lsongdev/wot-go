const labels = {
  on: '开关', on_off: '开关', brightness: '亮度', temperature: '温度',
  humidity: '湿度', repellent: '药剂余量', contact: '门窗状态', occupancy: '人体存在', motion: '人体移动',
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
  if (!origin) return '未配置来源';
  if (id.startsWith('urn:zigbee-go:')) return 'Zigbee';
  if (id.startsWith('urn:mihome-go:')) return 'Mi Home';
  return origin;
}
export function format(value, schema = {}) {
  if (value === undefined) return '—';
  if (value === null) return 'null';
  if (typeof value === 'boolean') return value ? '是' : '否';
  if (typeof value === 'object') return JSON.stringify(value);
  const unit = schema.unit === 'none' ? '' : { 'degree Celsius': '°C', celsius: '°C', percent: '%', percentage: '%', fahrenheit: '°F', kelvin: 'K', lux: 'lx' }[schema.unit] || schema.unit || '';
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

const metricKinds = ['temperature', 'humidity', 'battery', 'contact', 'motion', 'occupancy', 'battery_low', 'repellent'];
const controlKinds = ['on', 'brightness', 'color_temperature', 'color'];
const miotKinds = {
  on: 'on', brightness: 'brightness', 'color-temperature': 'color_temperature', color: 'color',
  temperature: 'temperature', 'relative-humidity': 'humidity', 'battery-level': 'battery',
  'door-state': 'contact', 'contact-state': 'contact', 'motion-state': 'motion',
  'repellent-left-level': 'repellent',
};
const nativeKinds = {on: 'on', on_off: 'on', brightness: 'brightness', color_temperature: 'color_temperature',
  color: 'color', temperature: 'temperature', humidity: 'humidity', battery: 'battery',
  contact: 'contact', motion: 'motion', occupancy: 'occupancy', battery_low: 'battery_low'};
const types = schema => [schema['@type']].flat();

function propertyKind(thing, name, schema) {
  const miot = types(schema).find(type => typeof type === 'string' && type.startsWith('urn:miot-spec-v2:property:'));
  if (miot) return Object.hasOwn(miotKinds, miot.split(':')[3]) ? miotKinds[miot.split(':')[3]] : '';
  if (thing.id.startsWith('urn:zigbee-go:') || types(thing).some(type => /^urn:wot-homekit:(light|switch|outlet|sensor)$/.test(type))) {
    return Object.hasOwn(nativeKinds, name) ? nativeKinds[name] : '';
  }
  return '';
}

export function deviceProperties(thing) {
  const light = types(thing).some(type => type === 'urn:wot-homekit:light' ||
    /^urn:miot-spec-v2:device:light:0000A001(?::|$)/i.test(type));
  return Object.entries(thing.properties || {}).map(([name, schema]) => {
    const kind = propertyKind(thing, name, schema);
    const readable = supports(schema, 'readproperty');
    const writable = supports(schema, 'writeproperty');
    const quick = light && kind === 'on' && schema.type === 'boolean' && !schema.enum && readable && writable;
    const numeric = ['integer', 'number'].includes(schema.type);
    const metric = metricKinds.includes(kind) && readable && (['temperature', 'humidity', 'battery', 'repellent'].includes(kind)
      ? numeric && Boolean(schema.unit) : schema.type === 'boolean');
    const rgb = kind === 'color' && schema.type === 'integer' && schema.unit === 'rgb' &&
      [0, 1].includes(schema.minimum) && schema.maximum === 0xffffff && (schema.multipleOf ?? 1) === 1 && !schema.enum;
    const step = schema.multipleOf ?? (schema.type === 'integer' ? 1 : undefined);
    const range = ['brightness', 'color_temperature'].includes(kind) && numeric && schema.unit &&
      !schema.enum && Number.isFinite(schema.minimum) && Number.isFinite(schema.maximum) &&
      Number.isFinite(step) && step > 0 && schema.maximum > schema.minimum &&
      Number.isInteger(schema.minimum / step) && (schema.maximum - schema.minimum) / step <= 10000
      ? { min: schema.minimum, max: schema.maximum, step } : null;
    const main = readable && (metric || (controlKinds.includes(kind) &&
      (kind === 'on' ? schema.type === 'boolean' : kind === 'color' || numeric)));
    const title = main ? labels[kind === 'on' ? 'on' : kind] : label(name, schema);
    return { name, schema, kind, title, readable, writable, quick, metric, rgb, range, main };
  }).sort((a, b) => {
    const order = kind => [...controlKinds, ...metricKinds, ''].indexOf(kind);
    return order(a.kind) - order(b.kind);
  });
}

export function rgbHex(value) {
  return Number.isInteger(value) && value >= 0 && value <= 0xffffff
    ? '#' + value.toString(16).padStart(6, '0').toUpperCase() : undefined;
}

export function rgbNumber(hex, minimum = 0) {
  if (!/^#[0-9a-f]{6}$/i.test(hex)) throw new Error('请选择有效颜色');
  const value = Number.parseInt(hex.slice(1), 16);
  if (value < minimum) throw new Error('该设备不支持纯黑色，请使用开关关闭灯光。');
  return value;
}

export function propertyValue(property, value) {
  if (value === undefined || value === null) return '—';
  if (property.rgb) return rgbHex(value) ?? format(value, property.schema);
  if (typeof value === 'boolean') {
    const words = {
      on: ['关闭', '开启'], contact: ['打开', '关闭'], motion: ['无人移动', '检测到移动'],
      occupancy: ['无人', '有人'], battery_low: ['电量正常', '电量低'],
    }[property.kind];
    if (words) return words[Number(value)];
  }
  return format(value, property.schema);
}

export function isZigbeeButton(thing) {
  const action = thing.events?.action;
  return thing.id.startsWith('urn:zigbee-go:') && !Object.keys(thing.properties || {}).length &&
    Object.keys(thing.events || {}).length === 1 && action?.data?.type === 'string' &&
    supportsLive(action, 'subscribeevent');
}

const buttonActions = new Map([
  ['single', '单击'], ['single click', '单击'], ['double', '双击'], ['double click', '双击'],
  ['triple click', '三击'], ['quadruple click', '四击'], ['many clicks', '多击'],
  ['hold', '长按'], ['long', '长按'], ['long press', '长按'], ['release', '松开'],
]);
export const buttonActionText = value => buttonActions.get(value) || '按键';
