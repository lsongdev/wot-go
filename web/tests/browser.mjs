// Browser acceptance test; run with Playwright available as a development tool.
import { chromium } from 'playwright';
import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { readFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { join } from 'node:path';

const ui = fileURLToPath(new URL('../ui/', import.meta.url));
const id = 'urn:zigbee-go:fixture';
const item = { id, title:'Living room light', properties:{
  on_off:{type:'boolean',forms:[{href:'https://gateway.test/things/light/power'},{href:'https://gateway.test/things/light/power/observe',subprotocol:'sse',op:'observeproperty'}]},
  temperature:{type:'number',unit:'°C',readOnly:true,forms:[{href:'https://gateway.test/things/light/temp'}]},
}, actions:{ reset:{forms:[{href:'https://gateway.test/things/light/reset'}]} }, events:{button:{title:'Button event',data:{type:'string'},forms:[{href:'https://gateway.test/things/light/button',subprotocol:'sse',op:'subscribeevent'}]}} };
let synced = false, power = false, writes = 0, actions = 0;
const streams = new Set();
const publish = (msg)=>{ for(const stream of streams) stream.write('data: '+JSON.stringify(msg)+'\n\n'); };
const json = (res,value,code=200) => { res.writeHead(code,{'Content-Type':'application/json'}); res.end(JSON.stringify(value)); };
const server = createServer(async (req,res)=>{
  const path = new URL(req.url,'http://localhost').pathname;
  if (path === '/things' || path.startsWith('/api/')) {
    if (req.headers.authorization !== 'Bearer fixture') return json(res,{error:'Unauthorized'},401);
    if (path === '/things') return json(res,synced?[item]:[]);
    if (path === '/api/sources') return json(res,synced?{[id]:'https://gateway.test'}:{});
    if (path === '/api/gateways') return json(res,[{name:'zigbee',url:'https://gateway.test/things',count:synced?1:0,ids:synced?[id]:[]}]);
    if (path === '/api/gateways/zigbee/sync' && req.method==='POST') { synced=true; return json(res,{imported:1,removed:0,skipped:0}); }
    const route = decodeURIComponent(path);
    if (route.endsWith('/live')) {
      res.writeHead(200,{'Content-Type':'text/event-stream','Cache-Control':'no-store'});
      res.flushHeaders();
      streams.add(res);
      res.on('close',()=>streams.delete(res));
      for(const [kind,name] of [['properties','on_off'],['events','button']]) res.write('data: '+JSON.stringify({kind,name,status:'connected',value:null})+'\n\n');
      return;
    }
    if (route.endsWith('/properties/on_off')) {
      if (req.method==='PUT') {
        const chunks=[]; for await (const chunk of req) chunks.push(chunk);
        power=JSON.parse(Buffer.concat(chunks).toString()); writes++;
        res.writeHead(204); return res.end();
      }
      return json(res,{value:power});
    }
    if (route.endsWith('/properties/temperature')) return json(res,{value:21.5});
    if (route.endsWith('/actions/reset') && req.method==='POST') { actions++; return json(res,{value:null}); }
    return json(res,{error:'Not found'},404);
  }
  const asset = {'/':'index.html','/panel.js':'panel.js','/panel.css':'panel.css','/model.mjs':'model.mjs','/live.mjs':'live.mjs'}[path];
  if (!asset) {res.writeHead(404);return res.end();}
  const type = asset.endsWith('.html')?'text/html':asset.endsWith('.css')?'text/css':'text/javascript';
  res.writeHead(200,{'Content-Type':type,'Content-Security-Policy':"default-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"});
  res.end(await readFile(join(ui,asset)));
});
await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
let browser;
try {
  browser = await chromium.launch({headless:true});
  const page = await browser.newPage({viewport:{width:390,height:844}});
  const failures=[]; page.on('pageerror',err=>failures.push(err.message));
  await page.goto('http://127.0.0.1:'+server.address().port);
  await page.getByLabel('管理令牌').fill('fixture');
  await page.getByRole('button',{name:'登录',exact:true}).click();
  await page.getByRole('link',{name:'来源',exact:true}).click();
  await page.getByRole('button',{name:'同步设备'}).click();
  await page.getByText('同步完成：1 个设备，移除 0 个').waitFor();
  await page.getByRole('link',{name:'设备',exact:true}).click();
  await page.getByRole('searchbox').fill('not found');
  await page.getByText('没有匹配的设备').waitFor();
  await page.getByRole('searchbox').fill('Living');
  await page.getByRole('link',{name:/Living room light/}).click();
  const toggle=page.getByRole('switch',{name:'开关'});
  await page.waitForFunction(()=>document.querySelector('[role=switch]')?.getAttribute('aria-checked')==='false');
  await page.getByText('21.5 °C',{exact:true}).waitFor();
  await toggle.click();
  await page.waitForFunction(()=>document.querySelector('[role=switch]')?.getAttribute('aria-checked')==='true');
  assert.equal(writes,1);
  await page.getByText('2 / 2 已订阅',{exact:true}).waitFor();
  power=false;
  publish({kind:'properties',name:'on_off',status:'value',value:false});
  await page.waitForFunction(()=>document.querySelector('[role=switch]')?.getAttribute('aria-checked')==='false');
  publish({kind:'events',name:'button',status:'value',value:'single click'});
  await page.getByText('single click',{exact:true}).waitFor();
  // Simulate a connection gap and a device changing while disconnected.
  for(const stream of streams) stream.end();
  power=true;
  await page.waitForFunction(()=>document.querySelector('[role=switch]')?.getAttribute('aria-checked')==='true');
  await page.getByText('2 / 2 已订阅',{exact:true}).waitFor();
  await page.getByRole('button',{name:'执行',exact:true}).click();
  await page.getByText('执行成功',{exact:true}).waitFor();
  assert.equal(actions,1);
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth <= innerWidth),true);
  await page.getByRole('link',{name:'目录',exact:true}).click();
  await page.getByText('zigbee · 自动同步',{exact:true}).waitFor();
  for(let i=0;i<100 && streams.size;i++) await new Promise(resolve=>setTimeout(resolve,20));
  assert.equal(streams.size,0,'leaving detail closes live streams');
  assert.equal(await page.getByRole('button',{name:'删除',exact:true}).count(),0);
  await page.setViewportSize({width:1280,height:800});
  await page.emulateMedia({colorScheme:'dark'});
  await page.getByRole('link',{name:'设备',exact:true}).click();
  await page.getByRole('link',{name:/Living room light/}).click();
  await page.getByText('21.5 °C',{exact:true}).waitFor();
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth <= innerWidth),true);
  await page.getByRole('button',{name:'退出',exact:true}).click();
  await page.getByLabel('管理令牌').waitFor();
  assert.deepEqual(failures,[]);
  console.log('Browser acceptance passed: login, sync, search, detail, read/write, action, ownership, mobile and dark desktop.');
} finally {
  await browser?.close();
  server.close();
}
