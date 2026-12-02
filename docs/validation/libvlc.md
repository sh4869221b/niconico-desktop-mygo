# Windows 独自プレーヤーの LibVLC 比較実験

`experiment/libvlc-windows` は MyGo v0.11.1 取り込み済みの `992d9b6baeba9bc6eb2e04b7d8fe576c9a3365ab` を基点とするローカル実験です。旧案の `59825271` は Cloud の Git オブジェクト、利用可能な GitHub 参照とコミット照会で見つからなかったため、基点から実装しました。

`mygo_libvlc` を付けてビルドし、`MYGO_LIBVLC_DIR` に VLC の絶対パスを指定すると、独自プレーヤーが LibVLC を選択します。通常の独自プレーヤーでは既存のローカル HLS 中継を使います。変数を外した同じ Windows ビルドは Media Foundation を使います。合成 HLS は `--playback-fixture` から開けます。この入口は本番プロファイルやニコニコの認証を使わず、既存の再生ビュー、弾幕、コメント一覧、配信画質、シーク、音量を通ります。

## 依存とライセンス

- Windows x64 の検証対象は VideoLAN 公式 VLC 3.0.24 ZIP です。`libvlc.dll`、同梱の `libvlccore.dll`、`plugins` を同じ展開先から使います。公式 SHA-256 とアーカイブを照合し、両 DLL の PE x64 ヘッダー、依存、LibVLC API エクスポートを静的に確認しました。[Windows x64 アーカイブ](https://download.videolan.org/pub/videolan/vlc/3.0.24/win64/)・[ZIP の SHA-256](https://download.videolan.org/pub/videolan/vlc/3.0.24/win64/vlc-3.0.24-win64.zip.sha256)
- 対応する VLC ソースはタグ `3.0.24`、コミット `6de05adcbaf2e8b85fe86aad4169393098628119` です。公式ソースアーカイブの SHA-256 も照合しました。LibVLC API、VLC コア、メモリー出力モジュールの対象ソースは LGPL-2.1-or-later です。VLC 完全版の ZIP は GPL の告知を含み、同梱モジュールや第三者コードの条件は個別です。[ソースとチェックサム](https://download.videolan.org/pub/videolan/vlc/3.0.24/)・[LibVLC API](https://github.com/videolan/vlc/blob/6de05adcbaf2e8b85fe86aad4169393098628119/lib/media_player.c)・[VLC コア](https://github.com/videolan/vlc/blob/6de05adcbaf2e8b85fe86aad4169393098628119/src/libvlc.c)・[メモリー出力](https://github.com/videolan/vlc/blob/6de05adcbaf2e8b85fe86aad4169393098628119/modules/video_output/vmem.c)・[LGPL](https://github.com/videolan/vlc/blob/6de05adcbaf2e8b85fe86aad4169393098628119/COPYING.LIB)
- Go 側は既存の purego v0.11.3 で ABI を呼び出します。新しい Go モジュール依存はありません。試験素材の生成には Python 3 と `libx264`、`drawtext` を含む FFmpeg ビルド、およびローカルの TrueType フォントを使います。

| Windows x64 のアーカイブ内ファイル | SHA-256 |
| --- | --- |
| `libvlc.dll` | `c0b1bedbc8e11267b39111733920a6af73d08791e333e4f8902eaffe4daf6db9` |
| `libvlccore.dll` | `c089f281affe1e85c61edd5996c2b496191f82fa5cdc7ef709b0c09bf754cdbe` |
| `plugins/video_output/libvmem_plugin.dll` | `4c24859253d14a778d61fa96ec8cea876e4534b6b7dfdf4358959cb0b5e7d63e` |

## 映像経路と比較時の制約

LibVLC 3 のメモリー出力を使い、ソフトウェアデコードを明示的に選びます。VLC が I420 の画素を CPU 上のバッファへ書き、アプリが Y 平面をコピーし、Cb と Cr を NV12 に詰め直します。MyGo の GPU 描画ではさらに画素をアップロードし、GPU が色変換と弾幕合成を行います。CPU 描画では MyGo が RGBA に変換します。画素転送と色変換のコストを含む候補です。SD と HD の色行列は寸法から推定し、SDR のリミテッドレンジを前提とします。VLC のコールバックが報告するフレーム寸法を使用します。[LibVLC メモリー出力 API の制約](https://github.com/videolan/vlc/blob/6de05adcbaf2e8b85fe86aad4169393098628119/include/vlc/libvlc_media_player.h#L381-L422)

弾幕は既存の再生位置に従います。LibVLC 3 の表示コールバックにはフレームごとの PTS がありません。シークと画質の再読み込みでは VLC の時計が目標付近に入った後の新しい映像通知を待ちます。一時停止シークは音を止めて一時的にデコードを進め、映像が更新されたら一時停止へ戻します。同期の目視判定には動画内の時刻を使います。

## Cloud での確認結果

- Linux x64 の LibVLC 3.0.24 と 120 秒の合成 HLS を使い、アプリの画面で初回映像、弾幕とコメント一覧の追従、再生中・停止中のシーク、終了を確認しました。停止中は映像内の `00:00:44.967` で画面が静止し、LOW と HIGH を切り替えても同じタイムコードと停止状態を保ちました。再生中のシーク後は `00:01:36.267` の映像と 1 分 34 秒付近の弾幕が表示され、再生が続きました。目視による確認で、フレーム単位の同期精度は測定していません。
- Cloud の仮想音声出力では 20% の開始・引き継ぎ、スライダーによる 85% への変更、ミュートと 0% への切替を確認しました。ウィンドウを閉じるとプロセスは正常終了しました。
- Go 1.27.4 で通常・実験ビルドのテスト、Windows x64 の両ビルドのクロスコンパイル、実験用の `go vet` が通りました。Windows の DLL ロード、D3D 描画、物理音声出力、制限回線での再生比較、CPU/GPU の負荷は実機での確認が必要です。

## NUCBOX での比較手順

1. この実験のソースを置いたローカル checkout から PowerShell で準備します。VLC は公式 ZIP を展開して使えます。

   ```powershell
   $lab = Join-Path $env:TEMP ("mygo-libvlc-" + [guid]::NewGuid())
   New-Item -ItemType Directory $lab | Out-Null
   $zip = Join-Path $lab 'vlc-3.0.24-win64.zip'
   Invoke-WebRequest 'https://download.videolan.org/pub/videolan/vlc/3.0.24/win64/vlc-3.0.24-win64.zip' -OutFile $zip
   if ((Get-FileHash $zip -Algorithm SHA256).Hash -ne 'fcf30850371ad10c9373cc4f0f4501e7dee49e3e9ae9f20c72fb2661a1ca6323') { throw 'VLC ZIP SHA-256 mismatch' }
   Expand-Archive $zip -DestinationPath $lab
   go build -mod=readonly -tags mygo_libvlc -o "$lab\mygo-playback.exe" .
   python tools/libvlc/fixture.py "$lab\hls" --font "$env:WINDIR\Fonts\consola.ttf" --seconds 120
   ```

2. 一方の PowerShell でサーバーを起動します。もう一方でも同じ `$lab` を指定します。

   ```powershell
   python tools/issue58/hls_server.py "$lab\hls" --log "$lab\unlimited-http.jsonl"
   ```

   ```powershell
   $env:MYGO_LIBVLC_DIR = Join-Path $lab 'vlc-3.0.24'
   & "$lab\mygo-playback.exe" --playback-fixture http://127.0.0.1:8765/
   ```

3. タイトルの `LibVLC`、最初のタイムコード映像、黄色の固定弾幕と白のスクロール弾幕、コメント一覧の追従を確かめます。再生中と一時停止中にスライダーをクリックまたはドラッグし、時刻表示と映像内の時計が目標付近に進むこと、一時停止後に時計が止まることを記録します。停止したまま「通信量を抑える」と「高画質」を切り替え、`LOW` と `HIGH` の表示、位置、音量、ミュートが引き継がれるか確認します。再生後に 440 Hz の音、音量変更、ミュート、ウィンドウを閉じた際のプロセス終了を確認します。

4. 同じ EXE と素材を使い、変数を外して Media Foundation で繰り返します。画面上のタイトルで候補を確認します。

   ```powershell
   Remove-Item Env:MYGO_LIBVLC_DIR -ErrorAction SilentlyContinue
   & "$lab\mygo-playback.exe" --playback-fixture http://127.0.0.1:8765/
   ```

5. 引っかかり比較では、同じ品質と音量で別プロセスを交互に起動します。各条件につき同じ目標へ各 5 回を目安とし、初回表示時間、クリックまたはドラッグ解放から目標映像までの時間、停止維持、CPU 使用率、Windows の GPU 「Video Decode」、HTTP GET 件数を記録します。未取得区間へのシークは 10 秒付近から 90 秒付近を狙います。制限条件は別ログ名で試し、画質ごとに分けます。サーバーログと画面の記録は端末内で照合します。

   ```powershell
   python tools/issue58/hls_server.py "$lab\hls" --latency-ms 500 --kib-s 128 --delay-from-segment 30 --log "$lab\limited-http.jsonl"
   ```
