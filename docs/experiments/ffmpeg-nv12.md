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

## 音声が途切れる箇所を調べる

実機の `295256f` では、`Start-Process -WindowStyle Hidden` で起動すると、#199 を含む全 GPU 条件で D3D11 面を確認した後、初回再生の完了を観測できませんでした。上記の `&` で直接起動した場合は、GPU の BGRA と NV12、CPU 復号の NV12 で完走した計測区間と子プロセスの回収を確認しました。この比較では表示可能なウィンドウが必要です。

同じ 720p60、合成トーン +250 ms、振幅 0.36 の約 5〜15 秒で、GPU 復号の BGRA 1 試行と NV12 2 試行は、いずれも `audio_underruns` と `buffering_starts` が 2 から 7 に増えました。CPU 復号の NV12 では両方とも 0 でした。これは枯渇とバッファリング遷移の件数です。消失サンプル数、耳で聞いた途切れ、A/V のずれはこの数値から求まりません。WASAPI が空で、クロックが書き込み済みサンプルの終端に到達したとき、アプリはその終端で時計を止め、未提出の PCM を保持して再充填します。PCM がすでに Go のキューにあれば、枯渇を数えてもバッファリング状態に入らずに再開できます。

通常と +250 ms の合成素材は `python .\fixture.py $media --ffmpeg $ffmpeg --tone-amplitude 0.36` で作成できます。これは素材生成用の指定で、アプリの音量設定は変更しません。上のコマンドを直接実行し、再現の切り分けをするときだけ `$env:MYGO_FFMPEG_FIXTURE_TRACE = '1'` を加えます。`offset` と通常素材、GPU と CPU 復号、両画素形式を同じ条件で比較します。CPU 復号では `MYGO_FFMPEG_FIXTURE_GPU_ADAPTER` と `MYGO_FFMPEG_FIXTURE_GPU_PROOF` を環境から取り除きます。性能値を集める回は `MYGO_FFMPEG_FIXTURE_TRACE` も取り除きます。

- `pipe-startup-packet` は各世代の先頭 12 AVI パケットの通過順と、フレーム番号／PCM サンプル数から再構成した時刻です。続く `engine-first-picture`、`ui-first-picture`、`presentation-handoff`、`audio-clock-start` はエンジン、描画、音声の開始を区別します。`queue-wait-picture/audio/controls` は入力キューで待ちが発生した最初の状態です。
- `audio-underrun` と `audio-refill` は各世代の先頭 16 件について、同じ単調時計、メディア位置、WASAPI の残フレームとポーリング間隔、Go の PCM・映像キュー、AVI パイプの読み取り中／配送待ちとその時間を出します。`read` は FFmpeg の出力待ち、パイプ転送、Go の解析と BGRA 処理を含み、GPU 読み戻し単体の計測ではありません。`deliver` は Go 内の有界チャネルへ配送するまでの待ちを示します。枯渇位置が 2 秒の素材セグメント境界に揃うかは、このログで調べます。PCM・映像・URL は記録しません。 [試験に使用した FFmpeg リビジョンの AVI インターリーブ処理](https://github.com/FFmpeg/FFmpeg/blob/1b48158a23/libavformat/mux.c#L886)

### パケット受け取りが止まるケース

`89238d0` の受け取り条件を使った再現テストでは、WASAPI が提出済みの 40 ms を消費した後、次の映像は 60 ms で、映像キューは 4 枚、アプリ内の PCM キューは空、共用チャネルには PCM が 1 件ありました。映像キューが満杯なので共用チャネルを読む分岐が無効になり、音声クロックが停止しているためタイマーも無効でした。閉じるまで自力で再開できませんでした。

回復処理は初回映像待ち、または再生中に PCM が尽きてクロックが止まった場合に共用チャネルを読みます。映像の枠は 4 枚のままで、さらに映像が来たときは先に表示すべき 3 枚を残し、最後の枠を最新映像で更新します。音声が映像より先に終わる素材でも、この方法で AVI の終端と最後の映像まで到達できます。PCM は順序どおり保持します。音声が先行した場合も、従来の最大パケットを含めた上限 113,532 バイトの範囲で初回映像を待てます。PCM の上限を超えた入力は試験プレーヤーでエラーにします。`queue-recovery-packet` の `head` は実際に取り出したパケット種別、`next_video_in` は次の映像と現在のクロックの差です。置き換えた映像は `interleave_video_discarded` に数えます。

実機で自力回復した各 5 回の枯渇には、パイプ読み取り待ち、WASAPI ポーリング間隔、HLS のセグメント境界も関係し得ます。比較では `89238d0` と修正版を通常起動し、同じ 720p60 の通常／+250 ms 素材で、GPU 復号の BGRA・NV12 と CPU 復号の NV12 を各々 5〜15 秒計測します。枯渇ごとの `audio-underrun`、`queue-recovery-packet`、`audio-refill` を照合すると、既に PCM が先頭にあるのか、まだパイプ読み取りが続いているのか、ポーリング間隔が開いたのかを分けられます。表示提出と音声出力の時刻差は同期試験で別に確認します。

## どこでコピーされるか

| 720p60 の映像ペイロード | 1 フレーム | 60 フレーム／秒 |
| --- | ---: | ---: |
| BGRA | 3,686,400 B | 221,184,000 B/s |
| NV12 | 1,382,400 B | 82,944,000 B/s |

D3D11VA の両方式に共通する FFmpeg 7.1.1 の論理コピーは、`hwdownload` 内の復号面からステージングテクスチャへの 1 回、マップした面から CPU フレームへの 1 回、そして rawvideo エンコーダーが CPU フレームからパケットへ詰める 1 回です。BGRA には FFmpeg 側の色変換も加わります。その後 AVI がパケットをパイプに書きます。Go は NV12 を 1 フレーム分のバッファで読み、Y/UV に分ける追加の画素コピーを行いません。BGRA は局所的なチャンネル並べ替え後、RGBA ビットマップへのコピーがあります。NV12 の D3D11 アップロードはフレーム当たり 2 面です。カウンターはアプリが渡したバイト数と API 呼び出しを数えます。FFmpeg 内部のステージング、OS のパイプ、ドライバー内部のコピー回数や GPU 側の変換時間は、これらの数値からは分かりません。 [D3D11VA の転送コード](https://github.com/FFmpeg/FFmpeg/blob/n7.1.1/libavutil/hwcontext_d3d11va.c) · [FFmpeg rawvideo エンコーダー](https://github.com/FFmpeg/FFmpeg/blob/n7.1.1/libavcodec/rawenc.c)

標準 CLI の AVI/stdout を維持する限り CPU 読み戻しは残ります。専用の libav/D3D11 ブリッジは、メモリ内の D3D11 テクスチャを取得する API と、同一アダプターで同期した共有テクスチャを扱うコードが必要です。インストール済みの CLI が libav DLL を公開しない静的ビルドなら、既存 EXE を呼ぶだけでは成立しません。共有ビルドが既にある環境でも、対応する ABI の DLL とブリッジが必要です。今回の方式に依存を追加せず GPU 内だけで搬送できる、という結論にはなりません。 [D3D11 の FFmpeg フレーム](https://github.com/FFmpeg/FFmpeg/blob/n7.1.1/libavutil/hwcontext_d3d11va.h) · [D3D11 共有テクスチャ](https://learn.microsoft.com/windows/win32/api/d3d11_1/nf-d3d11_1-id3d11device1-opensharedresource1)
