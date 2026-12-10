# インストール済み FFmpeg で独自プレーヤーを試す

Windows x64／ARM64 の試験ブランチです。独自プレーヤーの既定は Media Foundation です。選択はプロファイルに保存され、次に開く動画から適用されます。同じ動画の画質変更と再試行には、その動画を開いたときの方式を使います。

1. 設定で「再生プレーヤー」を「独自プレーヤー（試験版）」にします。
2. 「ffmpeg.exe を選択」で既に入っている **ローカルドライブ**の実行ファイルを選びます。同じフォルダーに `ffprobe.exe` が必要です。
3. 「独自プレーヤーの再生方式」で「FFmpeg / WASAPI」を選びます。動画を開くと、独自プレーヤーの上部に選択した方式が出て、初回映像の準備が完了すると「再生方式」の表示になります。実行ファイルの欠落や起動失敗は画面で案内します。
4. 比較時は両方式で「通信量を抑える」または「高画質」を明示的に選びます。FFmpeg 試験版の「自動」は帯域に応じた切替を行わず、最も低い動画・音声トラックを指定します。

FFmpeg CLI と ffprobe は個別の子プロセスです。MyGo に FFmpeg の DLL はリンクせず、試験 ZIP にも含めません。共有版 FFmpeg 自身に必要な DLL があれば、そのインストールの構成に従います。FFmpeg のライセンスは通常 LGPL、構成によって GPL が適用されます。検証に使う Windows 版は配布元とバージョンを記録してください。WASAPI は Windows の標準コンポーネントを使います。 [FFmpeg のライセンス](https://ffmpeg.org/legal.html) · [WASAPI のオーディオクロック](https://learn.microsoft.com/en-us/windows/win32/api/audioclient/nn-audioclient-iaudioclock)

## 合成素材で Windows 実機比較

この試験には実アカウントやネット動画を使いません。GitHub Actions の `MyGo-installed-FFmpeg-fixture-win-x64` に、比較用テスト実行ファイル・素材生成スクリプト・実行ファイルの SHA-256 が入ります。新しい一時フォルダーに解凍し、そこで次を実行します。Python と、手元の libx264 対応 FFmpeg を使います。

```powershell
$ffmpeg = 'C:\path\to\ffmpeg\bin\ffmpeg.exe'
$parent = Join-Path $env:TEMP ('mygo-ffmpeg-fixture-' + [Guid]::NewGuid())
New-Item -ItemType Directory $parent | Out-Null
$env:MYGO_FFMPEG_FIXTURE_DIR = Join-Path $parent 'media'
python .\fixture.py $env:MYGO_FFMPEG_FIXTURE_DIR --ffmpeg $ffmpeg
```

同じ PowerShell で実行します。各ウィンドウを閉じてから次に進んでください。

```powershell
$oldAppData, $oldLocalAppData = $env:APPDATA, $env:LOCALAPPDATA
try {
  $env:APPDATA = $env:LOCALAPPDATA = Join-Path $parent 'isolated-profile'
  New-Item -ItemType Directory $env:APPDATA | Out-Null
  Remove-Item Env:MYGO_FFMPEG_FIXTURE_EXECUTABLE -ErrorAction SilentlyContinue
  .\mygo-ffmpeg-fixture.test.exe '-test.run=^TestFFmpegPlaybackFixture$' '-test.v' '-test.timeout=10m'
  $env:MYGO_FFMPEG_FIXTURE_EXECUTABLE = $ffmpeg
  .\mygo-ffmpeg-fixture.test.exe '-test.run=^TestFFmpegPlaybackFixture$' '-test.v' '-test.timeout=10m'
} finally {
  $env:APPDATA, $env:LOCALAPPDATA = $oldAppData, $oldLocalAppData
  Remove-Item Env:MYGO_FFMPEG_FIXTURE_EXECUTABLE -ErrorAction SilentlyContinue
}
```

音声を意図的に 250 ms 遅らせた素材は、上の比較前に `$env:MYGO_FFMPEG_FIXTURE_SET = 'offset'` を設定すると選べます。比較後は `Remove-Item Env:MYGO_FFMPEG_FIXTURE_SET` で元に戻せます。各方式は同じ低画質（640×360・30 fps）から始まります。高画質では同じ 1280×720・60 fps 素材を使います。

- 初回表示まで、映像・音・弾幕の順と時間を確認します。通常素材では毎秒の白い映像と短い音、遅延素材では白から約 0.25 秒後の音と弾幕が目印です。比較の定量化には同じ機器・画質で映像と音を同時収録します。
- 一時停止中に 4 秒境界の前後を連続してシークし、最後に選んだ位置だけが表示されることを確認します。低→高→低と画質を変え、映像の地色・再生位置・一時停止の維持を確認します。1.5×→1× を試し、音・映像・弾幕が同じ位置から進むことも確認します。
- 末尾まで再生し、再生ボタンで開き直してから閉じます。タスク マネージャーの詳細で比較用 EXE と、コマンドラインまたは親 PID で識別した `ffmpeg.exe`／`ffprobe.exe` の消滅を確認します。CPU 使用時間とメモリはアプリ本体に両子プロセスを加え、同一画質・再生時間で比較します。

## 自動終了・負荷測定

前の NUCBOX 試験では FFmpeg の映像と弾幕を 0:17 まで確認し、閉じる操作の前に 90 秒で試験が打ち切られました。閉じる処理が止まったかを区別するため、対話試験には上記の `-test.timeout=10m` を指定します。

同じ隔離プロファイル・素材を使い、`MYGO_FFMPEG_FIXTURE_QUALITY` に `economy` または `high` を設定します。次のモードを `MYGO_FFMPEG_FIXTURE_MODE` に指定して両方式を同じ条件で別々に起動します。

| モード | 合格条件 |
| --- | --- |
| `end` | 20 秒素材の終端を観測してからウィンドウを閉じ、イベントループ終了、デコーダーワーカー終了、FFmpeg 子プロセス 0、中継の接続拒否を確認 |
| `paused-close` | 2 秒付近で一時停止し、FFmpeg では子プロセスがまだ動いていることを確認してから閉じ、同じ終了確認を実行 |
| `measure` | シーク・画質変更をせず、再生位置 5〜15 秒の範囲で同じプロセスツリーを測定し、閉じて終了確認を実行 |

`stage=playback-ended`、`stage=close-requested`、`stage=close-entered`、`stage=window-closed`、`stage=app-run-returned`、`stage=cleanup-confirmed` を順に確認します。対話試験では `close-requested` は出ず、閉じるイベントから記録されます。打ち切り時は、最後に到達した段階を控えてください。

- 負荷は低画質と高画質を別々に比較し、同じ画質、ウィンドウサイズ、弾幕・音量・速度 1×、モニター、電源モードで各方式を交互に数回実行します。`measure` が出す CPU 秒は同区間のアプリと子孫のカーネル＋ユーザー CPU 時間です。メモリはワーキングセットの合計のサンプル最大値で、共有ページの重複があり得ます。短命の ffprobe は再生開始前のため、定常区間の外です。
- GPU を測る場合は、Windows Performance Recorder の「GPU activity」を同じ条件で各回記録し、Windows Performance Analyzer で `stage=measurement-start` と `stage=measurement-end` の UTC に挟まれた区間を選びます。試験 EXE と子孫に絞り、3D／Copy／Video Decode をエンジン別に比較します。GPU ドライバーが取得できない環境では欠測扱いにします。 [WPR の記録プロファイル](https://learn.microsoft.com/windows-hardware/test/wpt/built-in-recording-profiles)
- 音声付きの通常・250 ms 遅延素材を同じ音声出力と同じ表示で撮影・録音します。白いフラッシュからビープまでの差と、弾幕の表示時刻を、再生開始直後と終盤、シーク直後で比較します。CI の無音試験では実音声と映像の同期を判定できません。
- 長尺版は新規の素材フォルダーに `python .\fixture.py $env:MYGO_FFMPEG_FIXTURE_DIR --ffmpeg $ffmpeg --long` で作り、`$env:MYGO_FFMPEG_FIXTURE_SET = 'long'` を指定します。両方式で 176.75 秒と 177.25 秒の前後に移動し、177 秒で色が切り替わる境界、確定位置、映像の再開までの時間、音声・弾幕を比べます。長尺の `end` も使えます。20 秒素材に戻すときは `MYGO_FFMPEG_FIXTURE_SET` を解除します。

Windows CI は Gyan の FFmpeg 8.0 をハッシュで固定し、ランナーの一時フォルダーでだけ使います。実機の n7.1.1 系とは別の構成です。動画のみの VOD を使うウィンドウ終了試験、合成音声を含むデコード試験、既定の WASAPI エンドポイントが存在するときは無音バッファのクロック試験を行います。 [CI で使用する FFmpeg ビルド](https://github.com/GyanD/codexffmpeg/releases/tag/8.0)

## 測定の範囲

Go のパイプでは BGRA 固定フレームレート＋48 kHz ステレオ PCM の AVI を読み、WASAPI の再生位置から表示するフレームを選びます。AVI に元の PTS は残りません。4 枚の映像キューと固定容量の音声・パイプキューがあり、ゼロコピーではありません。1080p・30 fps の BGRA は約 249 MB/s（10 進）です。長尺 HLS のシークでは先頭からデコードして出力を絞るので、時間と通信量が増えます。高速シークは従来の試験で時刻がずれたため、この枝の範囲外です。

FFmpeg 7.1.5 の Linux 試験では、合成の映像・音声別トラック fMP4 HLS を使いました。初回映像前は模擬の音声が開始されず、連続シーク中に以前の映像を消し、閉じた後に子プロセスを回収できました。指定の 250 ms の音声遅延は、AVI パイプ上で最初から再生したとき 250.35 ms、1.75 秒からシークしてセグメント境界を越えたとき 233.69 ms でした。実際の WASAPI 出力・Windows 上の映像表示・MF との負荷差・実配信互換性はこの測定値に含みません。

試験対象は VOD HLS です。認証済みの配信 URL と Cookie は MyGo の中継内に留まり、子プロセスには有効期間が再生中に限られるローカル URL を渡します。未対応のプレイリストやデコーダーはエラー表示になります。 [旧 FFmpeg/WASAPI 実験](https://github.com/sh4869221b/niconico-desktop-mygo/commit/ad0b62cf6f2f411e2b119e33e9965cc924c24ccb)

## 880 Hz と白フラッシュの時刻を測る試験ビルド

MyGo の実験用ビルド `mygo_measure58,mygo_avsync_fixture` の専用モードです。配布用 EXE と通常の比較計測は従来のままです。Windows のプロセスループバックが対応する環境と既定の音声出力を使い、比較には生成した合成素材だけを開きます。 [既存 V 試験のプロセス限定手法](https://github.com/sh4869221b/niconico-desktop-v/blob/385a39b32a0bcb0e1921fd28f48a2b4b377c28c0/tests/standard_vod/windows_process_audio.cpp) · [WASAPI の時刻仕様](https://learn.microsoft.com/windows/win32/api/audioclient/nf-audioclient-iaudiocaptureclient-getbuffer)

Actions の `MyGo-FFmpeg-AVSync-fixture-win-x64` を新しいフォルダーに展開します。EXE 2 本と素材スクリプトの SHA-256 が同梱されます。上記の隔離プロファイルを使い、その PowerShell で比較します。

```powershell
$env:MYGO_FFMPEG_FIXTURE_AUDIO_PROBE = (Resolve-Path .\mygo-process-tone.exe).Path
$env:MYGO_FFMPEG_FIXTURE_MODE = 'avsync'
$env:MYGO_FFMPEG_FIXTURE_QUALITY = 'high'
$testArgs = @('-test.run=^TestFFmpegPlaybackFixture$', '-test.v', '-test.timeout=5m')
foreach ($set in @('', 'offset', 'long')) {
  if ($set) {
    $env:MYGO_FFMPEG_FIXTURE_SET = $set
  } else {
    Remove-Item Env:MYGO_FFMPEG_FIXTURE_SET -ErrorAction SilentlyContinue
  }
  Remove-Item Env:MYGO_FFMPEG_FIXTURE_EXECUTABLE -ErrorAction SilentlyContinue
  & .\mygo-avsync-fixture.test.exe @testArgs
  if ($LASTEXITCODE) { Write-Warning "MF: $set exit $LASTEXITCODE" }
  $env:MYGO_FFMPEG_FIXTURE_EXECUTABLE = $ffmpeg
  & .\mygo-avsync-fixture.test.exe @testArgs
  if ($LASTEXITCODE) { Write-Warning "FFmpeg: $set exit $LASTEXITCODE" }
}
```

通常／`offset` は約 10.6 秒で自動終了します。`long` は再生開始後に 176.75 秒へシークし、177 秒のセグメント境界を越えて完走します。 `long` の素材は `--long` を使って先に生成します。閉じた後は従来どおりイベントループ・デコードワーカー・子プロセス・中継の終了を確認し、追加で音声プローブの回収を確認します。

- `av-frame-submit` は動画の画素から白を確認し、その画像を含む非遮蔽シーンをレンダラーに渡す時の QPC です。GPU の Present 完了や物理画面の発光時刻は測りません。特に MF では画素読み戻しが処理に影響するため、`readback_ms` を併記します。負荷計測の `measure` とは別に実行します。
- `av-tone-onset` は WASAPI の対象プロセスツリー限定キャプチャで、パケット先頭の QPC とサンプル位置から求めます。10 ms 窓 2 個で 880 Hz を確認し、最初の窓の時刻を採用します。画面、PCM、全システム音声、マイク音声は保存・記録しません。出力は時刻とカウントだけです。
- `av-pair` の `tone_minus_submit_ms` は同じ QPC 時間軸での音声開始マイナス画像提出です。通常と長尺の目安は 0 ms、遅延素材は 250 ms です。±450 ms の範囲で双方の候補が一意な組だけを報告します。`long` はシーク後だけを集計します。未対応の出力、無効時刻、記録落ち、対応付けできない結果は、同期成功として扱いません。OS と表示機器を含む絶対遅延を測る場合は、別途ハードウェア計測が必要です。
