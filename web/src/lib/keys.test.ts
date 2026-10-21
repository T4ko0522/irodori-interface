import { it, expect } from 'vite-plus/test';
import { readSavedKey, storageKey } from './auth';
it('保存済み鍵を復元し、差替と削除を読み取る', () => {
  const data = new Map<string, string>();
  const storage = { getItem: (k: string) => data.get(k) ?? null };
  expect(readSavedKey(storage)).toBeNull();
  data.set(storageKey, JSON.stringify({ id: 'first', pem: 'pem1' }));
  expect(readSavedKey(storage)?.id).toBe('first');
  data.set(storageKey, JSON.stringify({ id: 'second', pem: 'pem2' }));
  expect(readSavedKey(storage)?.id).toBe('second');
  data.delete(storageKey);
  expect(readSavedKey(storage)).toBeNull();
});
it('壊れた保存データを自動削除しない', () => {
  const data = 'invalid';
  expect(() => readSavedKey({ getItem: () => data })).toThrow('保存済み鍵');
});
