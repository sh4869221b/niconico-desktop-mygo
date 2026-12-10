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
  .\mygo-ffmpeg-fixture.test.exe -test.run '^TestFFmpegPlaybackFixture$' -test.v
  $env:MYGO_FFMPEG_FIXTURE_EXECUTABLE = $ffmpeg
  .\mygo-ffmpeg-fixture.test.exe -test.run '^TestFFmpegPlaybackFixture$' -test.v
} finally {
  $env:APPDATA, $env:LOCALAPPDATA = $oldAppData, $oldLocalAppData
  Remove-Item Env:MYGO_FFMPEG_FIXTURE_EXECUTABLE -ErrorAction SilentlyContinue
}
```

音声を意図的に 250 ms 遅らせた素材は、上の比較前に `$env:MYGO_FFMPEG_FIXTURE_SET = 'offset'` を設定すると選べます。比較後は `Remove-Item Env:MYGO_FFMPEG_FIXTURE_SET` で元に戻せます。各方式は同じ低画質（640×360・30 fps）から始まります。高画質では同じ 1280×720・60 fps 素材を使います。

- 初回表示まで、映像・音・弾幕の順と時間を確認します。通常素材では毎秒の白い映像と短い音、遅延素材では白から約 0.25 秒後の音と弾幕が目印です。比較の定量化には同じ機器・画質で映像と音を同時収録します。
- 一時停止中に 4 秒境界の前後を連続してシークし、最後に選んだ位置だけが表示されることを確認します。低→高→低と画質を変え、映像の地色・再生位置・一時停止の維持を確認します。1.5×→1× を試し、音・映像・弾幕が同じ位置から進むことも確認します。
- 末尾まで再生し、再生ボタンで開き直してから閉じます。タスク マネージャーの詳細で比較用 EXE と、コマンドラインまたは親 PID で識別した `ffmpeg.exe`／`ffprobe.exe` の消滅を確認します。CPU 使用時間とメモリはアプリ本体に両子プロセスを加え、同一画質・再生時間で比較します。

## 測定の範囲

Go のパイプでは BGRA 固定フレームレート＋48 kHz ステレオ PCM の AVI を読み、WASAPI の再生位置から表示するフレームを選びます。AVI に元の PTS は残りません。4 枚の映像キューと固定容量の音声・パイプキューがあり、ゼロコピーではありません。1080p・30 fps の BGRA は約 249 MB/s（10 進）です。長尺 HLS のシークでは先頭からデコードして出力を絞るので、時間と通信量が増えます。高速シークは従来の試験で時刻がずれたため、この枝の範囲外です。

FFmpeg 7.1.5 の Linux 試験では、合成の映像・音声別トラック fMP4 HLS を使いました。初回映像前は模擬の音声が開始されず、連続シーク中に以前の映像を消し、閉じた後に子プロセスを回収できました。指定の 250 ms の音声遅延は、AVI パイプ上で最初から再生したとき 250.35 ms、1.75 秒からシークしてセグメント境界を越えたとき 233.69 ms でした。実際の WASAPI 出力・Windows 上の映像表示・MF との負荷差・実配信互換性はこの測定値に含みません。

試験対象は VOD HLS です。認証済みの配信 URL と Cookie は MyGo の中継内に留まり、子プロセスには有効期間が再生中に限られるローカル URL を渡します。未対応のプレイリストやデコーダーはエラー表示になります。 [旧 FFmpeg/WASAPI 実験](https://github.com/sh4869221b/niconico-desktop-mygo/commit/ad0b62cf6f2f411e2b119e33e9965cc924c24ccb)
