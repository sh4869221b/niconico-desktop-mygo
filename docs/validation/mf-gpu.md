# Media Foundation の GPU 復号と描画経路を比較する

`baseline` は通常の Media Foundation と同じデバイス選択、UI スレッドと共有テクスチャを使う。`independent` は `b23675e0` の専用 MTA ワーカーを使う。比較にはタグ付きの `TestFrameServerNativePlayer` を使う。どちらも製品の `drawPlayer`、初回表示判定、シークと終了を通る。設定ファイルは試験用の一時ファイルで、弾幕は合成データを使う。

以前の 720p60 合成素材では標準方式で Windows の Video Decode が約 12.5% と報告されている。その測定値から選択された復号器や CPU コピーの有無は分からない。分離方式には初回映像のタイムアウト実績があり、この手順では初回映像、復号、通常シーク、音声を個別に照合する。

## 同じ素材を使う

Go 1.27.4、FFmpeg（libx264 と AAC）、Python 3.10 以降を使う。試験端末には Windows SDK の MFTrace と、GPU エンジンをプロセスとアダプターに照合できる既存の Windows Performance Toolkit 環境が必要。追加の製品依存はない。MyGo は MIT、Media Foundation と D3D11/DXGI は Windows API。FFmpeg と生成素材はローカルの試験用。libx264 を含む FFmpeg ビルドのライセンスは配布元を参照する。[FFmpeg のライセンス](https://ffmpeg.org/legal.html)

リポジトリのルートから、空の試験用ディレクトリを作り合成 HLS を生成する。通常比較では高画質の同じプレイリストを使う。360p 素材は画質変更の回帰確認用。

```powershell
$fixture = Join-Path $env:TEMP ('mygo-mf-gpu-' + [guid]::NewGuid())
New-Item -ItemType Directory -Path $fixture | Out-Null
Push-Location $fixture
try {
    $presets = @(@{ Name='high'; Size='1280x720'; Rate='4M' }, @{ Name='low'; Size='640x360'; Rate='1M' })
    foreach ($preset in $presets) {
        $name = $preset.Name
        New-Item -ItemType Directory $name | Out-Null
        ffmpeg -hide_banner -loglevel error -n -f lavfi -i "testsrc2=size=$($preset.Size):rate=60" -f lavfi -i 'sine=frequency=440:sample_rate=48000' -t 90 -c:v libx264 -preset ultrafast -b:v $preset.Rate -g 120 -sc_threshold 0 -pix_fmt yuv420p -c:a aac -b:a 96k -f hls -hls_time 2 -hls_playlist_type vod -hls_segment_filename "$name/seg%03d.ts" "$name/index.m3u8"
        if ($LASTEXITCODE) { throw "synthetic HLS generation failed for $name" }
    }
    ffprobe -v error -show_entries stream=codec_name,width,height,r_frame_rate,sample_rate -of json high/seg000.ts
} finally {
    Pop-Location
}
# この PowerShell でサーバーを起動。別の PowerShell で下記の試験を進める。
python tools/issue58/hls_server.py $fixture --port 8765 --log (Join-Path $fixture 'local-hls.jsonl')
```

プレイヤーをビルドし、短いスタートアップ確認と本計測を分けて実行する。`observe` は通常のデバイス選択を維持する。`required` は動画機能付きのハードウェア D3D11 デバイスの作成を要求する。MF 本体の復号経路は後述の照合で判定する。

```powershell
$env:CGO_ENABLED = '0'
go test -mod=readonly -tags mygo_frameserver -run '^TestFrameServer' github.com/egoist/mygo/ui/video
if ($LASTEXITCODE) { throw 'Frame Server regression test failed' }
go test -mod=readonly -tags mygo_frameserver -run '^TestStartVideoReadbackProbe$' github.com/egoist/mygo/internal/scene
if ($LASTEXITCODE) { throw 'Startup readback regression test failed' }
$exe = Join-Path $env:TEMP 'mygo-mf-gpu.test.exe'
go test -mod=readonly -tags mygo_frameserver -c -o $exe .
if ($LASTEXITCODE) { throw 'Native player build failed' }
$env:MYGO_FRAME_LOW_URL  = 'http://127.0.0.1:8765/low/index.m3u8'
$env:MYGO_FRAME_HIGH_URL = 'http://127.0.0.1:8765/high/index.m3u8'
$env:MYGO_FRAME_DELAY_MS = '0'
Remove-Item Env:MYGO_FRAME_GPU_PROBE -ErrorAction SilentlyContinue
$env:MYGO_FRAME_GPU = 'observe'
$env:MYGO_FRAME_STARTUP_ONLY = '1'
foreach ($mode in @('baseline', 'independent')) {
    $env:MYGO_FRAME_SERVER = $mode
    & $exe '-test.run=^TestFrameServerNativePlayer$' -test.v -test.timeout=45s
    if ($LASTEXITCODE) { Write-Warning "$mode startup failed" }
}
Remove-Item Env:MYGO_FRAME_STARTUP_ONLY -ErrorAction SilentlyContinue
```

## 復号の証拠を取る

1. `required` にして、各方式を別プロセス・同じ高画質素材・同じ試行順で実行する。非遮蔽のまま数秒再生し、前方にシークして数秒再生したら窓を閉じる。F8 を押すと合成素材上の位置と停止状態を集計できる。計測中は1本のストリームを使い、画質変更確認は別の `observe` 試行にする。`mf-gpu start` の比較用乱数と PID を照合し、同じ試行の証拠を使う。
2. MFTrace を起動時から取得し、H.264 を入力し `ProcessOutput` を行った実際の映像デコーダーの CLSID を確認する。接続済みのデコーダーと実行が確認できる MFT を対応づける。`CoCreateInstance` 単体や `MFT_MESSAGE_SET_D3D_MANAGER` は選択・実行・ハードウェア復号の証拠として不足する。`IMFMediaEngineEx::GetStatistics` からデコーダー識別子は取得できない。[MFTrace](https://learn.microsoft.com/windows/win32/medfound/using-mftrace) · [Media Engine の統計](https://learn.microsoft.com/windows/win32/api/mfmediaengine/ne-mfmediaengine-mf_media_engine_statistic)
3. 同じ実行の GPUView/ETW で、通常再生とシーク後を別の区間として、映像デコーダーの Video Decode/DXVA 作業をプロセス・アダプター・デコーダーの活動時間に照合する。`mf_device.luid` を照合用に使う。単なる D3D11 テクスチャ、3D・コピーエンジン、システム全体の使用率、少数のサンプルから残りの区間のハードウェア復号を判定しない。ソフト経路が分かる場合は、その経路が出力した件数を別に数える。区間をカバーできず経路変更やソフト出力の有無を確認できない場合は `complete: false`。同じ CLSID が GPU と CPU の両経路を使いうる。検証端末で承認済みのローカルトレース機構を使い、結果の共有は集計値だけにする。[GPUView のトレース](https://learn.microsoft.com/windows-hardware/drivers/display/generating-a-trace-for-gpuview) · [Windows の GPU エンジン](https://devblogs.microsoft.com/directx/gpus-in-the-task-manager/)

例えば GPUView 用の収集の間に次のように起動する。GUI のテスト終了コードはプレイヤーの起動成否を示す。GPU 必須の判定は次の照合コマンドで行う。トレースと試験出力はローカルの一時領域に置く。

```powershell
$mode = 'baseline' # 同じ手順を independent でも実行
$env:MYGO_FRAME_SERVER = $mode
$env:MYGO_FRAME_GPU = 'required'
$local = Join-Path $env:TEMP ('mygo-mf-measure-' + [guid]::NewGuid())
New-Item -ItemType Directory $local | Out-Null
mftrace.exe -o (Join-Path $local 'mftrace.log') $exe '-test.run=^TestFrameServerNativePlayer$' -test.v -test.timeout=75s |
    Tee-Object -FilePath (Join-Path $local 'player.txt')
$summary = Select-String -Path (Join-Path $local 'player.txt') -Pattern '^mf-gpu summary ' | Select-Object -Last 1
if (!$summary) { throw 'No app aggregate; GPU-required trial did not pass' }
$summary.Line.Substring('mf-gpu summary '.Length) | Set-Content -Encoding utf8 (Join-Path $local 'app.json')
```

`windows.json` は MFTrace と GPUView を照合した担当者が作る集計。以下の値は形式説明用で、測定結果ではない。`video_decode_submissions` は映像デコードに照合できた投入件数、`software_outputs` は実際に確認したソフト出力件数。未確認には `complete: false` を使い、0 件で置き換えて合格させない。Windows の集計はエンジン ID ごとに作る。`luid` は `0x<上位8桁>_0x<下位8桁>`。

```json
{
  "run": "value from mf-gpu start",
  "pid": 1234,
  "mode": "baseline",
  "engines": {
    "1": {
      "playback": {"complete": false, "decoder_clsid": "", "luid": "", "video_decode_submissions": 0, "software_outputs": 0},
      "after_seek": {"complete": false, "decoder_clsid": "", "luid": "", "video_decode_submissions": 0, "software_outputs": 0}
    }
  }
}
```

```powershell
python tools/issue58/mf_gpu_evidence.py (Join-Path $local 'app.json') (Join-Path $local 'windows.json')
```

`gpu_required: pass` は、通常 UI の初回画像、各エンジンの描画入力と終了、両区間での同じ試行・アダプターに対するハードウェア復号の証拠が揃った場合に出る。WARP、ソフトウェア復号、途中のソフトウェアへの切替、対応するトレースの欠落は失敗。判定はレビュー済み集計の照合で、ETL の自動解析は行わない。

| アプリの集計／判定 | 読み方 |
|---|---|
| `mf_device` / `renderer_adapter` | MF に渡したデバイスと描画側デバイスを別々に記録。Vendor/Device ID、LUID、WARP の別を確認する。 |
| `shared_views`, `shared_misses` | D3D11 が共有 BGRA をビューとして受け取った／受け取れなかった回数。同じメディアフレームを複数回描くことがある。 |
| `readback_requests`, `staging_copies`, `readback_rgba`, `raster_rgba_views` | CPU 読戻しの要求、ステージングコピー投入、CPU メモリで RGBA を得た回数、CPU ラスターが RGBA を使った回数。コピーだけの失敗や描画外の読戻しも区別できる。 |
| `gpu_display_only` | ソフト復号を確認し、描画はハードウェア D3D11 で共有 BGRA を受け取った。GPU 必須では失敗。 |
| `cpu_rgba_from_readback` と `decode: hardware` | ハードウェア復号のあと CPU へ戻り、描画側が RGBA を利用した。共有 BGRA も利用した場合は `shared_bgra_and_cpu_rgba`。 |
| `gpu_shared_bgra_no_app_cpu_copy` | ハードウェア復号を確認し、アプリの描画は共有 BGRA を受け取り、アプリ内ステージングコピーは観測されなかった。MF／ドライバー内部のコピーや動画処理の有無はこのカウンタの観測範囲外。 |

別の通常 `observe` 試行で前進・後退シーク、停止中シークと再開を行う。マークと画面を照合し、表示が目標へ着地してから時計が進むこと、音が続くこと、弾幕が表示されることを別々に記録する。画質切替もこの試行で行う。ウィンドウを閉じてエンジンの終了集計を確認する。`FrameServer` の先行時計が出た場合は従来の `startup.capture_incomplete` の分類を使う。[従来の初回表示回帰手順](frame-server-startup.md)

## #198 の QPC 用読戻しと開始準備を切り分ける

`bc3329f` の合成試験で通常素材の MF は報告された2回とも初回映像までの約20秒で失敗し、+250 ms 素材では初回の映像と音声が出た。約20秒の失敗は QPC 試験も従来の素材も起きている。#198 の `inspectFixtureAVFrame` は `Frame` が変更済みの画像を返してから `pic.RGBA` を呼び、描画前にフラッシュかどうかを調べる。この呼び出し順なら、初回 `Frame` が画像を返す前にこのタップが読戻しを始める経路はない。画像取得後に読戻しが描画や初回表示完了を遅らせるかは別の測定が必要。#198 の当該試行ではその順序を確認できていない。 [計測タップ](https://github.com/sh4869221b/niconico-desktop-mygo/blob/bc3329f527bda9f49f0ea69ca086807e7d1f5411/dependencies/mygo/ui/fixture_avsync_windows.go)

同一素材・同一方式で `observe` を使い、`MYGO_FRAME_GPU_PROBE` 未設定と `first-readback` を交互に試す。通常素材から始め、用意済みなら同じ合成 +250 ms 素材でも繰り返す。起動専用フラグは外し、映像が出るか通常の20秒期限に達したら閉じる。`first-readback` は最初に返された準備画像の `RGBA` を描画前に1回だけ呼ぶ。分離方式は読戻しをワーカーに要求して初回の呼び出しが即座に空を返す場合がある。`probe_rgba`、ステージングコピーと RGBA の件数で別々に確認する。この試行は #198 の1画像目の呼び出し位置を模擬する。周期サンプリングや QPC 音声捕捉は別条件として扱う。

```powershell
$env:MYGO_FRAME_GPU = 'observe'
$env:MYGO_FRAME_SERVER = 'baseline' # independent でも繰り返す
Remove-Item Env:MYGO_FRAME_GPU_PROBE -ErrorAction SilentlyContinue
& $exe '-test.run=^TestFrameServerNativePlayer$' -test.v -test.timeout=45s
$env:MYGO_FRAME_GPU_PROBE = 'first-readback'
& $exe '-test.run=^TestFrameServerNativePlayer$' -test.v -test.timeout=45s
Remove-Item Env:MYGO_FRAME_GPU_PROBE -ErrorAction SilentlyContinue
```

各エンジンは D3D11 デバイスの作成開始からの最初の経過時間を µs で記録する。時刻がない段階は未観測。

| 観測順序 | 切り分け |
|---|---|
| `first_picture_us` と `first_readback_request_us` がともにない | 初回画像以前で停止。`startup` の COM／MF、`capture_candidate`、時計・PTS、転送集計で区間を絞る。 |
| `first_picture_us` → `first_probe_us`／`first_readback_request_us`／`first_staging_copy_us` | 画像取得後に読戻しへ進んだ。`probe_duration_us` と `first_readback_rgba_us` で同期処理・ワーカーの完了を追う。 |
| `first_picture_us` → `first_shared_view_us` → `startup_released_us` | アプリの描画が共有面を受け取って初回表示のハンドシェークが完了した。音声の開始とシーク後の同期は別に確認する。 |

再生・時計を判定する既存条件と20秒期限は同じ。合成判定器の試験は `python -m unittest discover -s tools/issue58 -p test_mf_gpu_evidence.py`。Windows クロスビルドと合成判定器の成功から、実機の復号や #198 の原因は判定できない。
