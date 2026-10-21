import { it, expect } from 'vite-plus/test';
import { readReferences } from './references';
function wav() {
  const bytes = new Uint8Array(16044);
  const view = new DataView(bytes.buffer);
  const text = (o: number, s: string) => bytes.set(new TextEncoder().encode(s), o);
  text(0, 'RIFF');
  view.setUint32(4, 16036, true);
  text(8, 'WAVE');
  text(12, 'fmt ');
  view.setUint32(16, 16, true);
  view.setUint16(20, 1, true);
  view.setUint16(22, 1, true);
  view.setUint32(24, 8000, true);
  view.setUint32(28, 16000, true);
  view.setUint16(32, 2, true);
  view.setUint16(34, 16, true);
  text(36, 'data');
  view.setUint32(40, 16000, true);
  return new File([bytes], 'test.wav');
}
it('PCM16 WAVを検証して全選択ファイルの情報を返す', async () => {
  const files = await readReferences([wav(), wav()]);
  expect(files).toHaveLength(2);
  expect(files[0].seconds).toBe(1);
  expect(files[0].name).toBe('test.wav');
});
it('不正形式や件数超過を拒否する', async () => {
  await expect(readReferences([new File(['bad'], 'bad.wav')])).rejects.toThrow('RIFF');
  await expect(readReferences([wav(), wav(), wav(), wav(), wav()])).rejects.toThrow('1〜4');
});
