import { it, expect } from 'vite-plus/test';
import { KeySession } from './key-session';
import { storageKey } from './auth';
function storage() {
  const data = new Map<string, string>();
  return {
    getItem: (key: string) => data.get(key) ?? null,
    setItem: (key: string, value: string) => {
      data.set(key, value);
    },
    removeItem: (key: string) => {
      data.delete(key);
    },
  };
}
async function pem() {
  const pair = await crypto.subtle.generateKey('Ed25519', true, ['sign', 'verify']);
  return `-----BEGIN PRIVATE KEY-----\n${Buffer.from(await crypto.subtle.exportKey('pkcs8', pair.privateKey)).toString('base64')}\n-----END PRIVATE KEY-----`;
}
it('認証確認後にだけ保存し、新セッションで保存済み鍵を復元する', async () => {
  const store = storage();
  const session = new KeySession(store, async () => {});
  const key = await pem();
  expect(store.getItem(storageKey)).toBeNull();
  await session.connect('first', key);
  expect(JSON.parse(store.getItem(storageKey)!).id).toBe('first');
  expect((await new KeySession(store, async () => {}).restore())?.id).toBe('first');
  await session.connect('second', key);
  expect(JSON.parse(store.getItem(storageKey)!).id).toBe('second');
  session.forget();
  expect(store.getItem(storageKey)).toBeNull();
});
it('通信失敗で既存の鍵を維持する', async () => {
  const store = storage();
  store.setItem(storageKey, JSON.stringify({ id: 'old', pem: await pem() }));
  const session = new KeySession(store, async () => {
    throw new Error('network');
  });
  await expect(session.restore()).rejects.toThrow('network');
  expect(JSON.parse(store.getItem(storageKey)!).id).toBe('old');
  await expect(session.connect('new', await pem())).rejects.toThrow('network');
  expect(JSON.parse(store.getItem(storageKey)!).id).toBe('old');
});
it('キャンセル後の遅延成功は鍵を保存しない', async () => {
  const store = storage();
  let release!: () => void;
  let started!: () => void;
  const ready = new Promise<void>((r) => (started = r));
  const session = new KeySession(store, async () => {
    started();
    await new Promise<void>((r) => (release = r));
  });
  const pending = session.connect('new', await pem());
  await ready;
  session.cancel();
  release();
  expect(await pending).toBeNull();
  expect(store.getItem(storageKey)).toBeNull();
});
