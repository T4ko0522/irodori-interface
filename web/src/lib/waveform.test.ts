import { describe, expect, it } from 'vite-plus/test';
import { readWaveform, trimRange } from './waveform';
function wav(samples: number[], channels = 1) {
  const data = new ArrayBuffer(44 + samples.length * 2);
  const view = new DataView(data);
  const text = (at: number, value: string) =>
    [...value].forEach((c, i) => view.setUint8(at + i, c.charCodeAt(0)));
  text(0, 'RIFF');
  view.setUint32(4, data.byteLength - 8, true);
  text(8, 'WAVE');
  text(12, 'fmt ');
  view.setUint32(16, 16, true);
  view.setUint16(20, 1, true);
  view.setUint16(22, channels, true);
  view.setUint32(24, 8000, true);
  view.setUint16(32, channels * 2, true);
  view.setUint16(34, 16, true);
  text(36, 'data');
  view.setUint32(40, samples.length * 2, true);
  samples.forEach((s, i) => view.setInt16(44 + i * 2, s, true));
  return data;
}
describe('参照音声の波形', () => {
  it('長い音声も表示用の400点に集約し、長さは全フレームから保つ', () => {
    const result = readWaveform(wav(Array.from({ length: 80_000 }, () => 16384)));
    expect(result.duration).toBe(10);
    expect(result.peaks).toHaveLength(400);
    expect(new Set(result.peaks)).toEqual(new Set([0.5]));
  });
  it('壊れたWAVは編集を開始せずエラーにする', () => {
    expect(() => readWaveform(new ArrayBuffer(12))).toThrow('PCM16 WAV');
    const data = wav([1, 2]);
    new DataView(data).setUint32(40, 100, true);
    expect(() => readWaveform(data)).toThrow('PCM16 WAV');
  });
  it('1フレームの音声も長さの下限を設けず編集可能にする', () => {
    const result = readWaveform(wav([16384]));
    expect(result.duration).toBe(1 / 8000);
    expect(result.peaks).toEqual([0.5]);
  });
  it('左右どちらのチャンネルの振幅も表示し、フレームから長さを求める', () => {
    const result = readWaveform(wav([0, -32768, 16384, 0, 0, 8192, 0, 0], 2), 2);
    expect(result.duration).toBe(4 / 8000);
    expect(result.peaks).toEqual([1, 0.25]);
  });
});
describe('トリミング範囲', () => {
  it('終了位置は最後のサンプルまで選択でき、開始位置と重ならない', () => {
    expect(trimRange({ start: 1, end: 3 }, 'end', 9, 4, 0.01)).toEqual({ start: 1, end: 4 });
    expect(trimRange({ start: 1, end: 3 }, 'end', 0, 4, 0.01)).toEqual({ start: 1, end: 1.01 });
  });
  it('数値欄の編集中の空値で選択を壊さない', () => {
    expect(trimRange({ start: 1, end: 3 }, 'end', Number.NaN, 4, 0.01)).toEqual({
      start: 1,
      end: 3,
    });
  });
  it('開始位置を終了より手前かつ音声内に制限する', () => {
    expect(trimRange({ start: 1, end: 3 }, 'start', 9, 4, 0.01)).toEqual({ start: 2.99, end: 3 });
    expect(trimRange({ start: 1, end: 3 }, 'start', -1, 4, 0.01)).toEqual({ start: 0, end: 3 });
  });
});
