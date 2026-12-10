# libmpv 0.42.0 の D3D11 復号を合成動画で判定する

対象は独自プレイヤーの Windows x64 検証ビルド。起点は旧 D3D11 試作 `215faa77fde9b0c617bc86c00bd61fff62d52591`。診断スイッチはブラウザー起動前に固定の合成素材を生成し、通常の MyGo 映像ビュー、弾幕、シーク処理を使用する。既定の Media Foundation を使う通常ビルドでは追加の計測をコンパイル時に除去する。

### 実行

Go は go.mod の版、FFmpeg は libx264/AAC 対応版を使う。DLL は [mpv 公式 v0.42.0](https://github.com/mpv-player/mpv/releases/tag/v0.42.0) の Windows x64 LGPL ZIP から作業用フォルダーに展開する。アーカイブの SHA-256 は `8e5f77430efc53ef175804ba6618527e3af0448a0dcabf04d3cc72659d1a6fce`、`libmpv-2.dll` は `94fb87247732c59915cd59808bc582e843a71c22214b7b6c1e5563aa8149cef4`。アプリも DLL をロードする前にこのハッシュを検証する。リポジトリには検証ソースだけを置く。

```powershell
$env:MYGO_LIBMPV_DLL = (Resolve-Path .\mpv042\libmpv-2.dll).Path
$exe = Join-Path $env:TEMP 'MyGo-mpv042-gpu.exe'
go build -mod=readonly -tags mygo_experiment_mpv -o $exe .
& $exe --libmpv-gpu-fixture native
```

GPU 必須の一回は上のコマンドで完了する。`ModePassed`、`NativeGPUOK`、終了コードを確認する。ハードウェア必須で三方式を同じ条件で調べる場合は、上の個別実行を省き、次を一度実行する。

```powershell
./internal/mpvfixture/run_gpu_checks.ps1 -Executable $exe -RequireNative
```

スクリプトは native → copyback → software の順に、前のプロセスの終了を待って次を実行する。各ケースは20秒の素材を使い、3秒台以降の赤褐色の区間で一時停止し、通常のシーク処理を一度呼ぶ。12.050秒の白いフラッシュを停止中に保持し、復号再開通知、目標位置、バックエンドの pause、描画テクスチャ上の白を独立に確認する。再生再開後は赤褐色への変化、弾幕、終端と解放まで確認する。2.5秒以内に停止中の白を確認できなければ、終端の観測に進み、映像・シーク判定は失格となる。ウィンドウ内の期限は28秒、各プロセスの外側の期限は70秒。数値と固定の診断項目だけを標準出力に出す。任意の動画や URL を受け取る引数はない。

### 判定項目

| 項目 | 根拠 |
| --- | --- |
| 選択・生成・描画 GPU | MyGo のウィンドウ用ハードウェアデバイスから DXGI アダプターを取得し、同じアダプターを明示して libmpv 専用の D3D11 デバイスを作る。選択時、生成したデバイス、窓側が共有テクスチャを実際に開いて SRV とキー付き排他を取得した時点のそれぞれで LUID・ベンダー・デバイス ID・software フラグを記録する。 |
| 実復号・出力形式 | シーク前後の映像で `hwdec-current`、実コーデックとデコーダー名、`video-dec-params/pixelformat` と `hw-pixelformat`、`video-out-params/pixelformat` を記録する。既知の値が途中で変われば方式の判定は unknown。 |
| native | 実際に `d3d11va`、デコーダー出力と VO 入力が共に `d3d11`、基底 NV12、選択した非ソフトアダプターで H.264 VLD/NV12 対応、三者同一 LUID を要求する。公式 API の契約により復号デバイス LUID を生成側から特定する。通常の映像は GPU 内で BGRA8 の共有テクスチャへ描画される。ドライバー内部のコピー回数や物理スキャンアウトは観測対象外。 |
| copyback | `d3d11va-copy` と CPU メモリのデコーダー出力・VO 入力を確認する。復号フレームを CPU に戻し、描画用に再アップロードする。libmpv が別に作る復号デバイスの LUID は取得できず空欄となる。実際にこの方式を観測した場合は `HardwareDecoderReported=true`、`SelectedGPUDecodeVerified=false` と区別する。 |
| software | `hwdec-current=no` と CPU メモリの画素形式を確認する。共有テクスチャへの描画が成功しても、native / copyback 指定の結果は失格、終了コード1。software 指定の終了コード0は陰性対照の成功を表す。 |
| CPU 転送の計測範囲 | `RasterRequests` は MyGo のフルフレーム CPU フォールバックを要求した回数。方式に伴うフルフレーム転送は入出力画素形式と実装で分類する。合成画素の読取は各相で最大16回、既知の1画素のみ。実際に読んだバイト数を `ProbeReadBytes` に分離する。 |

[mpv の D3D11 API 契約](https://github.com/mpv-player/mpv/blob/v0.42.0/include/mpv/render_d3d11.h#L53-L86) と [D3D11VA のフレーム受け渡し実装](https://github.com/mpv-player/mpv/blob/v0.42.0/video/out/d3d11/hwdec_d3d11va.c) を参照。既定の native 経路には GPU 内コピーがある。`CheckVideoDecoderFormat` はドライバーの対応宣言で、実復号の条件と別に記録する。[Microsoft の API 仕様](https://learn.microsoft.com/en-us/windows/win32/api/d3d11/nf-d3d11-id3d11videodevice-checkvideodecoderformat)

Windows のプライマリアダプターが Microsoft Basic Render Driver の場合、software フラグが立たないことがある。診断では `1414:008c` も明示的にソフトウェアアダプターとして分類し、LUID の一致を独立に報告する。このアダプター上で D3D11 のテクスチャを描けても、ハードウェア描画・復号の根拠にはならない。[Microsoft の DXGI 解説](https://learn.microsoft.com/en-us/windows/win32/direct3ddxgi/d3d10-graphics-programming-guide-dxgi#new-info-about-enumerating-adapters-for-windows-8)

### 素材の照合と独立の採用条件

720p60 の素材は [FFmpeg 候補の生成器](https://github.com/sh4869221b/niconico-desktop-mygo/blob/a8d0e2194ab98a919b2841fc1ffcfbdc6d5de397/tools/ffmpeg_experiment/fixture.py) の標準生成の `high/index.m3u8` と同じ。比較には同じ FFmpeg ビルドを使う。`index.m3u8`、`init.mp4`、`index0.m4s` 〜 `index9.m4s` をファイル名順（ASCII）にし、UTF-8 の `ファイル名 + 半角空白 + 小文字の SHA-256 + LF` の連結を SHA-256 に通す。全方式でこの `AssetSHA256` が一致した試行を採用する。MF/FFmpeg の実行担当は同じ `high` ディレクトリをループバックのみで使用できる。

```powershell
& $exe --libmpv-fixture balanced
& $exe --libmpv-fixture timestamp-reset
```

上記は従来の12秒の正常／時刻不連続対照。正常では宣言・観測終端とも約12秒、不連続対照では同じ12秒の宣言に対し約6秒の終端を識別する。音声側は WASAPI 選択と進行した音声時計で別判定し、端点がなければ `WASAPIClockOK=false`。720p モードの終了コードは要求した復号・映像・シーク・終了経路の検証結果で、物理映像と音声の同期には別途観測が必要。以前の実配信 636.079秒での早期終了は独立した未解決条件として保留する。今回の手順は実配信へアクセスしない。
