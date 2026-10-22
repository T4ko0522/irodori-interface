import { it, expect } from 'vite-plus/test';
import { readReferences, referenceBody, validateReferenceCount } from './references';
function wav(dataSize = 16000) {
  const bytes = new Uint8Array(dataSize + 44);
  const view = new DataView(bytes.buffer);
  const text = (o: number, s: string) => bytes.set(new TextEncoder().encode(s), o);
  text(0, 'RIFF');
  view.setUint32(4, dataSize + 36, true);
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
  view.setUint32(40, dataSize, true);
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

it.each([
  { sizes: [8000], seconds: [0.5] },
  { sizes: [496000], seconds: [31] },
  { sizes: [1936000], seconds: [121] },
  { sizes: [496000, 496000, 496000, 496000], seconds: [31, 31, 31, 31] },
])('参照WAVを時間の上下限なしで許可する ($seconds 秒)', async ({ sizes, seconds }) => {
  const uploads = await readReferences(sizes.map((size) => wav(size)));

  expect(uploads.map((upload) => upload.seconds)).toEqual(seconds);
});

it('音声データが空の参照WAVを拒否する', async () => {
  await expect(readReferences([wav(0)])).rejects.toThrow();
});

it.each([160000, 160002, 160004])(
  'チャンク境界と末尾パディングを保って参照WAVをbase64 Blobにする (%i bytesのPCM)',
  async (dataSize) => {
    const file = wav(dataSize);
    const [upload] = await readReferences([file]);

    expect(upload.wav_base64).toBeInstanceOf(Blob);
    expect(await upload.wav_base64.text()).toBe(
      Buffer.from(await file.arrayBuffer()).toString('base64'),
    );
  },
);

it.each([undefined, { name: '声"\\', description: '説明\n本文', caption: '日本語' }])(
  '参照音声付きJSONの本文Blobを既存API形式で生成する (%j)',
  async (metadata) => {
    const files = [wav(160000), wav(160002)];
    const uploads = await readReferences(files);
    const body = referenceBody(uploads, metadata);

    expect(body).toBeInstanceOf(Blob);
    expect(body.type).toBe('application/json');
    expect(JSON.parse(await body.text())).toEqual({
      ...metadata,
      references: await Promise.all(
        files.map(async (file) => ({
          wav_base64: Buffer.from(await file.arrayBuffer()).toString('base64'),
        })),
      ),
    });
  },
);

it.each([{ sizes: [500_000_000] }, { sizes: [250_000_000, 250_000_000] }])(
  '参照WAVの合計容量が500MBちょうどなら許可する ($sizes bytes)',
  async ({ sizes }) => {
    const files = sizes.map((size) => {
      const file = wav();
      Object.defineProperty(file, 'size', { value: size });
      return file;
    });

    await expect(readReferences(files)).resolves.toHaveLength(sizes.length);
  },
);

it.each([{ sizes: [500_000_001] }, { sizes: [250_000_000, 250_000_001] }])(
  '参照WAVの合計容量が500MBを1 byte超えたら拒否する ($sizes bytes)',
  async ({ sizes }) => {
    const files = sizes.map((size) => {
      const file = wav();
      Object.defineProperty(file, 'size', { value: size });
      return file;
    });

    await expect(readReferences(files)).rejects.toThrow('参照WAVの合計容量は500MB以下です。');
  },
);

it('追加時は残り本数を超えるWAVを読み込み前に拒否する', async () => {
  await expect(readReferences([wav(), wav()], 1)).rejects.toThrow('1〜1本');
});
it('残り枠以内なら追加音声だけを読み込める', async () => {
  await expect(readReferences([wav(), wav()], 2)).resolves.toHaveLength(2);
});
it('保存時に残り本数が減っていた場合は追加件数を再検証する', () => {
  expect(() => validateReferenceCount(2, 1)).toThrow('1〜1本');
  expect(() => validateReferenceCount(1, 0)).toThrow('上限4本');
});
