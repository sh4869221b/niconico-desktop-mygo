# libmpv D3D11 Render API の Windows 検証

基点は `992d9b6baeba9bc6eb2e04b7d8fe576c9a3365ab`（MyGo v0.11.1）。以前の実験ソースと計測コミットを取得できなかったため、この基点から再実装した。実験は Windows x64、ビルドタグ `mygo_experiment_mpv`、環境変数 `MYGO_NATIVE_BACKEND=libmpv-d3d11` の組み合わせで有効になる。同じタグ付きアプリで環境変数を外すと Media Foundation の対照を起動できる。

libmpv は `video-sync=audio` と WASAPI を使用する。専用スレッドで D3D11 テクスチャに描画し、NT ハンドルと keyed mutex で MyGo へ渡す。映像と弾幕は通常の MyGo 描画経路で合成する。最初の映像は MyGo の既存の表示確認まで停止状態に保つ。通常起動時は設定の「独自プレーヤー（試験版）」を選ぶとこの経路を使う。従来の HLS 中継を使い、libmpv に渡す URL はループバックの中継先。

## DLL

[mpv 公式 v0.42.0 リリース](https://github.com/mpv-player/mpv/releases/tag/v0.42.0) の `libmpv-v0.42.0-x86_64-w64-mingw32-lgpl.zip` を使う。リリースのソースコミットは `b0841e8c4d156b8403dc1876c4cbd9011eb583f3`。アーカイブの `LICENSE.LGPL` には LGPL 2.1 の本文が入り、リリースは LGPL 版の結合バイナリを LGPLv3 と明記している。mpv は `-Dgpl=false` と LGPL 版 FFmpeg の構成。C のクライアント API とレンダー API のヘッダーは ISC。実験ビルドに DLL を取り込まず、`MYGO_LIBMPV_DLL` に設定した絶対パスから読み込む。アプリからの DLL 取得機能もない。 [公式ソース](https://github.com/mpv-player/mpv/tree/b0841e8c4d156b8403dc1876c4cbd9011eb583f3) · [D3D11 API ヘッダー](https://github.com/mpv-player/mpv/blob/v0.42.0/include/mpv/render_d3d11.h)

| 入手物 | SHA-256 |
| --- | --- |
| 公式 x64 LGPL ZIP | `8e5f77430efc53ef175804ba6618527e3af0448a0dcabf04d3cc72659d1a6fce` |
| ZIP 内の `libmpv-2.dll` | `94fb87247732c59915cd59808bc582e843a71c22214b7b6c1e5563aa8149cef4` |

## Windows x64 での準備

作業ツリーで Go 1.27.4 以降、Python 3、FFmpeg の `libx264` と `aac` エンコーダーを使う。比較する端末で DLL を公式配布元から取得し、上のハッシュを照合する。合成 HLS（H.264/AAC、MPEG-TS）と実験 EXE は端末上で作成する。

```powershell
$env:CGO_ENABLED = '0'
$env:GOARCH = 'amd64'
$env:MYGO_LIBMPV_DLL = (Resolve-Path 'C:\path\to\libmpv-2.dll').Path
Get-FileHash $env:MYGO_LIBMPV_DLL -Algorithm SHA256
python tools/libmpv_d3d11/make_fixture.py .\libmpv-fixture
$env:MYGO_LIBMPV_TEST_FIXTURE = (Resolve-Path .\libmpv-fixture).Path
go build -mod=readonly -trimpath -tags mygo_experiment_mpv -ldflags=-H=windowsgui -o MyGo-libmpv-test.exe .
```

NUCBOX でハードウェア復号を必須にして実行する場合は `$env:MYGO_LIBMPV_REQUIRE_HWDEC = '1'` を設定する。`TestD3D11MPVPlayback` は高低二つの HLS 表現、D3D11 のピクセル読み取り、WASAPI と音声 PTS、停止中シーク、音量・ミュート、EOF、終了時のクライアント解放を確認する。テストには D3D11 デバイスと有効な音声出力が必要。表示確認は下記のプレーヤーでも行う。

```powershell
go test -mod=readonly -tags mygo_experiment_mpv -run '^TestD3D11MPVPlayback$' -v github.com/egoist/mygo/ui/video
```

## NUCBOX の手動再生と比較

1. 実験版で `$env:MYGO_NATIVE_BACKEND = 'libmpv-d3d11'` を設定する。環境変数 `MYGO_LIBMPV_HWDEC` は解除する。`Start-Process .\MyGo-libmpv-test.exe -ArgumentList '--libmpv-fixture', '.\libmpv-fixture' -Wait` で合成素材を開く。通常の独自プレーヤーと同じウィンドウを使い、起動時の配信・コメントは合成データになる。
2. 高画質を選び、動くテストパターンと弾幕、毎秒の白い点滅と 880 Hz の音がそろうか確認する。診断には `mpv v0.42.0`、`D3D11 Render API (libmpv)`、`初回 表示済み`、増加する GPU 書き込み数、`復号 d3d11va`、`音声 wasapi`、進む音声時計と A/V 差が出る。タスク マネージャーの GPU の **Video Decode** も確認する。GPU 書き込み数は libmpv がテクスチャへ書いた回数で、Windows が実際に表示した総数は別途測る。
3. 再生中と停止中に、スライダーと矢印キーで 3 秒（赤）から 7 秒（青）へ移動する。停止中は青い映像で止まり、再生を再開すると音と弾幕も 7 秒付近から進むことを確認する。音量を 28% にし、ミュートを切り替え、聴感と診断の音量・ミュートを確認する。
4. 停止中に高画質から「通信量を抑える」へ変更し、映像が 1920×1080 から 640×360 の表現に切り替わることを確認する。停止状態・再生位置・音量・ミュートが維持されるかを確認し、再生中にも画質を変更する。動画の最後まで進めて停止を確認し、再生中にウィンドウを閉じて音・プロセスが終了するかを確認する。
5. 同じ EXE を使い、`MYGO_LIBMPV_HWDEC=off` を設定した対照では「ソフトウェア指定」を確認する。ハードウェア要求時に `hwdec-current=no` の場合は「ソフトウェアへフォールバック」と表示する。Media Foundation の対照では `MYGO_NATIVE_BACKEND` を解除する。各条件は前の実行が終了してから、同じ画質・ウィンドウサイズ・表示設定・計測区間で行う。
6. 比較では固定の高画質を使い、各条件の起動、再生中の引っ掛かり、音切れ、CPU、GPU 3D、Video Decode を記録する。表示間隔を採る場合は同じ方法で各条件を複数回計測し、中央値、p95、最長間隔と 50 ms・100 ms を超えた回数を比べる。libmpv の復号／出力ドロップ数と A/V 差も記録する。

## Cloud 検証結果

- 公式 DLL は x86-64 PE、内部バージョンは `mpv v0.42.0`。ZIP と DLL の SHA-256、必要な API のエクスポートを静的に照合した。
- Go 1.27.4 で Windows x64 実験アプリと再生テスト EXE をクロスビルドした。通常アプリの Windows x64 と arm64 ビルド、Linux の Go 回帰テスト、Node の Web プレーヤーテスト 8 件、Python の HLS 補助テスト 12 件、Go vet が通った。
- 合成 HLS の二つの表現を Linux の FFmpeg で読み取り、60 fps の H.264 と AAC、72 秒の尺、3 秒と 7 秒の赤・青の映像、音声パルスと休止区間を確認した。
- Cloud は Linux。Windows 上での DLL ロード、画面表示、実音声、ハードウェア復号、画質切替などの操作試験、フレーム間隔と負荷は未確認。
