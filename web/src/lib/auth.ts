export type SavedKey = { id: string; pem: string };
export type Credential = SavedKey & { key: CryptoKey };
export const storageKey = 'irodori.credential.v1';
export function base64(bytes: Uint8Array): string {
  let result = '';
  for (let i = 0; i < bytes.length; i += 8192)
    result += String.fromCharCode(...bytes.subarray(i, i + 8192));
  return btoa(result);
}
export async function importCredential(id: string, pem: string): Promise<Credential> {
  if (!/^[\x21-\x7e]{1,100}$/.test(id) || /["\\]/.test(id))
    throw new Error('鍵IDは引用符と逆斜線を除く1〜100文字のASCIIで入力してください。');
  const match =
    /^\s*-----BEGIN PRIVATE KEY-----\s+([A-Za-z0-9+/=\s]+)-----END PRIVATE KEY-----\s*$/.exec(pem);
  if (!match) throw new Error('PKCS#8 PEM形式の秘密鍵を選んでください。');
  try {
    const bytes = Uint8Array.from(atob(match[1].replace(/\s/g, '')), (c) => c.charCodeAt(0));
    const key = await crypto.subtle.importKey('pkcs8', bytes, 'Ed25519', false, ['sign']);
    return { id, pem, key };
  } catch {
    throw new Error('Ed25519秘密鍵を読み込めませんでした。');
  }
}
export async function signRequest(
  credential: Credential,
  url: URL,
  method: string,
  body: string | Blob = '',
  options?: { now?: number; nonce?: string; idempotencyKey?: string },
): Promise<Headers> {
  const now = options?.now ?? Math.floor(Date.now() / 1000);
  const nonce =
    options?.nonce ??
    base64(crypto.getRandomValues(new Uint8Array(24)))
      .replace(/\+/g, '-')
      .replace(/\//g, '_');
  const bodyBytes =
    body instanceof Blob ? await body.arrayBuffer() : new TextEncoder().encode(body);
  const digest = `sha-256=:${base64(new Uint8Array(await crypto.subtle.digest('SHA-256', bodyBytes)))}:`;
  const components = ['@method', '@authority', '@path', '@query', 'content-digest'];
  const values = [method.toUpperCase(), url.host, url.pathname, url.search || '?', digest];
  if (body) {
    components.push('content-type');
    values.push('application/json');
  }
  if (method.toUpperCase() === 'POST' && decodeURIComponent(url.pathname) === '/generations') {
    if (!options?.idempotencyKey) throw new Error('音声生成のリクエストIDが必要です。');
    components.push('idempotency-key');
    values.push(options.idempotencyKey);
  }
  const params = `(${components.map((x) => `"${x}"`).join(' ')});created=${now};expires=${now + 300};nonce="${nonce}";keyid="${credential.id}";alg="ed25519"`;
  const base = components
    .map((x, i) => `"${x}": ${values[i]}`)
    .concat(`"@signature-params": ${params}`)
    .join('\n');
  const signature = await crypto.subtle.sign(
    'Ed25519',
    credential.key,
    new TextEncoder().encode(base),
  );
  const headers = new Headers({
    'Content-Digest': digest,
    'Signature-Input': `sig1=${params}`,
    Signature: `sig1=:${base64(new Uint8Array(signature))}:`,
  });
  if (body) headers.set('Content-Type', 'application/json');
  if (options?.idempotencyKey) headers.set('Idempotency-Key', options.idempotencyKey);
  return headers;
}
export function readSavedKey(storage: Pick<Storage, 'getItem'>): SavedKey | null {
  const raw = storage.getItem(storageKey);
  if (!raw) return null;
  try {
    const data: unknown = JSON.parse(raw);
    if (
      typeof data === 'object' &&
      data !== null &&
      'id' in data &&
      'pem' in data &&
      typeof data.id === 'string' &&
      typeof data.pem === 'string'
    )
      return { id: data.id, pem: data.pem };
  } catch {
    /* 保存済みデータは削除せず設定画面で修復する */
  }
  throw new Error('保存済み鍵を読み込めません。接続設定から鍵を差し替えてください。');
}
