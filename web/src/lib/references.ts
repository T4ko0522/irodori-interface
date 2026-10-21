import { base64 } from './auth';
export type WavUpload = { name: string; seconds: number; wav_base64: string };
export async function readReferences(files: File[]): Promise<WavUpload[]> {
  if (files.length < 1 || files.length > 4) throw new Error('参照WAVは1〜4本選んでください。');
  if (files.reduce((n, file) => n + file.size, 0) > 16 * 1024 * 1024)
    throw new Error('参照WAVの合計容量は16 MiB以下です。');
  const result: WavUpload[] = [];
  for (const file of files) {
    const bytes = new Uint8Array(await file.arrayBuffer());
    const view = new DataView(bytes.buffer);
    const text = (o: number, n: number) => new TextDecoder().decode(bytes.subarray(o, o + n));
    if (bytes.length < 44 || text(0, 4) !== 'RIFF' || text(8, 4) !== 'WAVE')
      throw new Error(`${file.name}: RIFF WAVを選んでください。`);
    let rate = 0,
      channels = 0,
      data = 0,
      pcm = false;
    for (let p = 12; p + 8 <= bytes.length;) {
      const size = view.getUint32(p + 4, true);
      if (p + 8 + size > bytes.length) throw new Error(`${file.name}: WAVが破損しています。`);
      if (text(p, 4) === 'fmt ' && size >= 16) {
        pcm = view.getUint16(p + 8, true) === 1 && view.getUint16(p + 22, true) === 16;
        channels = view.getUint16(p + 10, true);
        rate = view.getUint32(p + 12, true);
      }
      if (text(p, 4) === 'data') data += size;
      p += 8 + size + (size % 2);
    }
    const seconds = data / (rate * channels * 2);
    if (
      !pcm ||
      ![1, 2].includes(channels) ||
      rate < 8000 ||
      rate > 48000 ||
      !Number.isFinite(seconds) ||
      seconds < 1 ||
      seconds > 30
    )
      throw new Error(`${file.name}: PCM16・mono/stereo・8〜48 kHz・1〜30秒のWAVが必要です。`);
    result.push({ name: file.name, seconds, wav_base64: base64(bytes) });
  }
  return result;
}
