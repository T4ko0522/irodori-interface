# MPS 実推論の検証記録

2026-10-22 JST、Mac mini（Apple M6、24 GB）、macOS 27.0.1 arm64 で実施した。これは実行可能性の確認であり、性能上限や音質の保証ではない。日本語の自然さ・明瞭さ・話者の一貫性は人間による聴取待ち。

## 再実行

参照リポジトリの推論依存が導入済みの Python 3.12 環境と、以下の Hugging Face キャッシュが必要。

```sh
/Users/t4ko/Project/github.com/Aratako/Irodori-TTS/.venv/bin/python \
  scripts/probe_inference.py \
  --upstream /Users/t4ko/Project/github.com/Aratako/Irodori-TTS \
  --output data/probe

python -m unittest discover -s tests -p test_probe_inference.py
```

プローブはネットワーク取得を無効化し、固定 snapshot のローカル重みを読む。`--cache` でキャッシュのルートを指定できる。SilentCipher が内部で参照するキャッシュの `main` が固定 revision と異なる場合は停止する。`data/` は Git 管理対象外。出力は `report.json`、合成参照音声と各設定の WAV。入力・seed・依存バージョン・ロード時間・推論時間・メモリ・段階別時間・警告を JSON に残す。

## 固定した素材と環境

| 対象 | revision |
| --- | --- |
| Irodori-TTS upstream | `89f9d8fbd4d51ea019867ee1197725ede1df13c5` |
| `Aratako/Irodori-TTS-v4.1-Small` | `2b28324dc263ed5e6638b3cf3dd94c82ead07b4b` |
| `Aratako/Irodori-TTS-v4.1-Small-MF` | `ccc78f5d480b6e51b69b2d5042a14c4da04fea6e` |
| `Aratako/Semantic-DACVAE-Japanese-32dim` | `47376ee24834d7a05a48ebabfe3cde29b3c5e214` |
| `sony/silentcipher` watermark weights | `a1c4d021905e0dc5b24be5f68db5fc4dba410ee1` |
| DACVAE package | `414c20785fc3a28373073ea8ef7a1316eeeaca6e` |
| SilentCipher package | `d46d7d0893a583d8968ab3a6626e2289faec9152` |

text / caption tokenizer はそれぞれのモデル snapshot に同梱された `tokenizer/` を使用。Python 3.12.13、torch / torchaudio 2.10.0、torchcodec 0.10.0、transformers 5.12.1、huggingface-hub 1.23.0、soundfile 0.13.1。

実行には既存の参照リポジトリ `.venv` を使用した。同リポジトリにはユーザーによる `.python-version`、`pyproject.toml`、`requirements.txt`、`uv.lock` の変更があり、Python の要件変更と scipy の追加を含む。それらは変更していない。この結果は当リポジトリの Nix / uv 固定環境からの実推論を検証したものではない。

## 入力と測定方法

- テキスト: `こんにちは。今日は穏やかな一日です。`
- caption: `落ち着いた自然な声で、はっきりと話す。`
- seed: 42、model / codec: MPS、両方 fp32、候補数 1、その他は upstream 既定値。
- Small 40 step の `no_ref=True` で 3.72 秒の新規音声を生成し、これだけを各設定の参照音声に使用した。既存の個人音声は使用していない。
- 各設定は参照音声と caption を併用。音声長は duration predictor に委ねた。Small の参照あり生成は同じ runtime を再利用し、MF は旧 runtime を unload してからロードし、4 → 8 → 16 step と再利用した。
- 推論時間は `synthesize` の前後を測定し、終了時に MPS を同期する。モデルロード時間・WAV 保存と検証時間は含めない。SilentCipher の watermark 処理は含む。各設定 1 回の測定であり、独立した cold / warm ベンチマークではない。
- RSS と MPS allocation は生成前後の値。RSS peak はプロセス開始以降の累積最大値であり、設定ごとの最大値ではない。MPS の値は生成後の snapshot で、処理中の peak ではない。
- 保存前の tensor と保存後に soundfile で読み直した mono WAV の両方について、サンプルが非空かつすべて有限値であることを確認した。無音・歪み・発話内容の正しさを判定する検査ではない。

## 実測

最終測定: 2026-10-22 01:30 JST。全設定の WAV は 48,000 Hz、1 channel、199,680 samples（4.16 秒）、399,404 bytes で、非空・有限値の検査に合格した。

| 設定 | 推論秒 | 生成後 RSS GiB | 累積 RSS peak GiB | 生成後 MPS active GiB | MPS driver GiB |
| --- | ---: | ---: | ---: | ---: | ---: |
| small-40 | 4.713 | 1.418 | 2.120 | 3.659 | 5.683 |
| small-mf-4 | 1.397 | 1.194 | 3.317 | 3.807 | 5.734 |
| small-mf-8 | 1.269 | 1.196 | 3.317 | 3.695 | 5.742 |
| small-mf-16 | 1.557 | 1.198 | 3.317 | 3.677 | 5.742 |

モデルロードは Small 5.321 秒、MF 4.132 秒。合成参照の初回生成は 3.971 秒。

SilentCipher の watermark 処理は有効だった。内部処理で 48 kHz → 44.1 kHz の変換警告が出たが、最終 WAV は 48 kHz mono。ffmpeg 未検出と torch の weight_norm / STFT に関する警告も出た。今回の WAV 保存・再読込と参照音声の再利用には支障がなかった。

通常の単体検証は測定値の集計・非空 / 有限値の拒否・JSON 保存の 5 件。モデルのバイト単位の再現性は検査しない。LaunchAgent、Tunnel、別 PC からの疎通、長文や連続負荷、Nix / uv 固定環境での実推論、聴取確認はこのプローブの対象外。

## 固定開発環境とAPIの追加検証

上記の参照venvによる実証後、当リポジトリのNix Python 3.12.15、uv.lockを使い `uv sync --locked --extra inference`、推論依存のimport、常駐workerのUnix HTTP経由の生成も確認した。学習/UI依存を除いたruntime依存metadataを使用し、sentencepieceはPython 3.12 arm64向けwheelのある0.2.1へ固定した。モデル/codec/watermarkは上表のrevisionを用い、実行時の追加ネットワーク取得を無効化した。

| 設定 | worker HTTP生成秒 | 出力 |
| --- | ---: | --- |
| Small 40 | 4.298 | 48 kHz mono、199,680 frames |
| MF 4 | 1.067 | 同上 |
| MF 8 | 1.092 | 同上 |
| MF 16 | 1.343 | 同上 |

各出力を読み直して非空・有限値を確認。MFの8/16では参照特徴量cacheを再利用し、validationは約0.001秒。モデルを一つずつ保持して切り替えた。これは上表とは別の実行で、load/validationを含まないHTTP生成時間である。実行時reportはignoredの `data/worker-smoke/report.json`。

さらに `scripts/smoke_api.py` で一時鍵・SQLite・ポートを使い、Go API → Unix worker → MPS → WAV取得を検証した。参照音声は同じ合成参照、captionは `落ち着いた自然な声。`、textとseedは上記と同じ。以下は受付リクエスト開始からダウンロード完了までで、pollingやモデル切り替えも含む。初回キャラクター登録でMFをロード済みのため、独立した性能比較には使わない。

| 設定 | 受付〜取得秒 | 出力 |
| --- | ---: | --- |
| 省略時 MF 8 | 2.142 | 48 kHz mono、209,280 frames |
| Small 40 | 7.816 | 同上 |
| MF 4 | 4.716 | 同上 |
| MF 16 | 1.501 | 同上 |

署名なし401、2つの有効鍵での共有取得、失効後401、同じ冪等キー・本文の同じjob ID、不一致本文の409、音声一覧の次cursorを確認した。結果は `data/api-smoke/report.json`、検証WAVも同ディレクトリ。入力は合成音声だけを使用し、秘密鍵と一時SQLiteは終了時に削除した。

制御時計を使うGo統合テストで6時間の境界、GC前410/GC後404、再起動・キャンセル・同時受付・SQLite書込再試行・GC削除失敗と継続を確認した。認証はnonce競合・改ざん・符号化パスを含めrace検出を実行した。これらの成功は公開経路・連続負荷・聴取の確認を代替しない。remote CIはpush前のため未実行。
