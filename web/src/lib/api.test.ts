import { afterEach, it, expect, vi } from 'vite-plus/test';
import { Api, canPlay, type Generation } from './api';
import { referenceBody } from './references';
afterEach(() => vi.unstubAllGlobals());
it('有効期限の到達時点で再生不可にする', () => {
  const item = { downloadable: true, expires_at: '2026-10-22T00:00:00Z' } as Generation;
  expect(canPlay(item, Date.parse(item.expires_at) - 1)).toBe(true);
  expect(canPlay(item, Date.parse(item.expires_at))).toBe(false);
  expect(canPlay({ ...item, downloadable: false }, 0)).toBe(false);
});
it('参照音声の本文BlobをJSON文字列化せず署名付きでfetchに渡す', async () => {
  const pair = await crypto.subtle.generateKey('Ed25519', true, ['sign', 'verify']);
  const api = new Api('https://api.example', { id: 'test', pem: '', key: pair.privateKey });
  const body = referenceBody([
    { name: 'test.wav', seconds: 1, wav_base64: new Blob(['YWJj', 'ZA==']) },
  ]);
  const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(new Response(null, { status: 204 }));
  vi.stubGlobal('fetch', fetchMock);

  await api.request('/characters/test/references', 'PUT', body);

  expect(fetchMock).toHaveBeenCalledWith(
    new URL('https://api.example/characters/test/references'),
    expect.objectContaining({ body }),
  );
  const headers = new Headers(fetchMock.mock.calls[0][1]?.headers);
  const digest = Buffer.from(
    await crypto.subtle.digest('SHA-256', await body.arrayBuffer()),
  ).toString('base64');
  expect(headers.get('Content-Digest')).toBe(`sha-256=:${digest}:`);
  expect(headers.get('Content-Type')).toBe('application/json');
});
