import { afterEach, it, expect, vi } from 'vite-plus/test';
import { Api, ApiError, canPlay, type Generation } from './api';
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
it('音声生成のリクエストIDを送信ヘッダーと署名の両方に含める', async () => {
  const pair = await crypto.subtle.generateKey('Ed25519', true, ['sign', 'verify']);
  const api = new Api('https://api.example', { id: 'test', pem: '', key: pair.privateKey });
  const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(new Response(null, { status: 204 }));
  vi.stubGlobal('fetch', fetchMock);

  await api.request(
    '/generations',
    'POST',
    { text: 'こんにちは。', style_id: 'style' },
    undefined,
    {
      idempotencyKey: 'generation-request-1',
    },
  );

  const headers = new Headers(fetchMock.mock.calls[0][1]?.headers);
  expect(headers.get('Idempotency-Key')).toBe('generation-request-1');
  const params = headers.get('Signature-Input')?.slice(5);
  expect(params).toContain('"content-type" "idempotency-key")');
  const base = `"@method": POST\n"@authority": api.example\n"@path": /generations\n"@query": ?\n"content-digest": ${headers.get('Content-Digest')}\n"content-type": application/json\n"idempotency-key": generation-request-1\n"@signature-params": ${params}`;
  const signature = headers.get('Signature');
  expect(signature).toBeTruthy();
  expect(
    await crypto.subtle.verify(
      'Ed25519',
      pair.publicKey,
      Buffer.from(signature!.slice(6, -1), 'base64'),
      new TextEncoder().encode(base),
    ),
  ).toBe(true);
});

it.each([
  ['caption_token_limit', 'スタイルの説明が長すぎます。説明を短くして再試行してください。'],
  ['text_token_limit', '読み上げ本文を分割できません。本文を短くするか、表記を見直してください。'],
  ['invalid_normalized_text', '読み上げできる文字がありません。本文を見直してください。'],
  [
    'audio_duration_limit',
    '生成した音声が最大音声長を超えました。上限を増やすか、本文を短くしてください。',
  ],
  ['invalid_audio', '参照音声を読み込めません。音声ファイルを確認してください。'],
  ['inference_failed', '音声生成に失敗しました。時間をおいて再試行してください。'],
])('生成失敗 %s の理由と対処を表示する', (code, message) => {
  expect(new ApiError(422, code).message).toBe(message);
});

it('APIのエラー本文からコードを使い、内部メッセージを表示しない', async () => {
  const pair = await crypto.subtle.generateKey('Ed25519', true, ['sign', 'verify']);
  const api = new Api('https://api.example', { id: 'test', pem: '', key: pair.privateKey });
  vi.stubGlobal(
    'fetch',
    vi.fn<typeof fetch>().mockResolvedValue(
      Response.json(
        {
          code: 'caption_token_limit',
          message: 'secret /private/model/path',
        },
        { status: 422 },
      ),
    ),
  );

  await expect(
    api.json('/generations', 'POST', { text: '本文' }, undefined, {
      idempotencyKey: 'caption-error',
    }),
  ).rejects.toMatchObject({
    status: 422,
    code: 'caption_token_limit',
    message: 'スタイルの説明が長すぎます。説明を短くして再試行してください。',
  });
});
