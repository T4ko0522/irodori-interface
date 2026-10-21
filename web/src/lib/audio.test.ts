import { it, expect, vi, afterEach } from 'vite-plus/test';
import { createServer, type Server } from 'node:http';
import { once } from 'node:events';
import { AudioSession } from './audio';
import { Api, ApiError } from './api';
import { importCredential } from './auth';
const servers: Server[] = [];
afterEach(async () => {
  vi.restoreAllMocks();
  await Promise.all(
    servers.splice(0).map(
      (server) =>
        new Promise<void>((resolve) => {
          server.closeAllConnections();
          server.close(() => resolve());
        }),
    ),
  );
});
async function setup() {
  let received!: () => void;
  const ready = new Promise<void>((resolve) => (received = resolve));
  const server = createServer((request, response) => {
    if (!request.headers.signature) {
      response.writeHead(401).end();
      return;
    }
    if (request.url === '/denied') {
      response
        .writeHead(401, { 'Content-Type': 'application/json' })
        .end('{"code":"unauthorized"}');
      return;
    }
    if (request.url === '/slow') {
      received();
      return;
    }
    response.writeHead(200, { 'Content-Type': 'audio/wav' }).end('wav');
  });
  servers.push(server);
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const address = server.address();
  if (!address || typeof address === 'string') throw new Error('server address');
  const pair = await crypto.subtle.generateKey('Ed25519', true, ['sign', 'verify']);
  const pem = `-----BEGIN PRIVATE KEY-----\n${Buffer.from(await crypto.subtle.exportKey('pkcs8', pair.privateKey)).toString('base64')}\n-----END PRIVATE KEY-----`;
  return {
    api: new Api(`http://127.0.0.1:${address.port}`, await importCredential('test', pem)),
    ready,
    server,
  };
}
it('切替で前の音声を停止しURLを解放、clearで新URLも解放する', async () => {
  const { api } = await setup();
  const revoke = vi.spyOn(URL, 'revokeObjectURL');
  const session = new AudioSession();
  const stop = vi.fn();
  const first = await session.load(api, '/a', stop);
  const second = await session.load(api, '/b', vi.fn());
  expect(stop).toHaveBeenCalledOnce();
  expect(revoke).toHaveBeenCalledWith(first);
  session.clear();
  expect(revoke).toHaveBeenCalledWith(second);
});
it('clearでHTTP取得を中止しURLを作成しない', async () => {
  const { api, ready } = await setup();
  const create = vi.spyOn(URL, 'createObjectURL');
  const session = new AudioSession();
  const pending = session.load(api, '/slow', vi.fn());
  await ready;
  session.clear();
  expect(await pending).toBeNull();
  expect(create).not.toHaveBeenCalled();
});
it('API認証失敗と通信失敗を区別する', async () => {
  const { api, server } = await setup();
  await expect(api.request('/denied')).rejects.toBeInstanceOf(ApiError);
  server.closeAllConnections();
  await new Promise<void>((resolve) => server.close(() => resolve()));
  await expect(api.request('/a')).rejects.toThrow('APIに接続できません');
});
