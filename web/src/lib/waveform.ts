export type TrimRange = { start: number; end: number };
export function trimRange(
  range: TrimRange,
  edge: keyof TrimRange,
  value: number,
  duration: number,
  frame: number,
): TrimRange {
  if (!Number.isFinite(value)) return range;
  return edge === 'start'
    ? { start: Math.max(0, Math.min(value, range.end - frame)), end: range.end }
    : { start: range.start, end: Math.min(duration, Math.max(value, range.start + frame)) };
}
/** PCMのまま読み取り、長い音声も追加のデコードバッファを作らない。 */
export function readWaveform(buffer: ArrayBuffer, bins = 400) {
  const view = new DataView(buffer);
  const text = (offset: number) => String.fromCharCode(...new Uint8Array(buffer, offset, 4));
  const invalid = () => new Error('波形を読み込めません。PCM16 WAVを確認してください。');
  if (buffer.byteLength < 44 || text(0) !== 'RIFF' || text(8) !== 'WAVE') throw invalid();
  let rate = 0,
    channels = 0,
    format = 0,
    bits = 0;
  const chunks: { offset: number; length: number }[] = [];
  for (let offset = 12; offset + 8 <= buffer.byteLength;) {
    const length = view.getUint32(offset + 4, true);
    if (offset + 8 + length > buffer.byteLength) throw invalid();
    const id = text(offset);
    if (id === 'fmt ' && length >= 16) {
      format = view.getUint16(offset + 8, true);
      channels = view.getUint16(offset + 10, true);
      rate = view.getUint32(offset + 12, true);
      bits = view.getUint16(offset + 22, true);
    }
    if (id === 'data') chunks.push({ offset: offset + 8, length });
    offset += 8 + length + (length % 2);
  }
  const frames = chunks.reduce((count, chunk) => count + chunk.length / (channels * 2), 0);
  if (
    format !== 1 ||
    bits !== 16 ||
    ![1, 2].includes(channels) ||
    rate < 8000 ||
    rate > 48000 ||
    !Number.isInteger(frames) ||
    frames <= 0 ||
    chunks.some((c) => c.length % (channels * 2))
  )
    throw invalid();
  const peaks = Array.from({ length: Math.min(bins, frames) }, () => 0);
  let firstFrame = 0;
  for (const chunk of chunks) {
    const count = chunk.length / (channels * 2);
    // 画面用の概形。各区間のサンプル数を制限し、大きなWAVでも操作を妨げない。
    const stride = Math.max(1, Math.floor(frames / peaks.length / 512));
    for (let frame = 0; frame < count; frame += stride) {
      const bin = Math.min(
        peaks.length - 1,
        Math.floor(((firstFrame + frame) / frames) * peaks.length),
      );
      for (let channel = 0; channel < channels; channel++)
        peaks[bin] = Math.max(
          peaks[bin],
          Math.abs(view.getInt16(chunk.offset + (frame * channels + channel) * 2, true)) / 32768,
        );
    }
    firstFrame += count;
  }
  return { peaks, duration: frames / rate, frame: 1 / rate };
}
