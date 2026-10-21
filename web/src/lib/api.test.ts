import { it, expect } from 'vite-plus/test';
import { canPlay, type Generation } from './api';
it('有効期限の到達時点で再生不可にする', () => {
  const item = { downloadable: true, expires_at: '2026-10-22T00:00:00Z' } as Generation;
  expect(canPlay(item, Date.parse(item.expires_at) - 1)).toBe(true);
  expect(canPlay(item, Date.parse(item.expires_at))).toBe(false);
  expect(canPlay({ ...item, downloadable: false }, 0)).toBe(false);
});
