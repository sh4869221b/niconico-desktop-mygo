# libmpv 0.42.0 の短い終端対照

対象は Windows x64 で、GPU 診断の基点は `69082686f8ce8ba6ce32ce3e583948269122d7ff`。標準 MF と通常起動は従来通り。新しい入口は認証画面や上流配信を開く前に固定の生成素材だけで起動する。キット内の BUILD.json がソース、入力 ZIP、アプリ、ツールチェーン、ビルドタグを特定する。

## Windows で一対を実行

キットの SHA-256 を受け渡し時の値と照合してから展開する。別に用意した公式 libmpv 0.42.0 x64 LGPL の `libmpv-2.dll` を使用する。ZIP は `8e5f77430efc53ef175804ba6618527e3af0448a0dcabf04d3cc72659d1a6fce`、DLL は `94fb87247732c59915cd59808bc582e843a71c22214b7b6c1e5563aa8149cef4`。新しいキットは生成済みの非保護素材を同梱するので、実行に FFmpeg、Python、Go、インストールは不要。[mpv 公式リリース](https://github.com/mpv-player/mpv/releases/tag/v0.42.0)

キットのディレクトリから以下を実行する。引数は既存の公式 DLL のパスに合わせる。画面を見える状態に保つ。コマンドはファイルと DLL のハッシュを確認し、子プロセスにだけ DLL の場所を指定する。

```powershell
.\Test-EOS.ps1 -Dll 'C:\path\to\libmpv-2.dll'
```

無操作の正常対照と巻き戻り対照を順に1回ずつ実施する。通常は合計約20〜30秒、上限は各40秒。正常対照が不適格ならそこで終了する。動画は1280×720・30 fps、H.264/AAC。通常の独自プレイヤーの描画関数、共有テクスチャ、弾幕を使う。両試行とも同じネイティブ D3D11VA、同じアダプター LUID、WASAPI 進行、解放の成立を確認する。選択・生成・消費の LUID、H.264 NV12 デコード能力、実際のデコーダー・出力のメモリ形式、ソフト復号への遷移も検査する。物理画面や実音の同期は測らない。

| 観察 | 判定 |
|---|---|
| 通常で約12秒の真の EOF、壁時計は11〜13.5秒、赤→青→緑→黄の4フェーズ、ネイティブ復号・弾幕・音声時計が成立 | 終了0、`twelve-second-media-observed` |
| 巻き戻りで宣言約12秒に対して実測カーソルが約6秒の真の EOF | ネイティブ復号・弾幕・音声も成立なら終了3、`early-cursor-reproduced`。先頭フレームからの壁時間、各色の初観測時刻・実際のカーソルを併読する |
| 条件不足、端点なし、エラー、手動終了、期限切れ、異なるアダプター | 不明。終了1またはランナーのエラー。無効な引数は終了2 |

フレームの既知の色を、生成側の共有テクスチャから1画素ずつ読み、解放成功時だけ採用する。250 ms 以上離し最大64回。色が観測されないだけでは、その区間の全フレームがデコードされなかったとは断定できない。時刻と `END_FILE` イベント、`eof-reached`、アプリが閉じた状態を分ける。イベントが0件なら reason は未観測。`keep-open=yes` を維持する。

## 時刻とリレーの切り分け

全4ケースは同じ一回の符号化から生成する。各トラック6個のフラグメント、同じサンプルと順序、4番直前の明示的な `EXT-X-DISCONTINUITY` を持つ。元の6個をすべて使用する。先行の `timestamp-reset` は1〜3を繰り返していた。この対照は後半の画像と音も固有で、3秒ごとに色と音程が変わる。

| 入力 | 制御した差分 |
|---|---|
| control | 約12秒の連続した入力時計 |
| rewind | 4〜6番の `tfdt` と `sidx` の時刻だけを両トラックで6秒戻す |
| offset | 全フラグメントの両時計を64秒進める。相対的な長さは同じ |
| declaration | 宣言区間長を2倍にする。入力時計とサンプルは control と同一 |

Go の試験は直結と既存の本番 HLS 中継関数を経由した両方を FFprobe に渡し、全パケットの内容 SHA-256、順序、PTS・DTS・持続時間を照合する。上流はメモリ内の固定マップで、実配信へのネットワーク経路は持たない。公式 DLL の素のクライアントも、MyGo のイベントアダプターから独立に EOF・再生位置・音声時計・壁時間を調べる。そこで使う `ao=null/vo=null` は GPU や WASAPI の判定から除外する。

```sh
go test -mod=readonly -tags mygo_experiment_mpv -v -run '^TestEOS' .
python3 internal/mpvfixture/eos_generate.py MyGo-eos-controls.zip
# 上の生成器が印字した SHA-256 を PIN に指定する
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -mod=readonly -trimpath -buildvcs=true \
  -tags mygo_experiment_mpv -ldflags "-X main.eosFixtureSHA=$PIN" -o MyGo-eos.exe .
```

旧実配信は中継の完全な順番付き転送が音声・映像各240、宣言約1439.2秒。実再生は636.079秒でエンジンが開いた状態で `eof-reached`。観測された音声キャッシュ終端は95.945秒、映像は635.967秒だった。元フラグメントの時計は配信の保護宣言により観測対象外だった。合成の時刻巻き戻りと同じ現象かは確定できない。旧リレーの中断処理を修正した試験でも同じ停止位置で、完全転送が確認された試験を単なる件数で判定していない。この実験は入力を受け取ったまま記録し、再生位置の水増し、リトライ、自動シーク、実素材の時刻書換えを行わない。[旧転送・demux 診断](https://github.com/sh4869221b/niconico-desktop-mygo/blob/7db5d129bbbb5e1733f7b6ee21667e225e696624/verification/backend-comparison/AppOutput-HLS-Demux.md) · [旧 fMP4 診断](https://github.com/sh4869221b/niconico-desktop-mygo/blob/33a89a4d63bc0b063a564fb6ebe189ec19cb14bb/verification/backend-comparison/AppOutput-HLS-FMP4-Clock.md)

異なる HLS の時刻系列は不連続タグで正規に示せる。mpv の自動タイムスタンプ直線化は主に Ogg 音声用で、0.42.0 の説明は映像の正しさを保証していない。実配信の時計は不明のため、このオプションを適用する根拠はない。[RFC 8216 §4.3.2.3](https://www.rfc-editor.org/rfc/rfc8216#section-4.3.2.3) · [mpv 0.42.0 のタイムスタンプオプション](https://github.com/mpv-player/mpv/blob/v0.42.0/DOCS/man/options.rst#L4181-L4195) · [同版の lavf パケット処理](https://github.com/mpv-player/mpv/blob/v0.42.0/demux/demux_lavf.c)
