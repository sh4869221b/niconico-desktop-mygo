# FFmpeg / WASAPI のローカル実験

基点は `992d9b6baeba9bc6eb2e04b7d8fe576c9a3365ab`（MyGo v0.11.1）です。元のチェックポイント `56ffec97` は Cloud の checkout とアクセス可能な参照から取得できなかったため、基点から新規に実装しました。実験の Go ソースは `dependencies/mygo/ui/video/ffmpeg_*.go`、アプリ側の入口は `native_backend_ffmpeg_windows.go` と `native_player.go` です。

Windows x64／ARM64 のビルドで `mygo_ffmpeg` タグを付け、起動時に `NICONICO_MYGO_BACKEND=ffmpeg-wasapi` を指定すると、独自プレーヤーで選択されます。既定設定では従来の再生経路を使います。実験用の FFmpeg には、アプリの HLS 中継が生成したループバック URL を渡します。アカウントの Cookie はアプリの中継で扱います。

FFmpeg は動画と音声を同じ入力からデコードし、一定フレームレートの BGRA と 48 kHz・16-bit・ステレオ PCM を AVI パイプで渡します。WASAPI の共有モードで出力し、`IAudioClock` のサンプル時刻に合わせて描画するフレームを選びます。音声が途切れた場合は音声位置を基準に待機し、音声なしの素材では単調時計を使います。初回と画質切替では MyGo の表示完了通知まで音声を待機させます。シークではプロセスを作り直し、前の処理が終了してから新しい処理を始めます。再生終了時は最後の画像を保持し、FFmpeg プロセスと WASAPI オブジェクトを解放します。 [IAudioClock の仕様](https://learn.microsoft.com/en-us/windows/win32/api/audioclient/nf-audioclient-iaudioclock-getposition)

実験ではソフトウェアデコードとメモリー経由の映像アップロードを使います。FFmpeg の自動画質は最初の映像・音声ストリームを選択します。画質の手動設定はアプリが指定する配信の組み合わせで開き直します。FFmpeg 7.1.5 の fMP4 HLS では入力シークで画像が出ない場合があったため、先頭からデコードして映像・音声を同じ時刻で切り取ります。長尺素材の途中へのシークと画質切替では、先頭から目的時刻までの処理時間が加わります。GPU 負荷と描画間隔は実機での比較項目です。

## FFmpeg の構成とライセンス

- `NICONICO_FFMPEG_DIR` はローカルで用意した `ffmpeg.exe` と `ffprobe.exe` のある絶対パスです。共有ビルドならそのアーカイブの同じアーキテクチャ・版の DLL を同じディレクトリに置きます。
- FFmpeg 7.1 系の共有ビルドで確認する DLL 名は `avcodec-61.dll`、`avformat-61.dll`、`avfilter-10.dll`、`avutil-59.dll`、`swresample-5.dll`、`swscale-8.dll` と、ビルドに含む場合の `avdevice-61.dll` です。別版や外部ライブラリを含むビルドでは依存が変わります。実際の再帰依存は Windows の `dumpbin /DEPENDENTS` などで確認します。Go アプリは外部 DLL と直接リンクせず、WASAPI の COM API は Windows のシステム DLL を使います。
- 再生用 FFmpeg には HLS・MOV/MP4・MPEG-TS、HTTP/TCP/crypto、H.264/AAC のデコード、rawvideo・PCM・AVI、fps・format・aresample・atempo・trim・atrim・setpts・asetpts が必要です。LGPL 2.1 以降の構成例は `--enable-shared --disable-static --disable-autodetect --disable-gpl --disable-nonfree --disable-version3` です。実物の `ffmpeg -version`、`ffmpeg -buildconf`、`ffmpeg -L` とソース版を対にして記録します。Cloud の実行試験には既設の Debian FFmpeg 7.1.5（GPL 有効）を使いました。この版は合成素材を作る libx264 も含みます。Windows 用アーカイブの構成、ライセンス、推移依存は入手後の確認項目です。 [FFmpeg のライセンス](https://ffmpeg.org/legal.html)
- 実験の Git 履歴に含むのはソース、試験、手順です。

## NUCBOX で同じ素材を比較する

Go は基点の `go.mod` が指定する 1.27.4 を使います。Windows の既定の出力デバイス、有効な音量、モニターのリフレッシュレートを両回でそろえます。合成素材の生成だけは libx264 入りの FFmpeg が必要です。

1. 一つ目の PowerShell で素材を作り、サーバーを起動します。合成 HLS は毎秒 100 ms の白フラッシュと短い音を出し、低画質と高画質の背景色が異なります。

   ```powershell
   $fixture = Join-Path $env:TEMP ("mygo-ffmpeg-" + [guid]::NewGuid())
   py -3 tools/ffmpeg_experiment/fixture.py $fixture --ffmpeg (Get-Command ffmpeg).Source
   py -3 tools/issue58/hls_server.py "$fixture" --port 8765 --log "$fixture.requests.jsonl"
   ```

2. 二つ目の PowerShell で実験タグ付きテストをビルドし、同じ実行ファイルで Media Foundation、FFmpeg / WASAPI の順に比較します。テストはローカル HLS と合成メタデータを使い、アプリの独自プレーヤーと画質メニューを開きます。

   ```powershell
   go test -mod=readonly -tags 'mygo_ffmpeg,mygo_measure58' -c -o "$env:TEMP/mygo-ffmpeg-fixture.test.exe" .
   $env:MYGO_FFMPEG_FIXTURE_BASE = 'http://127.0.0.1:8765'
   Remove-Item Env:NICONICO_MYGO_BACKEND -ErrorAction SilentlyContinue
   & "$env:TEMP/mygo-ffmpeg-fixture.test.exe" -test.run '^TestFFmpegPlaybackFixture$' -test.count=1
   $env:NICONICO_FFMPEG_DIR = 'C:\path\to\ffmpeg\bin'
   $env:NICONICO_MYGO_BACKEND = 'ffmpeg-wasapi'
   & "$env:TEMP/mygo-ffmpeg-fixture.test.exe" -test.run '^TestFFmpegPlaybackFixture$' -test.count=1
   ```

3. 両回とも、ウィンドウを開いて最初の表示より音が先行しないか、白フラッシュの周期と音が長時間ずれないかを確認します。一時停止中にシークを連続で確定し、最後の位置だけが表示されるかを確認します。画質を低→高→低と切り替え、位置と一時停止状態が保たれ、前の画質の色が戻らないかを確認します。末尾まで再生してから再生ボタンで開き直し、その後ウィンドウを閉じます。開始時刻、フラッシュと音のずれ、映像の引っかかり、残留プロセスの有無を両回とも同じ尺度で比較します。プロセスの残留はタスクマネージャーで確認できます。

通常のアプリ入口で選択を確認するには、同じ環境変数を設定した状態で次のように起動し、独自プレーヤーを選びます。今回の再生検証に使う素材は上のローカル試験から開きます。

```powershell
go build -mod=readonly -trimpath -tags mygo_ffmpeg -ldflags '-H=windowsgui' -o "$env:TEMP/NiconicoDesktopMyGo-ffmpeg.exe" .
& "$env:TEMP/NiconicoDesktopMyGo-ffmpeg.exe"
```

## Cloud の検証結果

- Go 1.27.4 で Linux のアプリと MyGo UI の回帰テストを通常ビルドと実験タグ付きの両方で実行しました。公式 WebView の JavaScript テスト 8 件と HLS ハーネスの Python テスト 12 件も通過しました。
- FFmpeg 7.1.5 と音声デバイスの模擬クロックを使い、映像・音声別 rendition の合成 fMP4 HLS で初回画像、音声の開始待ち、連続シークでの旧画像排除、終端・一時停止中の終了時の解放を確認しました。デコードされた 30／60 fps 素材で先頭と 3.25 秒からのフラッシュと PCM の立ち上がりを比較し、差は最大 12 ms でした。この測定点はデコード後のパイプ上です。
- Windows x64／ARM64 のアプリとウィンドウ試験を `CGO_ENABLED=0` でクロスビルドしました。Windows x64 の通常ビルドにも成功しました。MyGo の `counter-native` と `hello` は Windows x64 の比較ビルドでそれぞれ 11,184,640 B、10,445,824 B と、基点と同じサイズでした。
- 実機での WASAPI 出力、D3D11 の初回表示、画質 UI の実行、再生中の引っかかりの比較は未検証です。Cloud から NUCBOX には接続していません。
