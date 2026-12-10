# MyGo 独自プレーヤーの D3D11VA 復号試験

この試験は #197 の CPU 版 `a8d0e219` から分岐しています。[CPU 比較 #197](https://github.com/sh4869221b/niconico-desktop-mygo/pull/197) と [QPC 同期計測 #198](https://github.com/sh4869221b/niconico-desktop-mygo/pull/198) は別の試験枝です。D3D11VA 選択は `mygo_measure58,mygo_ffmpeg_gpu` でビルドした合成素材用テスト EXE だけにあります。通常アプリの既定は従来どおり Media Foundation です。

| 試験経路 | 復号 | 描画へ渡るメモリ | CPU への映像コピー |
| --- | --- | --- | --- |
| FFmpeg CPU 比較 | 既存 CLI の通常復号 | AVI 経由の CPU BGRA | GPU からのダウンロードはなし。CPU で BGRA を処理し、D3D11 描画時はアップロード |
| FFmpeg D3D11VA 必須 | H.264 復号の `d3d11` 面を確認して受理 | `hwdownload` 後の CPU NV12 から変換した AVI の CPU BGRA | あり。その後の描画先は別途記録 |
| Media Foundation 比較 | この試験枝の描画診断だけでは復号器のハードウェア利用を断定しない | `d3d11-shared-texture` または CPU 側の画像を実行時に記録 | D3D11 ハードウェア描画で共有面を読む経路と、ソフトウェア描画経路を分けて判断 |

FFmpeg の `stage=hardware-decode` は DXGI の指定アダプターを事前確認し、CLI の使用アダプター ID と、`hwdownload` 前の `showinfo@mygo_hw` による実フレームの `fmt:d3d11` を照合し、AVI ヘッダーに到達してから出ます。アダプター番号・PCI ベンダー／デバイス ID、DXGI が返す名前と LUID、復号器、転送境界を単独で記録します。`stage=render-path` は描画側の別イベントで、`d3d11-hardware`、明示的な `d3d11-warp`、`d3d11-software-adapter`、`cpu-raster` と描画入力メモリ種別を区別します。Microsoft Basic Render Driver は、DXGI のソフトウェアフラグがなくても PCI ID からソフトウェアと判定します。アダプターを読めない場合は未確認扱いです。復号用アダプターと描画用アダプターが違う場合は、両方の情報を残します。 [DXGI のアダプター列挙](https://learn.microsoft.com/windows/desktop/direct3ddxgi/d3d10-graphics-programming-guide-dxgi)

`ffmpeg -hwaccels` はビルドが持つ実装の一覧です。指定アダプターの不在、ソフトウェアアダプター、D3D11 面を確認できない場合は、独自プレーヤーに `D3D11VA 必須` のエラーを表示します。NV12 に転送できる H.264 8-bit 素材を対象にしています。`hwdownload` はハードウェア入力を要求し、ソフトウェア形式の入力から AVI を開始しません。DXVA2 は今回の比較対象に含めていません。 [FFmpeg の CLI・ハードウェア指定](https://ffmpeg.org/ffmpeg.html) · [hwdownload の実装](https://github.com/FFmpeg/FFmpeg/blob/n7.1.1/libavfilter/vf_hwdownload.c) · [D3D11VA のデバイス選択と転送](https://github.com/FFmpeg/FFmpeg/blob/n7.1.1/libavutil/hwcontext_d3d11va.c)

## 既知の成立条件と CLI の事前確認

実機担当の確認では、Scoop の FFmpeg `n7.1.1-57-g1b48158a23-20250901` と Intel(R) Graphics ドライバー `32.0.101.5813` で、合成の 1280×720・60 fps、H.264 High の fMP4 HLS が D3D11VA で成立しました。CLI の復号器初期化と `pixfmt:d3d11` を確認し、NV12 への転送を必須にした状態で 180 フレーム、復号エラー 0 でした。MyGo の統合経路と GPU 面を維持する経路は別の試験です。

この枝が照合するログも含めて再確認する場合は、用意したローカル合成ファイルを使用します。`$adapter` は比較対象の DXGI アダプター番号、`$media` は合成素材フォルダーです。

```powershell
& $ffmpeg -hide_banner -loglevel info -xerror -nostats -init_hw_device "d3d11va=mygo:$adapter" `
  -hwaccel d3d11va -hwaccel_device mygo -hwaccel_output_format d3d11 -c:v h264 `
  -i (Join-Path $media 'high/index.m3u8') -map '0:v:0' -an `
  -vf 'showinfo@mygo_hw=checksum=0,hwdownload,format=nv12' -frames:v 180 -f null -
```

`Using device` の PCI ID と `showinfo@mygo_hw` のフレーム行の `fmt:d3d11` を確認します。ここでの出力先は確認用の null です。実アプリ側の AVI、描画・弾幕、シーク、終了は下の手順で確かめます。

#198 の QPC 同期試験は CPU 復号版の別基準です。実機担当の合成振幅 0.36 の試験で、音声開始と映像提出の差の中央値は通常 24.663 ms、250 ms 遅延素材 280.681 ms、176.75 秒シーク後 22.710 ms でした。既定振幅 0.18 はその環境の検出閾値に届きませんでした。同期比較を繰り返す場合は両方式で同一の振幅 0.36 の合成入力を使い、振幅と検出条件を記録します。この枝の素材・検出器の既定値は変更していません。

## 同じ H.264/AAC で比較

GitHub Actions の `MyGo-D3D11VA-gpu-fixture-win-x64` を展開し、[従来の合成素材の準備と隔離プロファイル](installed-ffmpeg.md) に従います。既に入っている `ffmpeg.exe` と同じフォルダーの `ffprobe.exe` を使います。比較では音声付きの通常素材を指定します。

```powershell
Remove-Item Env:MYGO_FFMPEG_FIXTURE_SET -ErrorAction SilentlyContinue
$env:MYGO_FFMPEG_FIXTURE_QUALITY = 'high'
$env:MYGO_FFMPEG_FIXTURE_MODE = 'measure'
$testArgs = @('-test.run=^TestFFmpegPlaybackFixture$', '-test.v', '-test.timeout=5m')
Remove-Item Env:MYGO_FFMPEG_FIXTURE_GPU_ADAPTER -ErrorAction SilentlyContinue
Remove-Item Env:MYGO_FFMPEG_FIXTURE_EXECUTABLE -ErrorAction SilentlyContinue
& .\mygo-ffmpeg-gpu-fixture.test.exe @testArgs  # Media Foundation

$env:MYGO_FFMPEG_FIXTURE_EXECUTABLE = $ffmpeg
& .\mygo-ffmpeg-gpu-fixture.test.exe @testArgs  # CPU 復号

$env:MYGO_FFMPEG_FIXTURE_GPU_ADAPTER = '0'   # 比較対象の DXGI アダプター番号
& .\mygo-ffmpeg-gpu-fixture.test.exe @testArgs  # D3D11VA 必須

$env:MYGO_FFMPEG_FIXTURE_MODE = 'gpu-seek'
& .\mygo-ffmpeg-gpu-fixture.test.exe @testArgs
```

`measure` は同じ 1280×720・60 fps の 5〜15 秒で、本体と子孫の CPU 時間・最大ワーキングセットを出します。GPU の Video Decode、Copy、3D は WPR で同じ区間を記録します。CPU に戻したか、D3D11 が WARP だったかも、使用率とは別に記録してください。GPU 診断では FFmpeg のフレーム情報を確認するための追加ログを内部で処理します。負荷差にはその処理も含まれます。

`gpu-seek` は 2 秒付近で一時停止し、11.25 秒へシークします。初期再生とシーク後の両方でハードウェア面を確認し、確定位置、一時停止、合成弾幕のキュー、終了時のプロセスと中継の回収を調べます。`end` では再生完走と終了も確認できます。CI は実 GPU を前提とせず、CPU 入力が厳格経路を通らないこと、不在アダプターのエラーを実際のウィンドウで確認できること、CPU 比較版の通常描画と終了を検証します。

NUCBOX での従来の 720p60 暫定測定では、CPU 復号版は MF の約 3.3 倍の CPU 時間と約 2.7 倍のメモリでした。この数値は D3D11VA の結果には転用できません。今回の試験でも 720p60 の BGRA は約 221 MB/s（10 進）なので、復号の CPU 使用量が下がってもコピーとメモリ帯域は別に評価します。

## GPU 内で表示へ渡す経路

通常の FFmpeg CLI は今回の AVI/stdout に画素のバイト列を書きます。これをそのまま用いると MyGo の描画側で NT 共有テクスチャを開く手段がありません。FFmpeg のライブラリ API では `AV_PIX_FMT_D3D11` のフレームが `ID3D11Texture2D*` と配列スライスを持ちます。このポインターは別プロセスへ直接渡せません。また、デコーダー用配列テクスチャのままシェーダーのリソースビューを作れない場合があります。 [FFmpeg の D3D11 フレーム型](https://github.com/FFmpeg/FFmpeg/blob/n7.1.1/libavutil/hwcontext_d3d11va.h) · [D3D11 のデコーダー用バインド制約](https://learn.microsoft.com/windows/desktop/api/d3d11/ne-d3d11-d3d11_bind_flag)

CPU を通さない試作には、同一アダプター上で FFmpeg のフレームを保持する専用ブリッジが必要です。デコーダー面を GPU 内で共有可能な描画用テクスチャへコピーまたは変換し、同期付き NT 共有ハンドルと PTS・世代を MyGo の D3D11 レンダラーへ渡す構成です。MyGo の MF 経路はすでに GPU 内でテクスチャを共有し、描画側で開く例です。専用ブリッジには同一 LUID、ハンドルの権限と寿命、解像度変更、旧世代の破棄、表示側の読み取り完了の扱いが必要です。GPU 内コピーがある場合は、CPU へのコピーがなくてもゼロコピーとは区別します。標準 CLI の置き換えや専用ブリッジの実装は、この試験枝には含めていません。 [NT 共有ハンドルの作成](https://learn.microsoft.com/windows/win32/api/dxgi1_2/nf-dxgi1_2-idxgiresource1-createsharedhandle) · [描画側の共有リソース読み込み](https://learn.microsoft.com/windows/win32/api/d3d11_1/nf-d3d11_1-id3d11device1-opensharedresource1)
