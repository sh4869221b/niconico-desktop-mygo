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
