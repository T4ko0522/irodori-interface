import { base64 } from './auth';
export type WavUpload = { name: string; seconds: number; wav_base64: Blob };
export function referenceBody(
  references: WavUpload[],
  metadata?: { name: string; description: string; caption: string },
): Blob {
  const parts: BlobPart[] = [
    metadata ? `${JSON.stringify(metadata).slice(0, -1)},` : '{',
    '"references":[',
  ];
  references.forEach((file, index) => {
    if (index) parts.push(',');
    parts.push('{"wav_base64":"', file.wav_base64, '"}');
  });
  parts.push(']}');
  return new Blob(parts, { type: 'application/json' });
}
export function validateReferenceCount(count: number, maxFiles = 4): void {
  const limit = Math.min(4, Math.max(0, maxFiles));
  if (limit === 0)
    throw new Error('参照音声は上限4本です。追加するには既存の音声を削除してください。');
  if (count < 1 || count > limit) throw new Error(`参照WAVは1〜${limit}本選んでください。`);
}
export async function readReferences(files: File[], maxFiles = 4): Promise<WavUpload[]> {
  validateReferenceCount(files.length, maxFiles);
  if (files.reduce((n, file) => n + file.size, 0) > 500_000_000)
    throw new Error('参照WAVの合計容量は500MB以下です。');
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
      data === 0
    )
      throw new Error(
        `${file.name}: 音声データを含むPCM16・mono/stereo・8〜48 kHzのWAVが必要です。`,
      );
    const chunks: BlobPart[] = [];
    // 3の倍数で区切り、base64のパディングを最終チャンクだけに付ける。
    const chunkSize = 3 * 8192;
    for (let offset = 0; offset < bytes.length; offset += chunkSize)
      chunks.push(new Blob([base64(bytes.subarray(offset, offset + chunkSize))]));
    result.push({ name: file.name, seconds, wav_base64: new Blob(chunks) });
  }
  return result;
}
