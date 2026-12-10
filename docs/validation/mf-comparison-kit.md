# 標準 MF と独立 Frame Server の起動比較キット

Windows x64 用の同じ診断 EXE を全試行で使用する。`baseline` は標準 Media Foundation と D3D11 共有テクスチャ、`independent` は専用スレッドの Frame Server。`BUILD.txt` にビルドしたコミット、`SHA256SUMS.txt` に EXE・合成素材・試験スクリプトなど同梱ファイルの SHA-256 が入っている。GitHub Actions 上のキットの保管は7日間。`KIT-SHA256.txt` は展開前の ZIP の照合に使う。[Actions 成果物のダウンロード](https://docs.github.com/en/actions/how-tos/manage-workflow-runs/download-workflow-artifacts)

## 実機で試す

ZIP と `KIT-SHA256.txt` を同じフォルダーに置く。Windows PowerShell と Python 3.10 以降を使う。キットが用意するループバック配信と一時プロファイルで、認証なしの合成素材を開く。

```powershell
$zip = 'MyGo-MF-comparison-win-x64.zip'
$expected = ((Get-Content KIT-SHA256.txt) -split '\s+')[0]
if ((Get-FileHash $zip -Algorithm SHA256).Hash -ine $expected) { throw 'ZIP SHA-256 mismatch' }
Expand-Archive $zip -DestinationPath mf-kit
python -B .\mf-kit\mf_compare_kit.py verify .\mf-kit
if ($LASTEXITCODE) { throw 'Kit verification failed' }
python -B .\mf-kit\mf_compare_kit.py run .\mf-kit --repeat 2 | Set-Content -Encoding utf8 .\mf-comparison.jsonl
if ($LASTEXITCODE) { throw 'Matrix runner failed' }
```

通常・音声 +250 ms、標準・分離、初回読戻しオフ・オンの8条件を各2回、新しいプロセスで実施する。2巡目は順序を反転する。窓を前面に置き、手で再生位置や画質を変えずに試行の切り替わりを待つ。オフでは試験用の強制読戻しを省く。オンでは最初に取得できた画像の `RGBA` を描画前に1回要求する。通常の描画経路が必要とした読戻しは両方で集計する。

初版 `98860f0` では分離方式の試験プローブも、CPU 描画用の `Picture.RGBA` を使用していた。この呼び出しでワーカーが後続フレームにも画素を用意する状態になり、NUCBOX の読戻しオンでは通常／+250 ms とも各601件を観測した。修正版の試験プローブは、提示中の画像の読戻しだけをワーカーに1件依頼する。分離方式では CPU 描画やキャプチャが `Picture.RGBA` を使うと、従来どおり後続フレームの画素も用意される。シーク・開始位置の更新・終了は未処理のプローブを破棄する。実行を始めた読戻しはワーカーで完了できるが、その画素は描画側に渡さない。

製品と同じ20秒の初回映像期限を使う。初回成功後は通常 UI の再生位置が10.0秒に達すると閉じる。`status: reached_10s` は同じ試行で 720p の初回表示、共有 BGRA の受領、10.0秒への到達、エンジン終了まで確認できた場合に付く。`incomplete` と `process_timeout` は比較結果として残る。Python の終了コードはキット検証・試行の実行自体を示す。各試行の合否は JSONL の `status` を読む。

| 観測 | 読み方 |
|---|---|
| `first_picture_us` と `first_readback_request_us` がともにない | 最初の映像を取得する前で停止。`startup` の `capture_candidate`、`capture_incomplete`、時計観測で絞る。 |
| 画像取得後に `first_probe_us` がある | 強制読戻しは呼ばれた。CPU 描画やキャプチャのない試行ではオフで `readback_requests`・`staging_copies`・`readback_rgba` が各0、オンで読戻し成功時に各1を期待する。`first_staging_copy_us` と `first_readback_rgba_us` でコピーの実行を確認する。分離方式では `probe_rgba` は偽で、`probe_duration_us` はワーカーへの依頼に要した時間を示す。 |
| `first_shared_view_us`、`startup_released_us` がある | 描画側の共有面取得を経て、初回表示の条件を通過した。`reached_10s` と `closed` は別の観測。 |

保存する JSONL は対象テストの PID、エンジン別の集計、合成素材の条件と実行結果だけ。GPU システム全体の採取、画面・音声キャプチャ、アカウント情報、子プロセスの生ログ保存は行わない。この試験の D3D11 共有面受領は描画経路の観測。復号の確認が必要な場合は、対象テストの PID とエンジンに照合できた復号器・Video Decode の集計を試行ごとに別途扱い、対応の根拠が欠ける場合は未確認とする。CI の実 GPU 復号、Windows の音声出力経路（WASAPI）、聴感、シーク後の同期は、このキットの自動判定の対象外。

## 合成入力を再生成する

配布キットには生成済みの HLS が同梱される。再生成は別フォルダーで行う。CI は FFmpeg 8.0 の SHA-256 を確認して使い、FFmpeg 自体は同梱しない。素材の元は FFmpeg の単色画像・白フラッシュと合成 880 Hz 音。H.264 1280×720/60 と AAC 48 kHz をそれぞれ1回エンコードし、両条件に同じパケット列を入れる。`ffprobe` で音声と映像の開始 PTS 差を比較し、差分が250 msで、映像・音声パケットの SHA-256 が条件間で同じことを検証する。AAC の初期パケットの時刻にはエンコーダーの遅延が反映されるため、`fixture.json` は各開始差とその差分を記録する。

```powershell
python -B .\mf-kit\mf_compare_fixture.py .\new-media --ffmpeg ffmpeg.exe --ffprobe ffprobe.exe
```

#199 試作では同じ NUCBOX の +250 ms 素材で標準 MF が2/2回、D3D11共有面を受け取り10.0秒に到達した。#198 の通常素材では初回映像タイムアウトが2回あった。当時はビルド、素材、読戻しの条件も異なる。今回の同一キットで因子を揃えて比較するまで、報告差から原因は決められない。
