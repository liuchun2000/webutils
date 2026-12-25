// 外部客户端通过 WS RPC 调用 webutils 的最小示例（Node 22+，无第三方依赖）。
// 用法：node examples/ws-rpc.mjs [ws://127.0.0.1:8421/ws]
// 需先启动 webutils 服务；请求闭环目标由 WS 地址推导为本机 /api/info。

const wsUrl = process.argv[2] || 'ws://127.0.0.1:8421/ws';
const httpBase = wsUrl.replace(/^ws/, 'http').replace(/\/ws\/?$/, '');

const ws = new WebSocket(wsUrl);
let nextId = 1;
const pending = new Map();

ws.addEventListener('message', (ev) => {
  const msg = JSON.parse(ev.data);
  if (msg.event === 'session.event') {
    console.log('[event]', msg.data.type, msg.data.direction ?? '', msg.data.data ?? {});
    return;
  }
  const waiter = pending.get(msg.id);
  if (waiter) {
    pending.delete(msg.id);
    waiter(msg);
  }
});

function call(method, params = {}) {
  const id = nextId++;
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      pending.delete(id);
      reject(new Error(`${method} timed out`));
    }, 15000);
    pending.set(id, (msg) => {
      clearTimeout(timer);
      if (msg.ok) resolve(msg.result);
      else reject(new Error(`${method}: ${msg.error}`));
    });
    ws.send(JSON.stringify({ id, method, params }));
  });
}

ws.addEventListener('open', async () => {
  try {
    console.log('ping:', await call('ping'));
    console.log('info:', await call('info'));
    const { drivers } = await call('drivers.describe');
    console.log('drivers:', drivers.map((d) => d.name).join(', '));

    const { sessionId } = await call('session.create', { driver: 'http', config: {} });
    console.log('session:', sessionId);
    await call('session.send', {
      sessionId,
      data: { method: 'GET', url: `${httpBase}/api/info`, timeoutMs: 5000 },
    });
    console.log('close:', await call('session.close', { sessionId }));
    ws.close();
  } catch (err) {
    console.error(err.message);
    ws.close();
    process.exitCode = 1;
  }
});

ws.addEventListener('error', (err) => {
  console.error('websocket error:', err.message);
  process.exitCode = 1;
});
