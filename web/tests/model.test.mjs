import test from 'node:test';
import assert from 'node:assert/strict';
import { label, format, supports, filterThings, groups, supportsLive, deviceProperties, propertyValue, rgbHex, rgbNumber } from '../ui/model.mjs';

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

test('light shortcuts require explicit semantics, a known boolean and both operations', () => {
  const power = {type:'boolean','@type':'urn:miot-spec-v2:property:on:00000006',forms:[{href:'/on'}]};
  const light = {id:'urn:fixture:1','@type':'urn:miot-spec-v2:device:light:0000A001:example:1',properties:{p:power}};
  assert.equal(deviceProperties(light)[0].quick,true);
  assert.equal(deviceProperties({...light,'@type':'urn:miot-spec-v2:device:heater:0000A02B'})[0].quick,false);
  assert.equal(deviceProperties({...light,properties:{on_off:{type:'boolean',forms:[{href:'/on'}]}}})[0].quick,false);
  for (const access of [{readOnly:true},{writeOnly:true},{forms:[{href:'/on',op:'readproperty'}]}]) {
    assert.equal(deviceProperties({...light,properties:{p:{...power,...access}}})[0].quick,false);
  }
});

test('color picker requires documented 24-bit RGB bounds and preserves all channels', () => {
  const schema = {type:'integer','@type':'urn:miot-spec-v2:property:color:0000000E',unit:'rgb',
    minimum:0,maximum:16777215,multipleOf:1,forms:[{href:'/color'}]};
  const properties = p => deviceProperties({id:'urn:fixture:1',properties:{p}})[0];
  assert.equal(properties(schema).rgb,true);
  assert.equal(properties({...schema,minimum:1}).rgb,true);
  for (const extra of [{minimum:2},{maximum:4294967295},{unit:'unknown'},{enum:[0,1]}, {'@type':'urn:fixture:color'}]) {
    assert.equal(properties({...schema,...extra}).rgb,false);
  }
  for (const value of [0,1,0x1122aa,15894204,0xffffff]) assert.equal(rgbNumber(rgbHex(value)),value);
  assert.equal(rgbHex(0x1000000),undefined);
  assert.throws(() => rgbNumber('#123'));
  assert.throws(() => rgbNumber('#000000',1));
});

test('use the native contact polarity and leave undocumented numeric door state generic', () => {
  const [contact] = deviceProperties({id:'urn:zigbee-go:1',properties:{contact:{type:'boolean',forms:[{href:'/contact'}]}}});
  assert.equal(propertyValue(contact,true),'关闭');
  assert.equal(propertyValue(contact,false),'打开');
  const [door] = deviceProperties({id:'urn:mihome-go:1',properties:{p:{type:'integer',
    '@type':'urn:miot-spec-v2:property:door-state:0000007C',forms:[{href:'/door'}]}}});
  assert.equal(door.metric,false);
  assert.equal(propertyValue(door,1),'1');
});
