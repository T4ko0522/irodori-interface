import { createServer } from 'node:http';
import { afterEach, expect, it } from 'vite-plus/test';
import { Api, ApiError } from './api';

const servers: ReturnType<typeof createServer>[] = [];
afterEach(async () => {
  await Promise.all(
    servers.splice(0).map(
      (server) =>
        new Promise<void>((resolve, reject) => {
          server.close((error) => (error ? reject(error) : resolve()));
        }),
    ),
  );
});

async function endpoint(identity: unknown, status = 200) {
  const server = createServer((request, response) => {
    if (request.url !== '/me' || request.method !== 'GET' || !request.headers.signature) {
      response.writeHead(400).end();
      return;
    }
    response.writeHead(status, { 'Content-Type': 'application/json' });
    response.end(JSON.stringify(identity));
  });
  servers.push(server);
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  const address = server.address();
  if (!address || typeof address === 'string') throw new Error('test server has no port');
  return `http://127.0.0.1:${address.port}`;
}

it.each(['admin', 'generation'] as const)(
  '署名付き接続でサーバーの %s 権限を取得する',
  async (role) => {
    const pair = await crypto.subtle.generateKey('Ed25519', true, ['sign', 'verify']);
    const origin = await endpoint({ key_id: 'test', role });

    const api = await Api.connect(origin, { id: 'test', pem: '', key: pair.privateKey });

    expect(api.role).toBe(role);
    expect(api.credential.id).toBe('test');
  },
);

it.each([
  { key_id: 'other', role: 'admin' },
  { key_id: 'test', role: 'unknown' },
  { key_id: 'test' },
  null,
])('不正な鍵情報では接続を完了しない: %j', async (identity) => {
  const pair = await crypto.subtle.generateKey('Ed25519', true, ['sign', 'verify']);
  const origin = await endpoint(identity);

  await expect(Api.connect(origin, { id: 'test', pem: '', key: pair.privateKey })).rejects.toThrow(
    '鍵の権限を確認できません',
  );
});

it('権限不足を認証失敗と区別して伝える', () => {
  expect(new ApiError(403, 'forbidden').message).toBe('この鍵には操作する権限がありません。');
});
