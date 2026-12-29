import { delay as wait } from 'https://lsong.org/scripts/async/delay.js';

// Same-origin bearer-authenticated SSE. Fetch is used because EventSource
// cannot attach the management Authorization header. No credentials in URLs.
export async function readLive(path, token, signal, onMessage) {
  const res = await fetch(path, { headers:{Accept:'text/event-stream',Authorization:'Bearer '+token}, signal, credentials:'omit', redirect:'error' });
  if (!res.ok) {
    const err = new Error('HTTP '+res.status);
    err.status = res.status;
    throw err;
  }
  if (!res.body || !res.headers.get('Content-Type')?.toLowerCase().startsWith('text/event-stream')) throw new Error('Invalid event stream');
  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buffer = '', data = [];
  let size = 0;
  try {
    for (;;) {
      const {value,done} = await reader.read();
      if (done) return;
      buffer += decoder.decode(value,{stream:true});
      let i;
      while ((i = buffer.indexOf('\n')) >= 0) {
        const line = buffer.slice(0,i).replace(/\r$/,'');
        buffer = buffer.slice(i+1);
        if (!line) {
          if (data.length) onMessage(JSON.parse(data.join('\n')));
          data = []; size = 0;
        } else if (line.startsWith('data:')) {
          const text = line.slice(5).replace(/^ /,'');
          size += text.length;
          if (size > 524288) throw new Error('Event too large');
          data.push(text);
        }
      }
      if (buffer.length > 524288) throw new Error('Event too large');
    }
  } finally {
    await reader.cancel().catch(()=>{});
    reader.releaseLock();
  }
}
// Keep the panel's (ms, signal) shape and resolve on abort; the retry loops
// re-check signal.aborted after the wait, so cancellation simply ends them.
export async function delay(ms, signal) {
  try { await wait(ms, { signal }); }
  catch (error) { if (!signal.aborted) throw error; }
}
