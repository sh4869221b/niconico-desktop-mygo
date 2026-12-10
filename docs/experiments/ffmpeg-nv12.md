# FFmpeg の NV12 搬送試験

[#199](https://github.com/sh4869221b/niconico-desktop-mygo/pull/199) の `dc39baaf` を基点に、インストール済み CLI で復号した 8-bit NV12 を AVI の `NV12` パケットで搬送します。音声は既存の 48 kHz ステレオ PCM、時計とシークの処理は従来と同じです。NV12 の Y/UV 面はパイプから読んだ Go バッファのスライスで、GStreamer と同じ `scene.SurfaceNV12` に載せます。D3D11 はそれぞれの面をアップロードし、描画シェーダーで RGB に変換します。ソフトウェア描画時は GPU の色変換と区別します。 [GStreamer の NV12 面](../../dependencies/mygo/ui/video/gst_linux.go) · [D3D11 の面アップロード](../../dependencies/mygo/internal/gpu/d3d11/video.go)

AVI には色メタデータが残らないため、NV12 は FFprobe が返す入力の色行列とレンジを使います。今回のタグなし SDR 素材は旧 FFmpeg の既定の変換に合わせて BT.601 のリミテッドレンジとします。BT.601、BT.709、非定輝度 BT.2020 の SDR を扱い、未知の値を別の既知の値へ暗黙に置き換えません。HDR、色指定が途中で変わる素材、奇数サイズは今回の対象外です。クロマ位置の扱いは既存の MyGo の NV12 表示と同じです。

## 比較

[合成素材と隔離プロファイルの準備](installed-ffmpeg.md) を行い、#199 と同じインストール先の `ffmpeg.exe` と `ffprobe.exe` を指定します。試験 EXE は Actions の `MyGo-D3D11VA-NV12-fixture-win-x64` から取得します。

```powershell
$env:MYGO_FFMPEG_FIXTURE_EXECUTABLE = $ffmpeg
$env:MYGO_FFMPEG_FIXTURE_QUALITY = 'high'
$env:MYGO_FFMPEG_FIXTURE_MODE = 'measure'
$env:MYGO_FFMPEG_FIXTURE_GPU_ADAPTER = '0' # 比較対象の DXGI 番号
$testArgs = @('-test.run=^TestFFmpegPlaybackFixture$', '-test.v', '-test.timeout=5m')
Remove-Item Env:MYGO_FFMPEG_FIXTURE_SET -ErrorAction SilentlyContinue
foreach ($proof in @('first', 'all')) {
  $env:MYGO_FFMPEG_FIXTURE_GPU_PROOF = $proof
  foreach ($pixels in @('bgra', 'nv12')) {
    $env:MYGO_FFMPEG_FIXTURE_PIXELS = $pixels
    & .\mygo-ffmpeg-gpu-fixture.test.exe @testArgs
    if ($LASTEXITCODE) { throw "Fixture failed: $proof / $pixels" }
  }
}
```

- `first` はフィルターを分岐して各デコーダープロセスの先頭 1 フレームだけに `showinfo` を実行します。分岐はフレームの参照を共有します。メイン側では全フレームに `hwdownload` を要求し、選択アダプターと `d3d11` 面の証拠が揃う前に出力を受理しません。シークや画質切替で作ったプロセスでも先頭の証明をやり直します。`all` は #199 と同じ全フレームの証拠出力です。両設定で同じ画素形式を比べると、診断の差を搬送形式の差から切り分けられます。
- `stage=transport-start/end` はメディア位置 5〜15 秒の開始・終了カウンターです。差分から映像ペイロード、アプリの CPU 画素処理と RGBA コピー、D3D11 のアップロード呼び出しと論理バイト数、表示期限を過ぎて飛ばしたフレーム、UI が取る前に上書きしたフレーム、バッファリング開始、音声アンダーランを求めます。`stage=measurement-end` にはアプリと子孫別の CPU 時間、合計ワーキングセット、区間の実時間が出ます。GPU の Video Decode・Copy・3D は同じ区間を WPR で取得します。
- `gpu-seek` では再生成後の D3D11 面と一時停止、確定位置、弾幕キュー、終了時の回収を確認します。`transport-seek` は GPU のない CI でも同じシーク・弾幕・終了試験を CPU 復号の NV12 搬送で実行します。`end` では完走を確認します。音付き同一素材での実機同期は、既存の [#198](https://github.com/sh4869221b/niconico-desktop-mygo/pull/198) と同じ尺度で別に扱います。CI の合成トーン試験はデコードパイプの時間軸を比較し、スピーカーと画面の同期は判定しません。

## どこでコピーされるか

| 720p60 の映像ペイロード | 1 フレーム | 60 フレーム／秒 |
| --- | ---: | ---: |
| BGRA | 3,686,400 B | 221,184,000 B/s |
| NV12 | 1,382,400 B | 82,944,000 B/s |

D3D11VA の両方式に共通する FFmpeg 7.1.1 の論理コピーは、`hwdownload` 内の復号面からステージングテクスチャへの 1 回、マップした面から CPU フレームへの 1 回、そして rawvideo エンコーダーが CPU フレームからパケットへ詰める 1 回です。BGRA には FFmpeg 側の色変換も加わります。その後 AVI がパケットをパイプに書きます。Go は NV12 を 1 フレーム分のバッファで読み、Y/UV に分ける追加の画素コピーを行いません。BGRA は局所的なチャンネル並べ替え後、RGBA ビットマップへのコピーがあります。NV12 の D3D11 アップロードはフレーム当たり 2 面です。カウンターはアプリが渡したバイト数と API 呼び出しを数えます。FFmpeg 内部のステージング、OS のパイプ、ドライバー内部のコピー回数や GPU 側の変換時間は、これらの数値からは分かりません。 [D3D11VA の転送コード](https://github.com/FFmpeg/FFmpeg/blob/n7.1.1/libavutil/hwcontext_d3d11va.c) · [FFmpeg rawvideo エンコーダー](https://github.com/FFmpeg/FFmpeg/blob/n7.1.1/libavcodec/rawenc.c)

標準 CLI の AVI/stdout を維持する限り CPU 読み戻しは残ります。専用の libav/D3D11 ブリッジは、メモリ内の D3D11 テクスチャを取得する API と、同一アダプターで同期した共有テクスチャを扱うコードが必要です。インストール済みの CLI が libav DLL を公開しない静的ビルドなら、既存 EXE を呼ぶだけでは成立しません。共有ビルドが既にある環境でも、対応する ABI の DLL とブリッジが必要です。今回の方式に依存を追加せず GPU 内だけで搬送できる、という結論にはなりません。 [D3D11 の FFmpeg フレーム](https://github.com/FFmpeg/FFmpeg/blob/n7.1.1/libavutil/hwcontext_d3d11va.h) · [D3D11 共有テクスチャ](https://learn.microsoft.com/windows/win32/api/d3d11_1/nf-d3d11_1-id3d11device1-opensharedresource1)
