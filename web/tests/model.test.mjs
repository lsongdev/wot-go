import test from 'node:test';
import assert from 'node:assert/strict';
import { label, format, supports, filterThings, groups, supportsLive } from '../ui/model.mjs';

test('native MIoT labels and Zigbee capability names',()=>{
  assert.equal(label('s2-p1',{'@type':'urn:miot-spec-v2:property:on:00000006'}),'开关');
  assert.equal(label('on_off'),'开关');
  assert.equal(label('s2-p1',{title:'Original title'}),'Original title');
  assert.equal(format(23,{unit:'celsius'}),'23 °C');
});
test('only advertise supported operations',()=>{
  assert.equal(supports({forms:[{href:'https://example.test/a'}]},'readproperty'),true);
  assert.equal(supports({readOnly:true,forms:[{href:'/a'}]},'writeproperty'),false);
  assert.equal(supports({forms:[{href:'/a',op:'readproperty'}]},'writeproperty'),false);
  assert.equal(supports({forms:[{href:'mqtt://example.test/a'}]},'readproperty'),false);
  assert.equal(supports({forms:[{href:'/a',subprotocol:'sse'}]},'readproperty'),false);
});
test('filter and group without claiming online status',()=>{
  const things=[{id:'urn:zigbee-go:x',title:'Kitchen',properties:{temperature:{}}},{id:'urn:mihome-go:y',title:'Lamp'}];
  const sources={'urn:zigbee-go:x':'https://gateway.test'};
  assert.equal(filterThings(things,sources,'温度').length,1);
  assert.equal(filterThings(things,sources,'','bound').length,1);
  assert.equal(filterThings(things,sources,'','unbound').length,1);
  assert.equal(groups(things,sources).size,2);
});

test('live forms must advertise SSE operations',()=>{
  assert.equal(supportsLive({forms:[{href:'/events',subprotocol:'sse',op:'subscribeevent'}]},'subscribeevent'),true);
  assert.equal(supportsLive({forms:[{href:'/observe',subprotocol:'sse',op:['observeproperty']}]},'observeproperty'),true);
  assert.equal(supportsLive({writeOnly:true,forms:[{href:'/observe',subprotocol:'sse',op:'observeproperty'}]},'observeproperty'),false);
  assert.equal(supportsLive({forms:[{href:'/observe',op:'observeproperty'}]},'observeproperty'),false);
});
