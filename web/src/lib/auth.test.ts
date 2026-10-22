import { describe, it, expect } from 'vite-plus/test';
import { importCredential, signRequest } from './auth';
describe('ブラウザー署名', () => {
  it('Goのcanonical表現でescaped pathと未加工queryを署名する', async () => {
    const pair = await crypto.subtle.generateKey('Ed25519', true, ['sign', 'verify']);
    const pem = `-----BEGIN PRIVATE KEY-----\n${Buffer.from(await crypto.subtle.exportKey('pkcs8', pair.privateKey)).toString('base64')}\n-----END PRIVATE KEY-----`;
    const credential = await importCredential('test', pem);
    const headers = await signRequest(
      credential,
      new URL('https://api.example/a%2Fb?x=%2f&x=+'),
      'PATCH',
      '{"name":"声"}',
      { now: 1700000000, nonce: 'nonce-000000000000000001' },
    );
    expect(headers.get('Signature-Input')).toBe(
      'sig1=("@method" "@authority" "@path" "@query" "content-digest" "content-type");created=1700000000;expires=1700000300;nonce="nonce-000000000000000001";keyid="test";alg="ed25519"',
    );
    const params = headers.get('Signature-Input')!.slice(5);
    const base = `"@method": PATCH\n"@authority": api.example\n"@path": /a%2Fb\n"@query": ?x=%2f&x=+\n"content-digest": ${headers.get('Content-Digest')}\n"content-type": application/json\n"@signature-params": ${params}`;
    const sig = Buffer.from(headers.get('Signature')!.slice(6, -1), 'base64');
    expect(
      await crypto.subtle.verify('Ed25519', pair.publicKey, sig, new TextEncoder().encode(base)),
    ).toBe(true);
  });
  it('引用符を含む鍵IDを拒否する', async () => {
    await expect(importCredential('bad"', 'x')).rejects.toThrow();
  });
  it('Blob本文のUTF-8バイト列を文字列本文と同じdigestと署名にする', async () => {
    const pair = await crypto.subtle.generateKey('Ed25519', true, ['sign', 'verify']);
    const credential = { id: 'test', pem: '', key: pair.privateKey };
    const url = new URL('https://api.example/characters');
    const body = '{"name":"声","references":[{"wav_base64":"YWJjZA=="}]}';
    const options = { now: 1700000000, nonce: 'nonce-000000000000000001' };
    const textHeaders = await signRequest(credential, url, 'POST', body, options);
    const blobHeaders = await signRequest(
      credential,
      url,
      'POST',
      new Blob([body.slice(0, 10), body.slice(10)], { type: 'application/json' }),
      options,
    );

    expect(Object.fromEntries(blobHeaders)).toEqual(Object.fromEntries(textHeaders));
    expect(blobHeaders.get('Content-Type')).toBe('application/json');
  });
});
