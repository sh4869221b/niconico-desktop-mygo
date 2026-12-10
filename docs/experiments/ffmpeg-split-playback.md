# MyGo FFmpeg 分離 PCM 試験

#200 の共用 AVI から派生した試験用です。既存のネイティブプレイヤー、D3D11 描画、WASAPI に、明示選択した場合だけ映像 AVI と PCM の別パイプを接続します。通常版の Media Foundation と、従来の FFmpeg 試験の共用 AVI が既定です。入力は同じ合成 H.264/AAC のループバック HLS です。

## 比較

既存の FFmpeg 実体の絶対パスを指定します。同じフォルダーの FFprobe を使用します。用意済みの合成 `offset/high` と `offset/economy` が入るフォルダーを指定してください。合成素材を新しく作るときは、インストール済み FFmpeg で同梱の `fixture.py` を直接実行できます。

```powershell
python .\fixture.py $media --ffmpeg $ffmpeg --tone-amplitude 0.36
& .\Run-MyGoSplitComparison.ps1 -FFmpeg $ffmpeg -FixtureDir $media -Adapter 0
```

圧縮素材、画質、D3D11 アダプター、画素形式、音声端末を揃え、各試行の再生位置 5〜15 秒を比較します。表示可能なウィンドウを使います。`-Lifecycle` を加えると、一時停止シークからの再開、画質切替からの再開、完走、二子プロセスと中継の回収も確認します。`-Pixels bgra` や `-Cpu` は独立した対照です。`-SimulatedAudio` は PCM を同じプレイヤーのクロックで処理する CI 用で、通常の比較は実 WASAPI を使います。アプリのプロファイルは各実行に用意した一時フォルダーを使います。

`stage=transport-start/end` の差分で `pipe_pcm_frames`、`audio_submitted_frames`、`audio_underruns`、`buffering_starts`、`hls_media_segments`、映像アップロードと置き換えを比較します。`audio_submitted_frames` は端末に受理されたフレーム数です。スピーカーの発音や物理画面との同期を測るには別の A/V 計測が必要です。`stage=measurement-end` は Windows のプロセスツリー CPU 時間とワーキングセットです。診断の `split-start` と `split-children-reaped` で各起動・回収を追えます。

## 時刻と終了

FFprobe で両トラックの共通開始時刻を取得し、両子プロセスに同じ `-copyts` と入力オフセットを渡します。音声は 20 ms ごとのチャンクを 2 個まで待たせ、プレイヤー側は 250 ms の既存上限と 1 チャンク分の範囲で受けます。映像のプレイヤー側キューは従来の 4 枚です。先着した PCM は最初の映像が表示されるまで出力せず、その後は従来どおり音声時計を使います。映像が遅れた場合に音声パイプを塞がず、描画は音声時刻に対応するフレームを選びます。PCM が先に終わる場合は残りの映像を従来の映像時計で再生します。

シークや速度変更では旧世代の両子プロセスが終わるまで新世代を開始しません。画質切替では別プレイヤーへの置換を使い、試験内のゲートが旧読取プロセスの終了を待ちます。片側の失敗ではもう一方をキャンセルします。配信の時刻不連続を持つ実動画は試験の対象外です。

両子プロセスは同じ中継と URI 対応表を使います。中継は Range を転送し、応答ごとに上流からストリーミングするため、別々にデマルチプレクスする子のメディア取得は重複します。比較ログで取得数を記録し、この枝では応答キャッシュの変更を行っていません。

## 映像提示と音声の同期

Windows x64 の試験 ZIP を展開し、対象ウィンドウを表示したまま実行します。試験プローブには Windows のプロセス別ループバックが使える環境が必要です。再生端末・モニターのリフレッシュレート・音量・バックグラウンド負荷を揃え、順序の影響を見る場合は同じコマンドに `-SplitFirst` を追加します。

~~~powershell
python .\fixture.py $media --ffmpeg $ffmpeg --tone-amplitude 0.36
& .\Run-MyGoSplitComparison.ps1 -FFmpeg $ffmpeg -FixtureDir $media -Adapter 0 -Plan AVSyncShort

python .\fixture.py $media --ffmpeg $ffmpeg --tone-amplitude 0.36 --avsync-long
& .\Run-MyGoSplitComparison.ps1 -FFmpeg $ffmpeg -FixtureDir $media -Adapter 0 -Plan AVSyncLong
~~~

各プランは同じ 720p60 の圧縮素材を共用・分離で再生します。短尺は各 20 秒、長尺は各 180 秒です。両方に音声の仕込みが 0 ms と +250 ms の条件があります。長尺は 150〜165 秒を連続再生し、170 秒到達後に一時停止して 176.750 秒へシークします。その後は旧 FFmpeg の回収、新しい静止画、再開、終端を確認します。`-Transport Joint` または `-Transport Split` で一方のみ、`-OffsetOnly` で +250 ms のみ実行できます。

- 映像は、対象ウィンドウの NV12 画像が描画されたときの実際の DXGI `Present` / `Present1` を QPC で挟みます。成功が返った新しい画像だけを数え、白フラッシュは既存の輝度面の 5 点から識別します。画面や画素を保存しません。
- 音声は試験プロセスとその子だけを対象に、WASAPI の波形から 880 Hz の立ち上がりを検出します。親 PID と試験実行ファイル名を照合し、システム全体やマイクへの切替はありません。音声はメモリ内で検出に使い、ログには時刻と件数だけを出します。DAC やスピーカーの発音は測りません。
- `av-pair` の符号は **音声 − 映像** です。+250 ms は音声が後の素材で、`residual_ms` はその仕込みを引いた値です。DXGI 呼び出しの中点を代表値とし、呼び出し開始・終了から計算した差の範囲も表示します。音声検出は 10 ms 窓で、動画は約 16.7 ms ごとにフラッシュを観測できます。さらに DXGI 受理から DWM 合成・パネル表示までの遅れはこのキットの範囲外です。対応付けは仕込みの値を中心に ±450 ms の範囲です。マーカーは 1 秒周期のため、周期の整数倍のずれを判別できません。この範囲で残差の合否しきい値は設けず、一意に対応付けられたペアが所定数に満たない区間は同期未確認とします。
- `av-present` の平均・最悪間隔は、同じ動画画像の再提示を除いた DXGI 受理間隔です。起動 0〜5 秒、定常 5〜15 秒、長尺後半 150〜165 秒、終盤シーク後を個別に出します。定常の `stage=transport-start/end` の差で表示前の置き換え、期限超過のスキップ、PCM 供給・枯渇、HLS メディア要求を比較できます。実機の表示間隔そのものには、別途画面側の観測が必要です。同期プランの CPU・メモリには、両条件で起動する音声プローブも含みます。

Windows CI はソフトウェアの D3D11 デバイスでも DXGI 呼び出しと試験入口を通し、合成波形で検出器を検証します。`-SimulatedAudio` は映像計測だけを実行し、同期は未確認と表示します。
