// Run with Playwright installed. WOT_SCREENSHOTS optionally saves the tested layouts.
import { chromium } from 'playwright';
import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { mkdir, readFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { join } from 'node:path';

const ui = fileURLToPath(new URL('../ui/', import.meta.url));
const screenshots = process.env.WOT_SCREENSHOTS;
const origin = 'https://gateway.test';
const forms = (name, op) => [{href: origin + '/things/fixture/' + name, ...(op ? {op} : {})}];
const sse = (name, op) => ({href: origin + '/things/fixture/' + name, subprotocol:'sse', op});
const miot = (name, code) => 'urn:miot-spec-v2:property:' + name + ':' + code + ':fixture:1';
const light = { id: 'urn:mihome-go:light', title: '客厅灯',
  '@type':'urn:miot-spec-v2:device:light:0000A001:fixture:1', properties:{
    's2-p1':{type:'boolean','@type':miot('on','00000006'), forms:[...forms('power'), sse('power/observe','observeproperty')]},
    's2-p2':{type:'integer',unit:'percentage',minimum:1,maximum:100,'@type':miot('brightness','0000000D'),forms:forms('brightness')},
    's2-p3':{type:'integer',unit:'rgb',minimum:1,maximum:16777215,multipleOf:1,'@type':miot('color','0000000E'),forms:forms('color')},
    's2-p4':{type:'integer',unit:'kelvin',minimum:2700,maximum:6500,multipleOf:100,'@type':miot('color-temperature','0000000F'),forms:forms('warmth')},
    count:{title:'Count',type:'integer'},
    after_finish:{title:'Action After Finish',type:'string'},
    write_param:{title:'独立只写属性',type:'string',writeOnly:true,forms:forms('write-param','writeproperty')},
  }, actions:{ timer:{title:'定时动作',forms:forms('timer'),input:{
    type:'object',additionalProperties:false,required:['count'],properties:{
      count:{title:'Count',type:'integer',minimum:1},
      after_finish:{title:'Action After Finish',type:'string',enum:['keep','off']},
      params:{title:'Common Params',type:'object'},
    },
  }} }, events:{button:{title:'Button event',data:{type:'string'},forms:[sse('button','subscribeevent')]}} };
const thermometer = {id:'urn:zigbee-go:sensor',title:'卧室温湿度计',properties:{
  temperature:{type:'number',unit:'°C',readOnly:true,forms:forms('temperature')},
  humidity:{type:'number',unit:'%',readOnly:true,forms:forms('humidity')},
  battery:{type:'number',unit:'%',readOnly:true,forms:forms('battery')},
}};
const door = {id:'urn:zigbee-go:door',title:'玄关门磁和人体',properties:{
  contact:{type:'boolean',readOnly:true,forms:forms('contact')},
  motion:{type:'boolean',readOnly:true,forms:forms('motion')},
  occupancy:{type:'boolean',readOnly:true,forms:forms('occupancy')},
}};
const repellent = {id:'urn:mihome-go:repellent',title:'米家智能驱蚊器2',
  '@type':'urn:miot-spec-v2:device:mosquito-dispeller:0000A065:fixture:1',properties:{
    's1-p1':{title:'Device Manufacturer',type:'string',readOnly:true,forms:forms('manufacturer')},
    's7-p1':{type:'boolean','@type':miot('on','00000006'),forms:forms('repellent-power')},
    's7-p2':{type:'integer','@type':miot('repellent-left-level','0000009B'),unit:'percentage',readOnly:true,forms:forms('repellent-level')},
}};
const unavailable = {id:'urn:zigbee-go:unavailable',title:'暂无读数的温度计',properties:thermometer.properties};
const boundOnly = {id:'urn:fixture:bound-only',title:'仅配置来源的设备'};
const unknown = {id:'urn:fixture:manual',title:'未绑定设备',properties:thermometer.properties};
const generic = {id:'urn:fixture:generic',title:'通用探测器',properties:{
  mode:{type:'boolean',title:'测试模式',forms:forms('mode')},
}};
const distant = {id:'urn:zigbee-go:distant',title:'远处的温度计',properties:thermometer.properties};
const fillers = Array.from({length:16}, (_, i) => ({id:'urn:fixture:filler:'+i,title:'Filler '+i}));
const buttons = [1,2,3].map(index => ({id:'urn:zigbee-go:button:'+index,title:'测试按键 '+index,events:{
  action:{data:{type:'string'},forms:[sse('action','subscribeevent')]},
}}));
const devices = [light, thermometer, door, repellent, unavailable, boundOnly, unknown, generic, ...fillers, distant, ...buttons];
const values = {'s2-p1':false,'s2-p2':42,'s2-p3':15894204,'s2-p4':3500,temperature:14.8,humidity:20,battery:100,contact:true,motion:true,occupancy:false,'s7-p1':true,'s7-p2':68,mode:false};
const readCounts = new Map(), writes = [], actions = [];
let synced = false, active = 0, maxActive = 0, trackReads = false, failWrite = '', failRead = '';
let powerWriteGate, pendingPower;
const streams = new Map();
const publish = (msg, id = light.id) => {
  for (const [stream, deviceID] of streams) if (deviceID === id) stream.write('data: '+JSON.stringify(msg)+'\n\n');
};
const json = (res, value, code = 200) => {
  res.writeHead(code, {'Content-Type':'application/json'});
  res.end(JSON.stringify(value));
};
async function body(req) {
  const chunks = [];
  for await (const chunk of req) chunks.push(chunk);
  return JSON.parse(Buffer.concat(chunks).toString());
}
const server = createServer(async (req, res) => {
  const path = new URL(req.url,'http://localhost').pathname;
  if (path === '/things' || path.startsWith('/api/')) {
    if (req.headers.authorization !== 'Bearer fixture') return json(res,{error:'Unauthorized'},401);
    if (path === '/things') return json(res,synced ? devices : []);
    const managed = devices.filter(d => d !== unknown && !fillers.includes(d));
    if (path === '/api/sources') return json(res,synced ? Object.fromEntries(managed.map(d => [d.id,buttons.includes(d) ? 'https://buttons.test' : d === distant ? 'https://distant.test' : origin])) : {});
    if (path === '/api/gateways') return json(res,[{name:'fixture',url:origin+'/things',count:synced ? managed.length : 0,ids:synced ? managed.map(d=>d.id) : [],last_sync:synced ? new Date().toISOString() : undefined}]);
    if (path === '/api/gateways/fixture/sync' && req.method === 'POST') {
      synced = true;
      return json(res,{imported:devices.length,removed:0,skipped:0});
    }
    const [, , , id, kind, name] = decodeURIComponent(path).split('/');
    if (kind === 'live') {
      res.writeHead(200,{'Content-Type':'text/event-stream','Cache-Control':'no-store'});
      res.flushHeaders();
      streams.set(res,id);
      res.on('close',()=>streams.delete(res));
      const subscriptions = id === light.id ? [['properties','s2-p1'],['events','button']] : [['events','action']];
      for (const [kind,name] of subscriptions) {
        res.write('data: '+JSON.stringify({kind,name,status:'connected',value:null})+'\n\n');
      }
      return;
    }
    if (kind === 'properties' && req.method === 'GET') {
      const tracked = trackReads;
      if (tracked) {
        active++;
        maxActive = Math.max(maxActive, active);
      }
      readCounts.set(id, (readCounts.get(id) || 0) + 1);
      await new Promise(resolve => setTimeout(resolve, 35));
      if (tracked) active--;
      if (id === unavailable.id || name === failRead) return json(res,{error:'读数暂不可用'},502);
      if (name === 's2-p1' && pendingPower && pendingPower.staleReads-- === 0) {
        values[name] = pendingPower.value;
        pendingPower = undefined;
      }
      if (Object.hasOwn(values,name)) return json(res,{value:values[name]});
    }
    if (kind === 'properties' && req.method === 'PUT') {
      const value = await body(req);
      writes.push([id,name,value]);
      if (name === 's2-p1' && powerWriteGate) await powerWriteGate;
      if (name === failWrite || name === 'temperature') return json(res,{error:'设备拒绝写入'},422);
      if (name === 's2-p1') pendingPower = {value, staleReads: 2};
      else values[name] = value;
      res.writeHead(204);
      return res.end();
    }
    if (kind === 'actions' && name === 'timer' && req.method === 'POST') {
      actions.push(await body(req));
      return json(res,{value:null});
    }
    return json(res,{error:'Not found'},404);
  }
  const files = new Set([
    'index.html','index.js','index.css','model.mjs','live.mjs','components.mjs',
  ]);
  const asset = path === '/' ? 'index.html' : path.slice(1);
  if (!files.has(asset)) {res.writeHead(404);return res.end();}
  const type = asset.endsWith('.html')?'text/html':asset.endsWith('.css')?'text/css':'text/javascript';
  res.writeHead(200,{'Content-Type':type,'Content-Security-Policy':"default-src 'self'; script-src 'self' https://lsong.org/scripts/; style-src 'self' https://lsong.org/stylesheets/; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"});
  res.end(await readFile(join(ui,asset)));
});
await new Promise(resolve => server.listen(0,'127.0.0.1',resolve));

let browser;
try {
  if (screenshots) await mkdir(screenshots,{recursive:true});
  browser = await chromium.launch({headless:true,executablePath:process.env.WOT_CHROME});
  const page = await browser.newPage({viewport:{width:390,height:844},colorScheme:'light'});
  const failures = [];
  page.on('pageerror',err => failures.push(err.message));
  const screenshot = async name => {
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),true,name);
    if (screenshots) await page.screenshot({path:join(screenshots,name+'.png')});
  };
  const device = title => page.locator('.device-card').filter({has:page.getByRole('link',{name:title,exact:true})});
  const propertyRow = title => page.locator('.property-row').filter({has:page.getByText(title,{exact:true})});
  const search = text => page.getByRole('searchbox',{name:'搜索设备',exact:true}).fill(text);
  const nav = name => page.getByRole('navigation',{name:'主导航'}).getByRole('link',{name,exact:true}).click();
  await page.goto('http://127.0.0.1:'+server.address().port);
  await page.getByLabel('管理令牌').fill('fixture');
  await page.getByRole('button',{name:'登录',exact:true}).click();
  await page.locator('#panel').waitFor();
  let resumeCheck, markCheckStarted;
  const checkGate = new Promise(resolve => { resumeCheck = resolve; });
  const checkStarted = new Promise(resolve => { markCheckStarted = resolve; });
  await page.route('**/things',async route => {
    markCheckStarted();
    await checkGate;
    await route.continue();
  },{times:1});
  await page.reload({waitUntil:'domcontentloaded'});
  await checkStarted;
  assert.equal(await page.locator('#session-check').isVisible(),false,'no loading card during a normal refresh');
  assert.equal(await page.locator('#login').isVisible(),false,'never show login while verifying a saved token');
  assert.equal(await page.locator('#panel').isVisible(),false,'keep the panel hidden until verification');
  resumeCheck();
  await page.locator('#panel').waitFor();
  assert.equal(await page.locator('#login').isVisible(),false,'valid token restores the panel without showing login');

  await page.route('**/things',route=>route.fulfill({status:503,body:'unavailable'}),{times:1});
  await page.reload();
  await page.getByRole('button',{name:'重试连接'}).waitFor();
  assert.equal(await page.locator('#session-check').isVisible(),true,'only show the retry card after a connection failure');
  assert.equal(await page.locator('#login').isVisible(),false,'a temporary network error is not an expired login');
  await page.getByRole('button',{name:'重试连接'}).click();
  await page.locator('#panel').waitFor();

  await page.evaluate(() => sessionStorage.setItem('wot-panel-token','expired-fixture'));
  await page.reload();
  await page.getByText('登录已失效，请重新登录。').waitFor();
  await page.getByLabel('管理令牌').fill('fixture');
  await page.getByRole('button',{name:'登录',exact:true}).click();
  await nav('来源');
  assert.equal(await page.getByRole('navigation',{name:'主导航'}).getByRole('link',{name:'来源',exact:true})
    .getAttribute('aria-current'),'page');
  await page.getByText('尚未同步',{exact:true}).waitFor();
  await page.getByRole('button',{name:'同步设备'}).click();
  await page.getByText('同步完成：'+devices.length+' 个设备，移除 0 个').waitFor();
  await page.getByText('同步成功',{exact:true}).waitFor();
  await nav('设备');
  const sourceFilter = page.getByRole('radiogroup',{name:'设备来源'});
  await sourceFilter.getByRole('radio',{name:'未配置来源'}).check();
  assert.equal(await device(light.title).count(),0);
  assert.equal(await device(unknown.title).count(),1);
  assert.equal(await sourceFilter.getByRole('radio',{name:'未配置来源'}).evaluate(el=>getComputedStyle(el).opacity),'0','public segmented CSS loaded');
  await sourceFilter.getByRole('radio',{name:'有来源',exact:true}).check();
  assert.equal(await device(unknown.title).count(),0);
  await sourceFilter.getByRole('radio',{name:'全部'}).check();
  await search('not found');
  await page.getByText('没有匹配的设备').waitFor();
  await search('');
  const cardToggle = device(light.title).getByRole('switch');
  await cardToggle.scrollIntoViewIfNeeded();
  await device(light.title).locator('[role=switch]:enabled:not(:checked)').waitFor();
  const listURL = page.url();
  assert.equal(await cardToggle.evaluate(el=>getComputedStyle(el).appearance),'none','styled with the common switch');
  assert.equal(await device(light.title).getByText('关闭',{exact:true}).count(),0);
  const cardHeight = () => device(light.title).evaluate(el=>el.getBoundingClientRect().height);
  const beforeWrite = await cardHeight();
  let completeWrite;
  powerWriteGate = new Promise(resolve => { completeWrite = resolve; });
  await cardToggle.click();
  try {
    await device(light.title).locator('[role=switch][aria-busy=true]').waitFor();
    assert.equal(await cardHeight(),beforeWrite,'pending writes cannot resize the device card');
    assert.equal(await cardToggle.isChecked(),false,'pending writes preserve the confirmed state');
    assert.equal(await cardToggle.isDisabled(),true);
    assert.equal(await cardToggle.evaluate(el=>getComputedStyle(el.parentElement,'::after').animationName),'none','no spinner over the switch');
  } finally {
    completeWrite();
    powerWriteGate = undefined;
  }
  await device(light.title).locator('[role=switch]:checked').waitFor();
  assert.equal(await cardHeight(),beforeWrite,'confirmed success cannot resize the device card');
  assert.equal(page.url(),listURL);
  assert.deepEqual(writes.shift(),[light.id,'s2-p1',true]);
  failWrite = 's2-p1';
  await cardToggle.click();
  await page.locator('#device-notifications').getByText(/写入失败/).waitFor();
  assert.equal(await cardHeight(),beforeWrite,'failed writes cannot resize the device card');
  assert.equal(await cardToggle.isChecked(),true);
  assert.deepEqual(writes.shift(),[light.id,'s2-p1',false]);
  failWrite = '';
  assert.ok([...streams.values()].every(id => buttons.some(button => button.id === id)));
  assert.equal(readCounts.has(distant.id),false,'below-fold cards stay unread');
  assert.equal(await page.locator('#panel main').evaluate(el=>getComputedStyle(el).paddingInlineStart),'16px');
  const layout = await page.evaluate(() => {
    const navbar = getComputedStyle(document.querySelector('.navbar.container'));
    const main = getComputedStyle(document.querySelector('#panel main.container'));
    return [navbar.minHeight, navbar.paddingTop, main.paddingBlockStart, main.paddingBlockEnd];
  });
  assert.deepEqual(layout,['48px','20px','24px','64px']);
  await screenshot('mobile-devices');
  await search('卧室');
  await page.getByText('14.8 °C',{exact:true}).waitFor();
  await page.getByText('20 %',{exact:true}).waitFor();
  await page.getByText('100 %',{exact:true}).waitFor();
  assert.equal(await device(thermometer.title).getByRole('switch').count(),0);
  assert.equal(await device(thermometer.title).locator('.metric').evaluateAll(
    metrics => new Set(metrics.map(metric => metric.getBoundingClientRect().top)).size),1);
  assert.equal(await device(thermometer.title).getByText(/已绑定|在线状态未知/).count(),0);
  await screenshot('mobile-sensor');
  await search('玄关');
  await page.getByText('检测到移动',{exact:true}).waitFor();
  await page.getByText('关闭',{exact:true}).waitFor();
  await device(door.title).getByText('人体存在',{exact:true}).waitFor();
  await device(door.title).getByText('无人',{exact:true}).waitFor();
  await search('驱蚊器');
  await device(repellent.title).getByText('开启',{exact:true}).waitFor();
  await device(repellent.title).getByText('68 %',{exact:true}).waitFor();
  assert.equal(await device(repellent.title).getByRole('switch').count(),0);
  assert.equal(await device(repellent.title).getByText('Device Manufacturer').count(),0);
  await search('暂无读数');
  assert.equal(await device(unavailable.title).getByText('—',{exact:true}).count(),3);
  await search('未绑定设备');
  await device(unknown.title).waitFor();
  assert.equal(await device(unknown.title).locator('.device-metrics').isVisible(),false);
  assert.equal(readCounts.has(unknown.id),false);
  await search('仅配置');
  await device(boundOnly.title).waitFor();
  assert.equal(await device(boundOnly.title).getByText(/已绑定|仅绑定|暂无常用读数/).count(),0);
  await search('测试按键');
  await device(buttons[0].title).getByText('等待按键',{exact:true}).waitFor();
  for (let i=0;i<100 && (streams.size !== 2 || ![...streams.values()].includes(buttons[0].id));i++) await new Promise(resolve=>setTimeout(resolve,20));
  assert.equal(streams.size,2,'start streams for at most two displayed buttons');
  publish({kind:'events',name:'action',status:'value',value:'single click'},buttons[0].id);
  await device(buttons[0].title).getByText('最近按键 · 单击',{exact:true}).waitFor();
  publish({kind:'events',name:'action',status:'value',value:'double click'},buttons[0].id);
  await device(buttons[0].title).getByText('最近按键 · 双击',{exact:true}).waitFor();
  await screenshot('mobile-button');
  await search('卧室');
  for (let i=0;i<100 && streams.size;i++) await new Promise(resolve=>setTimeout(resolve,20));
  assert.equal(streams.size,0,'changing the filter closes button streams');
  await search('测试按键 1');
  await device(buttons[0].title).getByText('最近按键 · 双击',{exact:true}).waitFor();
  await search('客厅');
  await device(light.title).getByRole('link').click();
  const toggle = page.getByRole('switch',{name:'开关',exact:true});
  await page.locator('[role="switch"]:checked').waitFor();
  const detailHeader = page.locator('.page-header');
  await detailHeader.getByRole('heading',{name:light.title,exact:true}).waitFor();
  assert.equal(await detailHeader.getByRole('link',{name:'设备',exact:true}).getAttribute('href'),'#/');
  await page.getByText('#F286BC',{exact:true}).waitFor();
  await page.getByText('3500 K',{exact:true}).waitFor();
  assert.equal(await page.getByText('Count',{exact:true}).count(),1,'action parameters live only in their action form');
  assert.equal(await page.getByText('Count',{exact:true}).isVisible(),false);
  await screenshot('mobile-light');
  await toggle.click();
  await page.locator('[role="switch"]:enabled:not(:checked)').waitFor();
  assert.deepEqual(writes.shift(),[light.id,'s2-p1',false]);
  await toggle.click();
  await page.locator('[role="switch"]:enabled:checked').waitFor();
  assert.deepEqual(writes.shift(),[light.id,'s2-p1',true]);
  const brightness = propertyRow('亮度');
  await brightness.getByRole('slider').fill('70');
  await brightness.getByRole('slider').fill('75');
  assert.equal(writes.length,0);
  await brightness.getByRole('button',{name:'应用'}).click();
  await brightness.getByText('75 %',{exact:true}).waitFor();
  assert.deepEqual(writes.shift(),[light.id,'s2-p2',75]);
  const color = propertyRow('颜色');
  const picker = color.locator('input[type=color]');
  assert.equal(await picker.inputValue(),'#f286bc');
  await picker.fill('#1122aa');
  await color.getByRole('button',{name:'应用'}).click();
  await color.locator('.value').getByText('#1122AA',{exact:true}).waitFor();
  assert.deepEqual(writes.shift(),[light.id,'s2-p3',0x1122aa]);
  await picker.fill('#000000');
  await color.getByRole('button',{name:'应用'}).click();
  await color.getByText(/不支持纯黑色/).waitFor();
  assert.equal(writes.length,0);
  failWrite = 's2-p3';
  await picker.fill('#018800');
  await color.getByRole('button',{name:'应用'}).click();
  await color.getByText(/写入失败/).waitFor();
  assert.equal(await picker.inputValue(),'#1122aa');
  assert.deepEqual(writes.shift(),[light.id,'s2-p3',0x018800]);
  failWrite = '';
  failRead = 's2-p1';
  await page.getByRole('button',{name:'刷新状态'}).click();
  await page.getByText(/上次读数 · 刷新失败/).waitFor();
  assert.equal(await toggle.isDisabled(),true);
  failRead = '';
  await page.getByRole('button',{name:'刷新状态'}).click();
  await page.locator('[role="switch"]:checked').waitFor();
  await page.getByText('高级',{exact:true}).click();
  await page.getByText('2 / 2 已订阅',{exact:true}).waitFor();
  values['s2-p1'] = false;
  publish({kind:'properties',name:'s2-p1',status:'value',value:false});
  await page.locator('[role="switch"]:enabled:not(:checked)').waitFor();
  publish({kind:'events',name:'button',status:'value',value:'single click'});
  await page.getByText('single click',{exact:true}).waitFor();
  for (const stream of streams.keys()) stream.end();
  values['s2-p1'] = true;
  await page.locator('[role="switch"]:checked').waitFor();
  await page.getByText('定时动作',{exact:true}).click();
  await page.getByLabel('Count',{exact:true}).fill('2');
  await page.getByLabel('提供Action After Finish').check();
  await page.getByLabel('Action After Finish',{exact:true}).selectOption({label:'off'});
  page.once('dialog',dialog=>dialog.dismiss());
  await page.getByRole('button',{name:'执行',exact:true}).click();
  assert.equal(actions.length,0);
  page.once('dialog',dialog=>dialog.accept());
  await page.getByRole('button',{name:'执行',exact:true}).click();
  await page.getByText('执行成功',{exact:true}).waitFor();
  assert.deepEqual(actions,[{count:2,after_finish:'off'}]);
  await page.getByText('Thing Description',{exact:true}).click();
  await page.locator('pre').filter({hasText:'"after_finish"'}).waitFor();
  await screenshot('mobile-advanced');
  await nav('目录');
  await page.getByText('自动同步',{exact:true}).first().waitFor();
  assert.ok(await page.getByText('fixture',{exact:true}).count() > 0,'registry shows the source provenance');
  for (let i=0;i<100 && streams.size;i++) await new Promise(resolve=>setTimeout(resolve,20));
  assert.equal(streams.size,0,'leaving detail closes live streams');
  assert.equal(await page.getByRole('button',{name:'删除',exact:true}).count(),devices.length-11);
  await page.setViewportSize({width:1280,height:800});
  await page.emulateMedia({colorScheme:'dark'});
  await nav('设备');
  await search('通用');
  await device(generic.title).getByRole('link').click();
  await page.getByText('高级',{exact:true}).click();
  const mode = propertyRow('测试模式');
  await mode.locator('.value').getByText('否',{exact:true}).waitFor();
  await page.getByLabel('测试模式',{exact:true}).selectOption({label:'是'});
  await mode.getByRole('button',{name:'写入'}).click();
  await mode.getByText('状态已刷新').waitFor();
  assert.deepEqual(writes.shift(),[generic.id,'mode',true]);
  await nav('设备');
  await search('卧室');
  await device(thermometer.title).getByRole('link').click();
  await page.getByText('14.8 °C',{exact:true}).waitFor();
  assert.equal(await page.getByRole('button',{name:'写入',exact:true}).count(),0);
  await nav('设备');
  await search(origin);
  await page.getByRole('searchbox').focus();
  await page.getByText('14.8 °C',{exact:true}).waitFor();
  await page.waitForLoadState('networkidle');
  trackReads = true;
  const reading = page.getByText('14.8 °C',{exact:true});
  const oldReading = await reading.elementHandle();
  const before = readCounts.get(thermometer.id);
  await page.getByRole('button',{name:'刷新',exact:true}).click();
  await page.waitForFunction(node => !node.isConnected, oldReading);
  await reading.waitFor();
  assert.ok(readCounts.get(thermometer.id) > before);
  assert.equal(maxActive,4);
  trackReads = false;
  await page.getByRole('searchbox').focus();
  await device(thermometer.title).getByText('100 %',{exact:true}).waitFor();
  await device(door.title).getByText('检测到移动',{exact:true}).waitFor();
  await device(light.title).locator('[role=switch]:checked').waitFor();
  assert.equal(await page.locator('#panel main').evaluate(el=>getComputedStyle(el).paddingInlineStart),'24px');
  assert.equal(await page.locator('#panel main').evaluate(el=>getComputedStyle(el).maxWidth),'1100px');
  await screenshot('desktop-devices');
  await search('客厅');
  await device(light.title).getByRole('link').click();
  await page.getByText('#1122AA',{exact:true}).waitFor();
  await screenshot('desktop-light');
  await page.getByRole('button',{name:'退出',exact:true}).click();
  await page.getByLabel('管理令牌').waitFor();
  assert.deepEqual(failures,[]);
  console.log('Browser acceptance passed: mobile and desktop, bounded card reads, list switch, measurements, RGB round trip, failure recovery, advanced actions, SSE and authentication.');
} finally {
  await browser?.close();
  server.close();
}
