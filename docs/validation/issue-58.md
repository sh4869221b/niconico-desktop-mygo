# #58: ローカル HLS のシーク実測

状態は **NucBox で部分測定済み**。head `595807d2753653eedd94e2a7625040e11cd0a60b` の 120 秒フィクスチャでは、0/100 ms 加算時に目標フレームへの移動を確認しました。試行中のセグメント GET は 0 件で、先読みの影響が考えられます。500 ms 加算時は最初の映像が制限時間内に出ず、シークは未実施でした。[PR #95 の条件・実測値](https://github.com/sh4869221b/niconico-desktop-mygo/pull/95)
測定ビルドは現行プレーヤーの Seek 呼び出しを記録します。

head `655816b0552e2beeac6accea7bdc3b3e7a3afe3d` の 600 秒フィクスチャでは、通常・低速と再生中・一時停止中を組み合わせ、単一クリックを計 20 回試しました。低速・一時停止中には、目標付近の位置を報告した後も旧フレームが少なくとも 3 回残り、最初の記録では約 17 秒間の観察で画面が変わりませんでした。同条件で目標フレームへ移った試行もありました。通常・一時停止の 1 回は操作前に初回映像がタイムアウトし、別のクリックでは画面の変化を確認できませんでした。各試行のフレーム転送記録と、長いドラッグの測定は未取得です。

## 準備（NucBox の別タスクで実行）

Python 3.10+、FFmpeg（H.264/AAC encoder 付き）、Go 1.27.3+ を使用。
リポジトリのこのブランチの exact SHA を `git rev-parse HEAD` で記録する。
専用フォルダーの PowerShell で実行。既存ファイルを上書きしない。

```powershell
New-Item -ItemType Directory fixture58
ffmpeg -n -f lavfi -i 'testsrc2=size=640x360:rate=30' -f lavfi -i 'sine=frequency=440:sample_rate=48000' -t 120 -c:v libx264 -preset ultrafast -b:v 700k -maxrate 700k -bufsize 1400k -g 60 -sc_threshold 0 -pix_fmt yuv420p -c:a aac -b:a 96k -f hls -hls_time 2 -hls_playlist_type vod -hls_segment_filename 'fixture58/seg%03d.ts' fixture58/index.m3u8
Get-FileHash fixture58/* -Algorithm SHA256 | Export-Csv fixture58-hashes.csv -NoTypeInformation
python tools/issue58/hls_server.py fixture58 --log baseline-http.jsonl
```

別の PowerShell で、同じ checkout から測定用 EXE をコンパイルして起動します。最初に HTTP 200 と Range の HTTP 206 が確認できれば、プレーヤー起動前の準備が完了です。

```powershell
$env:MYGO_HLS_URL = 'http://127.0.0.1:8765/index.m3u8'
$env:MYGO_HLS_TRACE = "$PWD/baseline-player.jsonl"
curl.exe -I $env:MYGO_HLS_URL
curl.exe -sS -D - -H 'Range: bytes=0-15' -o NUL http://127.0.0.1:8765/seg000.ts
go test -mod=readonly -tags mygo_measure58 -c -o measure58.test.exe .
.\measure58.test.exe -test.run '^TestMeasure58$' -test.v -test.timeout=0
```

測定専用の native player が開く。通常ビルドにはローカル URL の入力口はない。
公式 API・認証・本番プロファイルは使用しない。音量初期値は 0。
1. 再生位置 10 秒付近で対象ウィンドウを前面にし、**F8** で新しい試行を記録します。タイトルに試行番号が出ます。
2. 一度だけ、10 秒付近から 80 秒付近へ約 2 秒かけてドラッグし、離します。画面の再開を確認しても、解放から 10 秒経過してから同じ窓で **F9** を押します。クリック・一時停止・キーボードの試行も観測区間をそろえます。
3. 各条件で再生中のドラッグ、単一クリック、一時停止中のドラッグ、キーボード右矢印を分け、各 5 回実施します。試行番号、操作と目視結果を記録します。開始位置の調整は F8 の前に済ませます。一時停止試行では F9 まで再生を再開しません。
4. 同じ fixture を使い、試行条件ごとにプレーヤーとサーバーを閉じ、新しいログ名で起動します。基準はオプションなし、高遅延は `--latency-ms 500 --kib-s 0`、帯域制限は `--latency-ms 500 --kib-s 128` です。

## 初回フレームと未取得区間へのシークを分ける

初回フレームの追試では 120 秒の短いフィクスチャを使い、全リクエストの加算を 0、100、250、500 ms で変えます。プレーヤーを各条件で新しく起動します。`startup-result` に出る窓の表示時間、準備状態、失敗の文言を記録します。製品の再生ビューはストリームを表示した状態で 20 秒の初回フレーム期限を使います。失敗時はストリームを閉じる直前に測定ビルドが `native-stream-failure` を記録します。その時刻をマニフェストと最初の数セグメントの 206・転送バイト・切断時刻に照合します。

シークの追試では、上の FFmpeg コマンドの `-t 120` を `-t 600` に変更し、新規の `fixture58-long` に出力します。同じ 2 秒 GOP とセグメント設定を使い、マニフェストと開始から 60 秒分には遅延や帯域制限を加えません。

```powershell
python tools/issue58/hls_server.py fixture58-long --latency-ms 500 --kib-s 0 --delay-from-segment 30 --log cold-http.jsonl
```

再生開始約 5–10 秒で F8 を押し、約 540 秒へ単一クリックします。次に新しいサーバー／プレーヤー／ログで、同じ開始位置と目標に約 2 秒かけてドラッグし、再生中と一時停止中を分けます。500 ms 加算に帯域制限も加える場合は `--kib-s 128` を指定します。初回フレームの失敗も記録します。

```powershell
python tools/issue58/summarize.py cold-player.jsonl cold-http.jsonl --playlist fixture58-long/index.m3u8
```

最終目標の `target_first_get_after_f8` が true の試行だけ、対象セグメントが未取得だったケースとして数えます。集計で最初の GET の UTC 時刻と Range を確認できます。最初の GET が F8 より前、F8 と同時、あるいは記録されなかった場合は、試行の開始を早める、目標を後ろへずらす、または新規プロセスで再試行します。

## 記録と判定

`*-player.jsonl` は、試行マーカー、スライダーが呼んだ Seek、要求中の位置と確定した位置、再生・バッファ・一時停止を記録します。`*-http.jsonl` はリクエスト・Range・転送バイト・完了/切断・サーバー処理時間を記録します。両方のプロセスを閉じた後に集計します。

```powershell
python tools/issue58/summarize.py baseline-player.jsonl baseline-http.jsonl
```

同一端末の UTC ナノ秒で照合します。確定位置と進行は約 50 ms ごとのフレーム観測です。最後の Seek の目標から約 2 秒以内の確定位置を探し、再生中は確認位置から 250 ms 進んだ時刻も集計します。実際に映像が画面へ提示された時刻は目視または録画で別に記録します。未確認値は `null`、F9 前に閉じた試行は `closed_by_marker: false` です。

厳密な値が `null` のときは `seek_observations.confirmation_state` で、Seek なし、試行中のサンプルなし、非バッファ中の確定位置なし、目標の許容範囲外を区別します。バッファ中に目標付近を報告した時刻は別の項目です。画面提示や再開時間の測定値として扱いません。`distinct_seek_targets` と `repeated_consecutive_seek_targets` で、同じ目標への Seek の繰り返しを HTTP の URL＋Range 重複と分けて確認できます。

新しい測定ビルドは F8〜F9 の範囲で `mf-seek` に Media Foundation のシーク指示の HRESULT、`mf-frame` にフレーム照会の HRESULT、シーク完了通知の累計と照会時のシーク状態を記録します。新しいフレームがあれば PTS（100 ns 単位）と転送の成否を記録します。フレーム送りを検討した時点のシーク完了フラグと、既存のフレーム送りが実行された場合の HRESULT も残します。計測版は一時停止中も 50 ms ごとに描画を要求します。

`first_landed_poll` は最終 Seek 後に完了フラグを見た最初のフレーム照会です。`first_consumed_landing_poll` は、そのフラグを消費した最初の照会です。判定 `still_seeking` ではフラグを維持します。`seeking`、`sentinel_pts`、`has_extension`、`paused_at_step_check` は既存の分岐が実際に評価した値だけを表示します。`null` は未評価で、`false` は評価した結果です。`sentinel_pts` は既存の `math.MinInt64` 判定の結果です。既存ログにはこの判定項目がありません。

`frame_step_calls` の HRESULT と、別に記録される `frame_step_completions` を `engine_id`、`trace_sequence`、`utc_ns` の順序で比較します。完了通知は非同期で、JSONL 上では呼び出し結果より先に書かれることがあります。イベントに呼び出し ID はないため、複数のフレーム送りが重なる場合は個別対応を確定できません。F9 までに収集した通知を出力し、取りこぼしがあれば `dropped_frame_step_callbacks` を表示します。Microsoft の仕様では完了時に一時停止状態へ入るため、将来フレーム送りの条件を変える場合は処理中の再生操作も実機で確認します。[FrameStep の仕様](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/nf-mfmediaengine-imfmediaengineex-framestep)

`frame_observations` は、フレーム到着なし、到着したが転送できなかった場合、転送した PTS が目標の許容範囲外の場合、目標付近の PTS の転送を区別します。旧ログのフレーム記録なしは別扱いです。転送成功は共有テクスチャまでの記録です。画面上の時刻表示と録画で確認するまで、目標フレームの画面提示とは判断しません。

旧フレームが残る試行と成功する試行を同じ低速・一時停止条件で比較します。各試行で F8 前の映像、クリック先、F9 前に画面に出ている映像を録画またはタイムコードで記録し、観察時間を揃えます。初回タイムアウトの試行はシーク前の失敗として分け、HTTP の時刻と `startup-result` を照合します。

## 一時停止シークで FrameStep の有無を比較する

計測 head `20cd7897fb1d7ae5470bf9a4709d2b6660005bdb` の NucBox では、600 秒の合成 HLS をセグメント 30 以降だけ 500 ms ＋ 128 KiB/s（各リクエスト）で配信しました。新規セッションで、一時停止中に同じ目標へ単一クリックを 5 回実施しました。2 回はシーク完了フラグから約 1.3 秒後に映像を転送し、タイムコードは約 566 秒でした。残り 3 回では約 18–24 ms でフラグを消費し、FrameStep の HRESULT 0 と完了通知を観測しましたが、新しい映像の転送はありませんでした。最初の 10 秒間は毎回 5 GET、URL＋Range の追加取得は 0 件でした。2 秒ドラッグの結果は未測定です。

次の追試は同一の計測 EXE、同じ時刻表示付き 600 秒フィクスチャ、同じサーバー条件を使います。各アームで最低 5 回、先に起動と初回フレームを確認してから、一時停止中に同じ目標へ 1 回だけクリックします。各試行は新規セッションと別ログで交互に実施し、F8 前に一時停止、入力から 20 秒後に F9 を押します。この 20 秒は観測窓です。製品のタイムアウトには影響しません。

- 対照アームでは `MYGO_HLS_SUPPRESS_PAUSED_STEP` を未設定にします。比較アームでは起動前に `$env:MYGO_HLS_SUPPRESS_PAUSED_STEP = '1'` を設定します。比較アームで抑止するのは通常シーク後の単発 FrameStep です。初回映像の準備処理は別です。`player_config.suppress_paused_step` でアームを確認し、終了後に変数を削除します。
- シーク成功は、目標付近の PTS の転送と画面のタイムコードが一致し、手動で再生を指示するまで一時停止が続くことです。`step_called` と `step_suppressed` を比較し、`no_sentinel` など FrameStep の条件を満たさなかった試行は別集計します。HTTP は同じ最初の 10 秒枠で GET 件数と追加 URL＋Range を照合します。初回表示の失敗と F9 までに確認できなかった結果も記録します。
- 再生再開と新しいシークの優先は、主比較とは別に確認します。Play をできるだけ早く押し、`playback_commands` の `play` が FrameStep の呼び出し後に始まり、完了通知前に戻った試行を競合の証拠とします。Play の HRESULT と画面の進行を併記します。直後の別目標へのシークでは最後に要求したタイムコードへ進むことと、旧目標への巻き戻りがないことを確認します。実際に順序が重なる試行を取れなかった場合は競合未検証です。

## 11/29 の比較結果と次の固定シーク試験

NucBox の head `66d49887976af2e8987caadb06ea352757044804` では、同じ 600 秒 HLS を 500 ms ＋ 128 KiB/s（各要求）で配信し、未取得区間への一時停止中のシークを各 5 新規セッションで交互に試しました。通常は 3/5 回で映像が更新され、成功例はすべて `no_sentinel`、失敗 2 回は `step_called` でした。抑止側は 0/5 回で、すべて `step_suppressed` でした。成功例は PTS 566.0691977 秒、目視タイムコード 566.033 秒、転送まで約 1.88 秒でした。失敗例は位置が約 566 秒でも映像は 5.500 秒でした。URL＋Range 重複は 0 件。Play と次のシークは先の完了後だったため、競合と 2 秒ドラッグは未検証です。

`eventSeeked` はシーク中の時計を解除し、`landed` を立てます。`Frame` はシークが解除された照会でそのフラグを消費します。FrameStep 完了もウィンドウを起こしますが、新フレームを通知するのは `OnVideoStreamTick`、転送するのは `captureFrame` です。通常の一時停止では連続描画を頼まず、計測版の既定値は 50 ms ごとの追加描画です。前回の失敗はその追加描画がある状態で観測されました。通常のシーク処理は PTS をアプリの要求世代と照合していません。

次の試験は同じタイムコード入り 600 秒フィクスチャと、計測 artifact の `measure58.test.exe` を使います。新規セッションごとにログ名を変え、以前の `MYGO_HLS_SUPPRESS_PAUSED_STEP` は削除します。サーバーは次で起動します。

```powershell
python tools/issue58/hls_server.py fixture58-long --latency-ms 500 --kib-s 128 --delay-from-segment 30 --log fixed-seek-http.jsonl
```

別の PowerShell で実行します。`MYGO_HLS_FOLLOWUP` を `seek` にすると 566 秒の最初のシーク後、既存の FrameStep が成功を返した最初の描画の直後に、530 秒へ一度だけ移動します。`play` はその時点で再生を一度だけ要求します。変数を未設定にすると 566 秒へのシークだけを試します。`MYGO_HLS_PERIODIC_POLL=0` は追加の 50 ms 描画を外す比較条件です。未設定を基本条件とします。

```powershell
Remove-Item Env:MYGO_HLS_SUPPRESS_PAUSED_STEP,Env:MYGO_HLS_PERIODIC_POLL -ErrorAction SilentlyContinue
$env:MYGO_HLS_FOLLOWUP = 'seek'
$env:MYGO_HLS_URL = 'http://127.0.0.1:8765/index.m3u8'
$env:MYGO_HLS_TRACE = "$PWD/fixed-seek-player.jsonl"
.\measure58.test.exe -test.run '^TestMeasure58$' -test.v -test.timeout=0
```

最初の映像を確認し、約 5.5 秒で手動で一時停止します。F8 → F7 と押し、その後は入力せず 20 秒後に F9 を押します。`fixed-seek-start` がない試行は開始条件を満たしていません。`fixed_followup_order` が `followup_returned_before_completion` の試行は、実際に完了前に Play または新しい Seek がネイティブ呼び出しから戻っています。完了後や通知のない試行は別に記録します。長いドラッグはこの固定操作とは別条件で測ります。

```powershell
python tools/issue58/summarize.py fixed-seek-player.jsonl fixed-seek-http.jsonl --playlist fixture58-long/index.m3u8
```

`issued_seek_observations` の `issued_seek` は照会時点でアプリが発行済みの最新要求です。デコーダーのフレームに世代 ID はないため、代わりに離れた目標の PTS を照合します。530 秒を要求した後に 566 秒付近が転送された場合は `prior_target_transfers_100ns` に出ます。画面のタイムコードでも確認します。新フレームが来た時点と転送時点、照会数と HTTP 件数を比べます。GET の時間窓は発行時刻で区切り、重なった要求の因果関係までは判定しません。Play の成否には時計の進行と映像の継続、次の Seek の成否には最新目標への転送・画面表示・一時停止維持が必要です。

## シークバーの約 2 秒ドラッグを再生する

NucBox で固定シーク版 `e60abc32ec1b1126824cecdc774c74c4448113f2` を 15 回起動しました。開始できた 12 回は全て `no_sentinel` で、FrameStep や後続呼び出しは発生しませんでした。12 回とも停止を維持して画面は 566.000 秒（PTS 566.021 秒）に更新し、転送まで 1.874–2.769 秒でした。最初の 10 秒は 5–6 GET で URL＋Range の重複は 0 件でした。残りは早い停止操作 1 回、初回映像なし 2 回です。長いドラッグはこの固定シーク版では測定できませんでした。

次の版では、F7 が計測ウィンドウの `MyGoSurface` に `WM_LBUTTONDOWN`、100 ms ごとの `WM_MOUSEMOVE` 19 回、約 2 秒時点に `WM_LBUTTONUP` を送ります。シークバーのヒットテスト、押下中の値変更と製品の `Seek` は手動入力と共通です。再生位置から約 566 秒へ移動します。システムカーソルは移動せず、OS の物理デバイス、マウス加速、メッセージキューの合流は測りません。実際に送った時刻を記録し、前面・キャプチャ・予定間隔を維持できなかった試行は `pointer-abort` として分けます。

1. タイムコード入り 600 秒フィクスチャを使います。新規のプレーヤーとサーバーを試行ごとに使い、`drag-http.jsonl` と `drag-player.jsonl` は未使用の名前に変えます。無加算の基準条件と、セグメント 30 以降が 500 ms ＋ 128 KiB/s/要求の条件を用意します。後者は `python tools/issue58/hls_server.py fixture58-long --latency-ms 500 --kib-s 128 --delay-from-segment 30 --log drag-http.jsonl` で開始します。
2. 別の PowerShell で、同じ checkout と照合済みの計測 EXE を使います。

```powershell
Remove-Item Env:MYGO_HLS_SUPPRESS_PAUSED_STEP,Env:MYGO_HLS_FOLLOWUP -ErrorAction SilentlyContinue
$env:MYGO_HLS_POINTER = 'drag'
$env:MYGO_HLS_PERIODIC_POLL = '0'
$env:MYGO_HLS_URL = 'http://127.0.0.1:8765/index.m3u8'
$env:MYGO_HLS_TRACE = "$PWD/drag-player.jsonl"
.\measure58.test.exe -test.run '^TestMeasure58$' -test.v -test.timeout=0
```

3. 最初の映像を目視確認し、前面のプレーヤーで約 5.5 秒に **F8 → F7** と押します。一時停止のアームは F8 の前に停止を確認します。カーソルを窓内に置き、解放までは他の操作を行いません。タイトルの `pointer released` から 20 秒後に F9 を押します。開始できない試行も記録します。`pointer_observations.state=complete`、約 2000 ms、19 移動、`target_matches_released_position=true` を確認し、実際の最終目標と入力回数を併記します。
4. `python tools/issue58/summarize.py drag-player.jsonl drag-http.jsonl --playlist fixture58-long/index.m3u8` で解析します。`pointer_observations` は押下中と解放後の論理 Seek 数、解放から最新目標 PTS の転送までの時間、停止維持、解放後に時計と転送 PTS がそれぞれ 250 ms 進むまでの時間、解放後 10 秒の GET と URL＋Range 重複を返します。解放前に転送した場合は負の値になります。画面への表示時刻は、必要に応じてローカル録画でタイトル変化と映像の焼き込みタイムコードを比較し、転送時刻と区別して記録します。最後に `target_gets_before_trial=0` と `target_first_get_after_f8=true` で未取得の目標を確認します。

FrameStep の追試は別の新規セッションで、一時停止して `MYGO_HLS_POINTER='click'` にします。同じ入力経路・目標で一度だけ押下し、100 ms 後に離します。これを以前の手動単一クリックと比較します。はじめは追加 50 ms 描画を外し、必要ならその変数を削除して描画ありと比較します。`accepted_frame_step_calls` と `frame_step_completion_events` を集計し、どちらも観測した試行だけを候補とします。競合を測るアームでは `MYGO_HLS_FOLLOWUP='play'` または `'seek'` を設定し、`fixed_followup_order` で本当に完了前だった試行を分けます。FrameStep の条件を強制しません。解析器の合成テストは既知の順序を与えて集計を検証します。

## 修正前後の比較

修正前 `e5aca3a3e595596e69ed7907bd65ec1f3a74ef90` の NucBox 実機では、低速 HLS での 2 秒ドラッグ 6 回（再生中 3・停止中 3）で、19 回の入力移動に対し押下中の論理 Seek が 300–339 回、解放後は 0 回でした。停止中は 3/3 で解放後の転送がなく、約 35.4 秒の映像のまま停止を維持しました（目標 566.069 秒）。FrameStep 発行／完了は 92/92、83/83、79/79。再生中の目標転送は 2.128–5.297 秒、2/3 で続く転送に約 16 秒の空白がありました。F8–F9 の重複 GET は再生中 7/9/13、停止中 0、解放後 10 秒の重複は全て 0 でした。クリック試行は複数の中間目標が混ざり、対照に使えません。初回映像タイムアウトが 1 起動ありました。

修正後は押下中に時間表示とつまみだけを更新します。解放時に最後の位置を 1 回だけ送ります。途中でキャンセル、フォーカス喪失、動画の切替、別のシークや再生・停止操作があればプレビューを破棄します。FrameStep の条件は維持しています。

- 比較には修正前の [計測 artifact 15290131847](https://github.com/sh4869221b/niconico-desktop-mygo/actions/runs/46211401120/artifacts/15290131847) と、PR 記載の修正後 `MyGo-HLS-measure58-win-x64` を使います。同じ 600 秒フィクスチャ、開始約 5.5 秒、セグメント 30 以降は 500 ms ＋ 128 KiB/s/要求、追加の 50 ms 描画なし、`MYGO_HLS_POINTER='drag'`、各試行で新規ウィンドウと新規ログという条件をそろえます。再生中と停止中をそれぞれ各ビルドで 3 回以上測ります。通常版 CI artifact も別に生成します。固定入力とローカル HLS の比較には計測 artifact を使います。
- 修正後の合格条件は `logical_seeks_while_held=0`、`logical_seeks_after_release=1`、`native_seeks_while_held=0`、`native_seeks_after_release=1`、`logical_and_native_targets_match=true` です。最終の論理コマンドは `slider-release`。`seek` はアプリが `VideoPlayer.Seek` を呼ぶ直前の記録、`mf-seek` は Media Foundation の `SetCurrentTime` 実呼び出しで、HRESULT も記録します。違った場合は件数と目標を併記します。
- 解放後の最終 PTS、目視時間、再生中の進行、停止中の停止維持と目標映像、F8–F9 全体および解放後 10 秒の GET・重複を比較します。シーク回数の改善と、停止中に目標映像が出るかは別に判定します。初回映像が出ない試行は開始前失敗として残します。

## 停止中の目標映像と描画要求を切り分ける

NucBox の `c62f8810a506c2dc3cb6f4a41906f8e24ec5748d` では、同条件の 2 秒ドラッグ各 3 回で、論理 Seek・Media Foundation とも押下中 0／解放後 1、最終目標一致、HRESULT 0 でした。再生中は 4.400–4.403 秒で目標映像を転送し、3/3 が観測終了まで進行、GET／重複は各 11／0（修正前 30–39／7–13）。停止中は FrameStep 0、GET／重複は各 3／0（修正前 32／0）で、3/3 が約 20 秒間、約 5.4 秒の映像を表示していました。目標 PTS 566.069 秒の転送は F9 直前か同じ時刻帯に初めて記録され、2 回は直後に表示も更新しました。通常版で公開 `sm9` のシーク画像が出た後、停止から再開して 6.95 秒の進行を確認できなかった観測は別条件です。

通常の停止中は定期描画を要求しません。Media Foundation の `Seeked` などはウィンドウを起こしますが、`OnVideoStreamTick` は実際に `Video` を描画するフレームで呼ばれます。従来の F9 もビューを組み立て、計測を止める処理はその後です。入力と転送時刻の相関から、最初にフレームを取得可能だった時刻までは分かりません。合成テストでは、通知のない遅延フレームが放置中は照会されず、F9 または再描画で表示されることを確認しています。

前節と同じローカル素材、500 ms ＋ 128 KiB/s/要求、初回映像を確認して約 5.5 秒で一時停止、F8 → F7 で開始します。追加 50 ms 描画を外し、FrameStep 抑止と後続操作の変数を削除します。各条件を新規セッション・別ログで交互に試します。

```powershell
Remove-Item Env:MYGO_HLS_SUPPRESS_PAUSED_STEP,Env:MYGO_HLS_FOLLOWUP -ErrorAction SilentlyContinue
$env:MYGO_HLS_POINTER = 'drag'
$env:MYGO_HLS_PERIODIC_POLL = '0'
$env:MYGO_HLS_WAKE = 'f9' # redraw / idle / retry も別セッションで実行
$env:MYGO_HLS_URL = 'http://127.0.0.1:8765/index.m3u8'
$env:MYGO_HLS_TRACE = "$PWD/wake-f9-player.jsonl"
.\measure58.test.exe -test.run '^TestMeasure58$' -test.v -test.timeout=0
```

- `f9` は解放表示から約 20 秒後に F9 を一度押します。F9 を読むビューの開始前と描画処理の後にマーカーを出し、その後にプレーヤーのトレースを終了します。窓と HTTP サーバーは、解放から 26 秒以上経つまで開いておきます。サーバー側は他のアームと同じ先頭 24 秒を集計します。
- `redraw` は解放から 20 秒後に一度だけ `Window.Invalidate` を呼びます。キー入力や計測の終了は伴いません。`idle` は解放後の追加描画・入力なしで観測します。どちらも解放から 26 秒以上経ってから窓を閉じ、解析には先頭 24 秒を使います。
- `retry` は新しい通常版の経路です。初回画像のある動画で停止中にユーザーがシークし、`SetCurrentTime` が `S_OK` を返したら、特定の完了通知を待たず、1 秒間隔・最大 24 秒で描画を要求します。通常の通知による描画も引き続き使います。目標の 500 ms 以内の転送成功、新しい Seek、Play、終了で以降の要求は終了します。失敗状態のビューも追加描画を予約しません。FrameStep の処理は従来どおりです。`idle` と同様に 26 秒以上経ってから閉じます。操作競合は別セッションで、解放から約 1 秒後に Play、または停止したまま別位置をクリックします。`mf-paused-seek-poll` の `issued_seek` で旧世代が後続操作以降に出ないことを確認します。`f9`、`redraw`、`idle` では計測フラグで新しい再描画を外しています。

解析の `wake_observations` は通知、ビュー開始、目標の最初の `S_OK` と実転送、F9 のビュー内かどうか、GET 件数と重複を示します。`redraw` でも最初の新しい描画で転送できれば、F9 固有の入力処理なしでも同じ現象が起きます。`idle` で照会が無ければ、目標フレームの準備時刻は不明です。`retry` は描画だけを要求する候補なので、論理 Seek とネイティブ Seek 各 1・停止維持・追加 GET の有無を別途確認します。画面のタイムコードを併記し、初回映像の失敗は比較から分けて記録します。

### NucBox の描画対照と次の合格条件

`390a963ca720f77ece58e1126802d0bfd661a09c` の同条件では、F9 は 3/3（解放後 20.665–20.696 秒）、単発再描画は 3/3（20.001–20.002 秒）、入力なしは 24 秒以内に 0/3、旧 `retry` は要求 0 回、転送 0/3。成功例は PTS 566.0691977 秒、画面 566.033 秒。全アームで停止維持、論理／MF Seek は押下中 0・解放後 1、24 秒間に 2 GET・重複 0 でした。旧 `retry` は `no_sentinel` の照会を期限内に受けることも必要だったため、`S_OK` だけでは起動できませんでした。単発再描画は F9 固有の動作が不要であることを示します。

まず新しい `retry` を新規 3 セッションで、同じ fixture と低速条件で実行します。`wake_observations.paused_wake_armed=true`、`retry_requests` が同じ `issued_seek`、表示のタイムコードが目標へ更新、停止維持、論理／MF が押下中 0・解放後 1、GET が 2 付近で重複 0 を確認します。同じ新ビルドの `idle` 対照も実行します。GET 件数の差は再試験し、件数が増えた場合はそのまま記録します。1 秒ごとの照会数は表示を更新した時刻の上限を与えます。観測時刻はデコード完了時刻と区別します。

### GET が増えた時点と対象を調べる

NucBox の `9b602d9d9e8c3ed2f54d8e3edeeb14016c04e293` で同じ合成 F7 ドラッグを各 3 回実行すると、`retry` は 3/3 で解放後 2.004–2.006 秒に目標 PTS を転送、`idle` は 0/3 でした。画面は約 26.2 秒後に確認しました。全試行で停止維持、論理／MF Seek とも押下中 0・解放後 1、重複は 0 件でした。解放後 24 秒間のセグメント GET は `retry` 各 12、`idle` 各 2 です。ローカルの停止後再開は Play 成功、時計と転送 PTS の前進を確認しました。通常版 `sm9` はボタンと Space の両方で停止前の連続再生が成立せず、再開は判定不能です。

保存済みログでは、`retry` 各試行の 12 GET は目標フレーム初回転送前に 1、転送後に 11 と分かれました。`idle` は転送がなく各 2。すべて `Range: bytes=0-` のセグメント GET で、manifest・HEAD・同一 URL＋Range の重複はありません。分類は要求開始時刻です。転送後に要求したセグメントの再生利用や、転送バイト数の差はこの集計では未確認です。

同じ実機ログを新しい集計器で読み直せます。プレーヤーや素材の再実行は不要です。

```powershell
python tools/issue58/summarize.py retry-01-player.jsonl retry-01-http.jsonl --playlist fixture58-long/index.m3u8 --compare-cut-ms 2010
```

`wake_observations.segment_http_timeline` は最初の再描画照会、最初の目標 PTS 転送、両アームで共通の解放後 2.010 秒を境に、24 秒窓の GET 開始を分けます。目標、手前、先のセグメントと Range の種別、ステータス、完了／切断、窓内の転送バイト数を照合します。`requests` は解放からの相対時刻と目標からのセグメント番号差のみを持ち、URL やファイル名は含みません。未記録の応答と窓外の完了は区別します。`idle` に目標転送がなければ、転送前後の内訳は空で、固定時刻の内訳を比較に使います。

製品コードでは `Frame` が目標 PTS の 500 ms 以内の転送に成功した時点で、停止シーク用の描画予約を解除します。同じビューでその後に照会する `PausedSeekFrameDelay` は 0 です。ヘッドレスのビュー試験では転送後 30 秒間に追加描画がありません。通常のイベントによるビュー更新は別経路です。

`wake_observations.paused_refresh_completion` は製品と同じ 500 ms の条件を使い、その転送より後に同じシークで発生した `mf-paused-seek-poll`（タイマー対象）、`mf-frame`（理由を問わない照会）、最後の `mf-frame` より後に開始した GET を分けます。同時刻に記録された照会と転送は、プレーヤーの記録順で判定します。`player_trace_covers_24s=true` かつ `later_seek_or_play=false` の試行でタイマー照会が 0、最後のフレーム照会より後にも GET があれば、後続取得には新しい描画照会が不要だったと確認できます。これでも Media Foundation がいつ先読みを計画したかや、取得データの用途は分かりません。タイマー照会が残る場合は世代と PTS を確認します。

`SetPreload` は先読みのヒントで、読み込み済みの HLS を停止位置で帯域制限する契約はありません。`StopBuffering` はバイトストリームの機能です。この再生経路は `SetSource(URL)` で、アプリは Media Foundation 内部の HLS バイトストリームを保持していません。リレーで GET を拒否・切断する方法は再開時に必要なデータやエラー回復にも影響し得るため、この段階で帯域制御は追加しません。[Media Engine の先読みヒント](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/ne-mfmediaengine-mf_media_engine_preload) · [StopBuffering の仕様](https://learn.microsoft.com/en-us/windows/win32/api/mfidl/nf-mfidl-imfbytestreambuffering-stopbuffering)

保存済みログの判定が曖昧な場合は、同じ素材・低速条件の新規 `retry` と `redraw` を比較します。目標転送後 3 秒間に絞って、追加照会なしの試行で開始した GET、目標からのセグメント番号差、実際の送信バイトを比較します。再描画条件の転送が解放後 20 秒付近でも、両アームとも解放後 24 秒の窓に収まります。停止維持、Seek 1 回、通常の Play 後に時計と転送 PTS の両方が進むことは別の試行で確認します。

### 通常の Pause → Play を別に確認する

通常版 `sm9` では位置と画面が 1.3800027 秒のまま 6.198 秒間進まなかった観測があります。UI の再生ラベルはプレーヤーの操作意図を示し、映像や時計の前進を確認する値ではありません。通常経路は選択された Play を `IMFMediaEngine::Play` へ渡します。`sm9` の観測にはネイティブの HRESULT・通知・転送 PTS が揃っておらず、停止シークと同じ原因か、Play 認識・デコーダー・配信のどこで止まったかは未特定です。

1. 通常版の隔離プロファイルで公開 `sm9` を新しく開き、シークや停止の前に初回映像と、続く 8 秒間の時計・映像を確認します。表示された段階（配信準備、最初の映像待ち、再バッファ）と、失敗した場合は UI の要約と HRESULT／HTTP ステータスだけを記録します。公開 `sm1097445` を独自プレーヤーで、`sm9` を公式 WebView でも別ウィンドウで試すと、動画固有、公式配信、独自再生経路を切り分けられます。URL のクエリ、Cookie、配信ログは共有しません。
2. 独自プレーヤーの連続再生を確認できた試行でだけ、通常のボタンで停止し 2 秒待ってから再生し、ボタン文言、バッファ表示、時計、映像の変化をその後 8 秒観測します。同じ動画の新しいセッションで Space も比較します。時計と異なる時刻の映像がともに進むことを合格とします。
3. ローカル経路では条件を分けて `Remove-Item Env:MYGO_HLS_POINTER,Env:MYGO_HLS_FOLLOWUP,Env:MYGO_HLS_SUPPRESS_PAUSED_STEP -ErrorAction SilentlyContinue`、`$env:MYGO_HLS_WAKE='resume'`、`$env:MYGO_HLS_PERIODIC_POLL='0'` とし、同じ計測 EXE を別ログで起動します。進行中に F8 → Pause → 2 秒待機 → Play → 8 秒観測 → F9。F7 は使いません。`summarize.py` の `resume_observations` でネイティブ呼び出し有無・HRESULT・`playing`/`waiting` 通知と、時計と転送 PTS の両方が 250 ms 進んだ時刻を照合します。ここで再現しても、公開経路と同種かは別途比較します。

| 条件/試行 | Seek 数 | segment GET 数 / 重複 URL+Range 数 | 最終 Seek →位置が連続進行するまで ms | 目視/音声の再開 ms | エラー |
|---|---:|---:|---:|---:|---|
| baseline / playing-drag-1 | 未測定 | 未測定 | 未測定 | 未測定 | 未測定 |

サーバー帯域は **各 HTTP リクエスト単位**。並列取得の合計帯域は上限を超え得る。
サーバーの response.elapsed_ms はネットワーク取得時間で、再生再開時間ではない。
同一 URL+Range の追加取得は F8〜F9 区間内で数えます。ドラッグ解放の時刻には録画、デコーダーへ指示した時刻には最後の Seek のログを使います。
バッファ枯渇・エラー・最初から再生不能も失敗として残し、成功試行だけを選ばない。

- [x] Cloud: fixture HTTP/Range/ルート外アクセス拒否の自動検証
- [x] Cloud: 通常 Go テスト、Windows 測定テストのクロスコンパイル
- [x] NucBox: 0/100 ms の短いドラッグと 500 ms の初回フレーム失敗を記録
- [ ] NucBox: 未取得区間の約 2 秒ドラッグ、帯域制限、再生中と停止中の比較
- [ ] 問題が再現した場合のみ製品修正と同条件での回帰比較

終了時はサーバーを Ctrl+C で止め、測定ウィンドウを閉じます。設定した変数は `Remove-Item Env:MYGO_HLS_URL,Env:MYGO_HLS_TRACE,Env:MYGO_HLS_POINTER,Env:MYGO_HLS_FOLLOWUP,Env:MYGO_HLS_PERIODIC_POLL,Env:MYGO_HLS_SUPPRESS_PAUSED_STEP,Env:MYGO_HLS_WAKE -ErrorAction SilentlyContinue` で削除します。
システムの回線設定や防御設定は変更しない。
