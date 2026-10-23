import { createServer, type IncomingMessage, type ServerResponse } from 'node:http';
import { afterEach, expect, it } from 'vite-plus/test';
import { Api } from './api';
import { GenerationRequest } from './generation-request';

const servers: ReturnType<typeof createServer>[] = [];
afterEach(async () => {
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
async function client(handler: (req: IncomingMessage, res: ServerResponse) => void) {
  const server = createServer(handler);
  servers.push(server);
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  const address = server.address();
  if (!address || typeof address === 'string') throw new Error('No address');
  const pair = await crypto.subtle.generateKey('Ed25519', true, ['sign', 'verify']);
  return new GenerationRequest(
    new Api(`http://127.0.0.1:${address.port}`, {
      id: 'test',
      pem: '',
      key: pair.privateKey,
    }),
  );
}
it('生成本文とIdempotency-Keyを署名付きPOSTで送り受理IDと状態を返す', async () => {
  let captured: unknown;
  const request = await client((req, res) => {
    let body = '';
    req.on('data', (part) => (body += part));
    req.on('end', () => {
      captured = {
        method: req.method,
        path: req.url,
        key: req.headers['idempotency-key'],
        signature: req.headers.signature,
        signatureInput: req.headers['signature-input'],
        body: JSON.parse(body),
      };
      res.writeHead(202, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ id: 'job-1', state: 'queued' }));
    });
  });
  const result = await request.submit({
    text: 'こんにちは',
    character_id: 'voice',
    style_id: 'calm',
    max_seconds: 120,
    steps: 16,
  });
  expect(result).toEqual({ id: 'job-1', state: 'queued' });
  expect(captured).toEqual({
    method: 'POST',
    path: '/generations',
    key: expect.stringMatching(/^[!-~]{1,128}$/),
    signature: expect.stringMatching(/^sig1=:/),
    signatureInput: expect.stringContaining('"content-type" "idempotency-key")'),
    body: {
      text: 'こんにちは',
      character_id: 'voice',
      style_id: 'calm',
      max_seconds: 120,
      steps: 16,
    },
  });
});
it('応答消失後の同一本文再送は同じキーを使い、受理後の新規生成は別キーにする', async () => {
  const keys: unknown[] = [];
  const request = await client((req, res) => {
    keys.push(req.headers['idempotency-key']);
    if (keys.length === 1) {
      req.socket.destroy();
      return;
    }
    res.writeHead(202, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ id: 'job-1', state: 'queued' }));
  });
  const input = { text: '声', character_id: 'voice', max_seconds: 30, steps: 8 };
  await expect(request.submit(input)).rejects.toThrow('APIに接続できません');
  await request.submit(input);
  await request.submit(input);
  expect(keys[0]).toBe(keys[1]);
  expect(keys[2]).not.toBe(keys[1]);
});
it('1000個の補助平面文字を受理し1001文字と空白のみは送信前に拒否する', async () => {
  let received = 0;
  const request = await client((_req, res) => {
    received++;
    res.writeHead(202, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ id: 'job-1', state: 'queued' }));
  });
  await expect(
    request.submit({ text: '😀'.repeat(1000), character_id: 'voice', max_seconds: 30, steps: 8 }),
  ).resolves.toEqual({ id: 'job-1', state: 'queued' });
  await expect(
    request.submit({ text: '😀'.repeat(1001), character_id: 'voice', max_seconds: 30, steps: 8 }),
  ).rejects.toThrow('1〜1000文字');
  await expect(
    request.submit({ text: ' \n　', character_id: 'voice', max_seconds: 30, steps: 8 }),
  ).rejects.toThrow('1〜1000文字');
  expect(received).toBe(1);
});
it('受理したIDの状態を署名付きGETで更新する', async () => {
  let captured: unknown;
  const request = await client((req, res) => {
    captured = { method: req.method, path: req.url, signature: req.headers.signature };
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ id: 'job/1', state: 'failed', error_code: 'worker_failed' }));
  });
  await expect(request.refresh('job/1')).resolves.toEqual({
    id: 'job/1',
    state: 'failed',
    error_code: 'worker_failed',
  });
  expect(captured).toEqual({
    method: 'GET',
    path: '/generations/job%2F1',
    signature: expect.stringMatching(/^sig1=:/),
  });
});
it('不正な状態応答では受理を確定せず同じキーで再送できる', async () => {
  const keys: unknown[] = [];
  const request = await client((req, res) => {
    keys.push(req.headers['idempotency-key']);
    res.writeHead(202, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ id: 'job-1', state: keys.length === 1 ? 'unknown' : 'queued' }));
  });
  const input = { text: '声', character_id: 'voice', max_seconds: 30, steps: 8 };
  await expect(request.submit(input)).rejects.toThrow('応答');
  await expect(request.submit(input)).resolves.toEqual({ id: 'job-1', state: 'queued' });
  expect(keys[0]).toBe(keys[1]);
});
it.each([{ style_id: 'happy' }, { max_seconds: 120 }, { steps: 16 }])(
  '本文を %j に変更した送信は別キーを使い、失敗した元の本文へ戻すと元のキーを使う',
  async (change) => {
    const keys: unknown[] = [];
    const request = await client((req, res) => {
      keys.push(req.headers['idempotency-key']);
      if (keys.length < 3) {
        req.socket.destroy();
        return;
      }
      res.writeHead(202, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ id: 'job-1', state: 'queued' }));
    });
    const input = { text: '声', character_id: 'voice', max_seconds: 30, steps: 8 };
    await expect(request.submit(input)).rejects.toThrow();
    await expect(request.submit({ ...input, ...change })).rejects.toThrow();
    await request.submit(input);
    expect(keys[1]).not.toBe(keys[0]);
    expect(keys[2]).toBe(keys[0]);
  },
);
it('処理の中断をHTTPリクエストに伝え、中断後も同じ本文のキーを保持する', async () => {
  const keys: unknown[] = [];
  let started!: () => void;
  const firstRequest = new Promise<void>((resolve) => {
    started = resolve;
  });
  const request = await client((req, res) => {
    keys.push(req.headers['idempotency-key']);
    if (keys.length === 1) {
      started();
      return;
    }
    res.writeHead(202, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ id: 'job-1', state: 'queued' }));
  });
  const controller = new AbortController();
  const input = { text: '声', character_id: 'voice', max_seconds: 30, steps: 8 };
  const result = request.submit(input, controller.signal);
  const rejected = expect(result).rejects.toMatchObject({ name: 'AbortError' });
  await firstRequest;
  controller.abort();
  await rejected;
  await request.submit(input);
  expect(keys[0]).toBe(keys[1]);
});

it.each([undefined, 0, 121, 1.5, NaN, Infinity])(
  '最大音声長 %s は送信前に拒否する',
  async (max_seconds) => {
    let received = 0;
    const request = await client((_req, res) => {
      received++;
      res.writeHead(202, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ id: 'job-1', state: 'queued' }));
    });
    await expect(
      request.submit({
        text: '声',
        character_id: 'voice',
        max_seconds: max_seconds as number,
        steps: 8,
      }),
    ).rejects.toThrow('最大音声長は1〜120秒の整数');
    expect(received).toBe(0);
  },
);
it.each([undefined, 0, 1, 5, 32, 8.5, NaN, Infinity])(
  '生成ステップ数 %s は送信前に拒否する',
  async (steps) => {
    let received = 0;
    const request = await client((_req, res) => {
      received++;
      res.writeHead(202, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ id: 'job-1', state: 'queued' }));
    });
    await expect(
      request.submit({
        text: '声',
        character_id: 'voice',
        max_seconds: 30,
        steps: steps as number,
      }),
    ).rejects.toThrow('生成ステップ数は4・8・16');
    expect(received).toBe(0);
  },
);

it.each([
  { max_seconds: 1, steps: 4 },
  { max_seconds: 30, steps: 8 },
  { max_seconds: 120, steps: 16 },
])('許容範囲の生成設定 %j を送信する', async (settings) => {
  let captured: unknown;
  const request = await client((req, res) => {
    let body = '';
    req.on('data', (part) => (body += part));
    req.on('end', () => {
      captured = JSON.parse(body);
      res.writeHead(202, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ id: 'job-1', state: 'queued' }));
    });
  });
  await request.submit({ text: '声', character_id: 'voice', ...settings });
  expect(captured).toEqual({ text: '声', character_id: 'voice', ...settings });
});
