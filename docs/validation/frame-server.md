# 独立描画 Frame Server 実験

基点は `992d9b6baeba9bc6eb2e04b7d8fe576c9a3365ab`（MyGo v0.11.1）。実験はローカルブランチ `experiment/mygo-frame-server` に隔離した。正確な実験コミットはこのファイルを含む checkout の `git rev-parse HEAD` で確認する。

以前の `b074a0cb`、`66364b45`、`2c25193f` は Cloud のローカル Git、リモートの公開 ref とコミット参照、会話の参照先で解決できなかった。参照が確認できた `diagnostics/v043-joint-qpc-verify` は v0.4.3 用の診断で、今回の基点上の実装は既存の Media Foundation 経路から作り直した。

## 再生方式

- Windows の `mygo_frameserver` タグ付きビルドで `MYGO_FRAME_SERVER=independent` を指定すると、専用 OS スレッド上で Media Foundation と動画用 D3D11 デバイスを開く。再生コマンド、時計の読取り、フレーム照会、転送、終了処理をそのスレッドで行う。MyGo のウィンドウは別デバイスで共有テクスチャを合成し、既存の弾幕を重ねる。
- ワーカーは表示中と直近に取得したテクスチャを避けて次を選ぶ。シークを要求すると未表示の古い結果を捨て、現在の時計と PTS が目標に対応する画像を受け付ける。時刻の確認は世代に紐付ける。初回は既存の消音・目標位置の準備処理を経て、表示完了後に保存した再生・一時停止状態を適用する。
- 画質変更はアプリと同じ処理で新しいプレーヤーを開く。終了したプレーヤーは UI から即時に切り離し、新しい実験プレーヤーのネイティブ起動は前の終了処理の完了を待つ。システム呼び出し自体が長引いた場合は新画質の開始も遅れる。
- CPU ピクセルが初めて要求されたときはワーカーにコピーを依頼する。コピー完了前の要求は画像データを返さず、取得後に再描画する。以後は同じワーカーで CPU 用画像も用意する。
- `baseline` は従来どおり UI スレッドでフレームを転送する。両モードの `MYGO_FRAME_DELAY_MS` は成功した GPU 転送の直後、共有テクスチャを解放する直前の合成待ち（0–1000 ms）。`NativeTransferMS` は Media Foundation 呼び出し時間、`TransferMS` は共有テクスチャのロック取得と合成待ち込み、`KeyedMutexMS` はロック取得時間。タグなしビルドと環境変数を指定しない起動は既存の再生経路を使う。[Media Foundation の転送 API](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/nf-mfmediaengine-imfmediaengine-transfervideoframe)・[DXGI の共有面の同期](https://learn.microsoft.com/en-us/windows/win32/api/dxgi/nf-dxgi-idxgikeyedmutex-acquiresync)

アプリの追加依存はない。MyGo は MIT、既存の purego は Apache-2.0。Media Foundation、D3D11、DXGI は Windows のシステム API。Go とその他の既存依存のライセンス表示は `third_party/` にある。Python 3.10+ と H.264/AAC エンコーダーおよび `drawtext` 付き FFmpeg はローカルの試験素材生成・配信だけに使う。FFmpeg と素材は配布物に含めない。この例で使う libx264 は FFmpeg の GPL 構成で利用する。[FFmpeg のライセンス](https://ffmpeg.org/legal.html)

## Cloud での確認範囲

- Linux で、フレーム取得を 150 ms 保留してその間の UI 側の呼び出しを測定した。Go の race detector で初回、連続シーク、再生中・一時停止中の置換、終了時に遅れて届くフレーム、CPU 用の読戻しを検証した。
- Windows amd64 と arm64 で通常版・実験版・測定テストをクロスコンパイルした。Windows の再生、画質変更後の表示、長時間の音声と映像、実機のフレーム提示は下の手順で確認する。
- 合成素材の短い版を Cloud で生成し、640×360 と 1280×720 の H.264、48 kHz AAC を確認した。

## NUCBOX での比較

別の実験が NUCBOX を使い終えてから実施する。承認済みのソース共有経路で実験コミットを用意し、作業フォルダーで `git rev-parse HEAD` を照合する。Go 1.27.4 で測定用の実行ファイルを自分で作る。

```powershell
$env:CGO_ENABLED = '0'
go test -mod=readonly -tags mygo_frameserver -c -o frame-server.test.exe .
```

一時フォルダーで同じ時刻の映像と音声を持つ 2 画質の合成 HLS を作る。下の例は 20 分。短い予備試験なら `$seconds = 90` とする。フォルダーは新規作成し、`font.ttf` は端末上で利用できる等幅フォントにする。

```powershell
New-Item -ItemType Directory low,high
Copy-Item "$env:WINDIR/Fonts/consola.ttf" font.ttf
Set-Content -NoNewline -Encoding ascii clock.txt '%{pts:hms}'
$seconds = 1200
$filter = 'drawtext=fontfile=font.ttf:textfile=clock.txt:x=20:y=20:fontsize=28:fontcolor=white:box=1:boxcolor=black@0.8'
foreach ($preset in @(@{Label='low'; Size='640x360'; Rate='700k'}, @{Label='high'; Size='1280x720'; Rate='1800k'})) {
    $name = $preset.Label
    ffmpeg -hide_banner -loglevel error -n -f lavfi -i "testsrc2=size=$($preset.Size):rate=30" -f lavfi -i 'sine=frequency=440:sample_rate=48000' -t $seconds -vf $filter -c:v libx264 -preset ultrafast -b:v $preset.Rate -g 60 -sc_threshold 0 -pix_fmt yuv420p -c:a aac -b:a 96k -f hls -hls_time 2 -hls_playlist_type vod -hls_segment_filename "$name/seg%03d.ts" "$name/index.m3u8"
    if ($LASTEXITCODE) { throw "FFmpeg failed for $name" }
}
$repo = 'C:/path/to/checkout'
python (Join-Path $repo 'tools/issue58/hls_server.py') . --port 8765 --log fixture-local.jsonl
```

上の `$repo` は checkout の絶対パスに変更する。別の PowerShell で、同じソースから作った計測 EXE を使う。期間中はウィンドウを前面に保ち、終了するごとに条件を変える。

```powershell
$env:MYGO_FRAME_LOW_URL = 'http://127.0.0.1:8765/low/index.m3u8'
$env:MYGO_FRAME_HIGH_URL = 'http://127.0.0.1:8765/high/index.m3u8'
$env:MYGO_FRAME_SERVER = 'baseline'
$env:MYGO_FRAME_DELAY_MS = '0'
.\frame-server.test.exe -test.run '^TestFrameServerNativePlayer$' -test.v -test.timeout=0
```

1. `baseline` と `independent` で各 0、150、500 ms の合計 6 条件を試す。画質「自動」は高解像度のフィクスチャに固定。「通信量を抑える」（640×360）と「高画質」（1280×720）を使い、解像度が変わる操作を比較する。
2. 初回映像と弾幕、音を確認し、F8 で入力マークを残す。再生中に高→低→高、一時停止中にも高→低→高を行う。変更ごとに最初の時刻表示、音が重ならないこと、停止状態の維持と再開を確認する。画質変更を行ったら再表示または失敗まで観察する。
3. 再生中と停止中のシークを単発と連続で試す。十分離れた二つの地点を続けて選び、最後の位置の映像に更新すること、古い映像が遅れて割り込まないことをタイムコードで確認する。一時停止中、再生中、画質変更直後の終了もそれぞれ試す。
4. 0 ms 条件で長時間用の素材を最初から再生し、安定した同一画質で両モードを各 20 分比較する。3 分 16 秒前後も含め、音切れ、映像停止、弾幕、終端動作を記録する。同じ解像度・操作区間で対象プロセスの CPU、GPU の 3D/Video Decode、メモリを同じ方法で採取する。実行順を入れ替えて再試行する。
5. 終了後の `frame-server summary` で、`view_gap_ms` と `view_build_ms`、`ViewsDuringTransfers` を比較する。これらは UI の更新を示す。`Success`、`Failed`、`PTSAdvances`、`PTSDuplicates`、`PTSRewinds` は Media Foundation 転送と PTS を示す。意図的な逆方向シークは巻き戻りに数えられる。実際の画面提示や音声はタイムコードと聴取で別に確認する。集計の `attempts` に初回表示までの時間、解像度、再生状態、失敗が出る。新しい画質へ切り替えるときは `ClosedBeforeNextTransfer` も見る。最後のプレーヤーは後続の転送がないためこの項目の比較対象外。
6. HLS の受信遅延も試す場合は、上の 6 条件と分け、転送の合成待ちを 0 に戻す。既存フィクスチャサーバーの `--latency-ms 500 --kib-s 128 --delay-from-segment 30` を使い、未取得区間へのシークを行う。端末外へ共有するのは必要な集計値と判定のみ。

テストは通常の再生ビュー、画質切替、シーク、初回表示処理を使い、配信元を合成ループバック素材に指定する。試験の音量・表示設定は一時フォルダーに保存される。FFmpeg の連続音は音切れの聴取用で、UI 更新と映像転送の集計から音声の正常性は判定できない。
