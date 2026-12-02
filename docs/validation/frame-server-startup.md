# Frame Server の初回映像回帰

親は公開候補 `48fe3ad638a6d7e09f1e4b30e48622a2ea7759dd`。この修正はローカルの `experiment/mygo-frame-server-startup` に置く。

## Cloud で切り分けた経路

NUCBOX の報告では同じ計測 EXE・合成 HLS で従来方式の初回映像は 1.116 秒だった。分離方式では HLS セグメント 7 件を受信し、UI 更新が続いたが、転送記録 0 件のまま初回映像がタイムアウトした。既存の転送記録は共有テクスチャの作成後に始まるため、この観測だけでは Media Foundation の初期化、フレーム照会、共有テクスチャ作成のどこで止まったか確定できない。

コード上で再現できた停止経路は、無音の先行再生で最初の tick を消費したあと、目標に時刻を戻しても `SEEKED` が届かない場合。旧分離版は `IsSeeking=0` と目標時刻の停止を観測できる状態でも、通知待ちから抜けられず、既存のフレーム送りまで進めない。回帰試験は初回位置 0 秒と 2 秒でこの通知の欠落を模擬する。元の通知条件では両方とも失敗し、修正後は次の有効なフレームで準備を完了する。

分離方式に限り、戻しシークの終了通知がなければ、`IsSeeking=0`、一時停止、目標に一致する時計を確認して既存のフレーム送りを許す。時計とフレーム PTS の許容範囲、成功した転送と表示が必要な条件、製品の初回映像期限 20 秒は同じ。専用スレッドでは COM の MTA 初期化を先に行い、次に MF の初期化へ進む。MTA と共有テクスチャの受渡し方式は従来の分離案のまま。COM 順序と通知待ちのどちらが実機症状に関与したかは Windows 上の計測で確認する。

## Windows 上での再現・判定

Go 1.27.4 を使う。[合成 HLS の生成・配信手順](frame-server.md#nucbox-での比較) で 90 秒の素材を 640×360 と 1280×720 の2画質にし、同一のループバックサーバーを両モードで使う。音量と表示設定には試験用の一時ディレクトリを使う。

```powershell
$env:CGO_ENABLED = '0'
go test -mod=readonly -tags mygo_frameserver -run '^TestFrameServer' github.com/egoist/mygo/ui/video
if ($LASTEXITCODE) { throw 'Frame Server regression test failed' }
go test -mod=readonly -tags mygo_frameserver -c -o frame-server-startup.test.exe .
if ($LASTEXITCODE) { throw 'Frame Server test build failed' }
$env:MYGO_FRAME_LOW_URL = 'http://127.0.0.1:8765/low/index.m3u8'
$env:MYGO_FRAME_HIGH_URL = 'http://127.0.0.1:8765/high/index.m3u8'
$env:MYGO_FRAME_DELAY_MS = '0'
$env:MYGO_FRAME_STARTUP_ONLY = '1'
foreach ($mode in @('independent', 'baseline', 'independent')) {
    $env:MYGO_FRAME_SERVER = $mode
    .\frame-server-startup.test.exe -test.run '^TestFrameServerNativePlayer$' -test.v -test.timeout=45s
    if ($LASTEXITCODE) { Write-Warning "$mode startup failed" }
}
```

毎回別プロセスで起動する。最初の独立方式は、同プロセスで従来方式が MF を起動した後に試す場合と区別する。ウィンドウを表示したままにする。起動専用モードでは、製品入口の初回映像の提示か、製品側の初回映像エラーでテストが閉じる。外側の 45 秒は起動試験プロセス用。差分の合格条件は、起動試行の `Width` と `Height` が正で `Failure` が空、同じエンジンで `engines.Success` が 1 以上。映像の内容と弾幕、音は `MYGO_FRAME_STARTUP_ONLY` を外した手動試行で確認する。

`frame-server summary` の `startup` はエンジン ID ごとにステージと値を数える。ID 0 は専用スレッドがエンジンを作る前の初期化。

| 段階 | 期待する計測と停止時の見方 |
|---|---|
| COM と MF | 分離方式は `com` の値が 0 または 1、続けて `mf_begin` と `mf_ready`。次にエンジン ID で `set_source` が出る。 |
| 待機とイベント | `poll_phase` は 0 がロード、1 が停止、2 がシーク、3 が先行再生、5 が停止完了待ち。`ready_state` と `event` の 10（メタデータ）、11（データ）、17（シーク完了）、1007（フレーム送り完了）、1009（初回フレーム通知）を照合する。 |
| フレーム候補 | `tick` の 0 は新規フレームあり、1 は新規フレームなし。`restore_seek` の後に `seek_observed` が出れば、通知なしの復帰条件を通った。`frame_step` はフレーム送りの HRESULT。`capture_candidate` は停止・時計・PTS の条件を満たしたフレーム。 |
| 共有テクスチャと表示 | `missing_video_size` は転送前に映像寸法が得られなかった回数。`shared_texture` の値が 0 なら面の作成失敗、1 なら作成成功。`first_transfer` と `engines.Success` を `attempts.Width/Height` と照合し、GPU への転送とウィンドウの初回表示を分ける。 |

- [Media Foundation の初期化](https://learn.microsoft.com/en-us/windows/win32/medfound/initializing-media-foundation)
- [シーク完了通知](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/nf-mfmediaengine-imfmediaengine-setcurrenttime)
- [フレームの利用可否を確認する API](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/nf-mfmediaengine-imfmediaengine-onvideostreamtick)

## 起動専用試験と通常表示を比較する追加診断

親 `b7f3043f61df20849e798e08ab3ee5ee4da832e3` の NUCBOX 試行では、起動専用は分離 2/2、従来 1/1、通常表示は従来が初回表示に成功した。通常表示の分離試行ではシーク通知後に `tick` が 1089 件、`capture_incomplete` が 1088 件で、`capture_candidate`、共有テクスチャ作成、GPU 転送はいずれも 0 件だった。

`capture_candidate` は停止中の時計と PTS の条件を通過した直後、共有テクスチャ処理の前に記録する。この試行の `capture_incomplete` は時計・PTS の判定で生じた。親の集計は時計・PTS のどの条件が外れたかを記録していない。同じ計測 EXE の `MYGO_FRAME_STARTUP_ONLY` は表示かエラーの後で自動的に閉じるための設定で、初回結果までの描画やポーリングは共通。試行の成功差はこの設定自体からは説明できない。

診断版の `startup.<engine ID>.capture_incomplete` は、不成立の条件をビット和にして出現回数を数える。同じ tick で外れた条件は同じキーに含まれる。回数の合計は親の `capture_incomplete` と同じ意味を持つ。新たな時計、PTS、配信先、アカウントの値は記録しない。

| ビット値 | 不成立の条件 |
|---|---|
| 1 | 時計が NaN または無限大 |
| 2 | 時計が目標より 16 ms を超えて手前 |
| 4 | 時計が目標より 16 ms を超えて先 |
| 8 | PTS が負 |
| 16 | PTS が目標より 250 ms を超えて手前 |
| 32 | PTS が目標より 100 ms を超えて先 |
| 64 | 時計・PTS を通過したが映像を取得できなかった。この場合は `capture_candidate` が記録され、映像寸法、共有面、転送の集計で次の段階を判別できる。 |

たとえばキー `36` は時計と PTS が両方とも目標より先だった回数。条件が外れた理由が判別できるまで現在の許容範囲と 20 秒の初回映像期限を使う。

同じ合成 HLS・同じ EXE・0 ms の転送待ちで各回を別プロセスとして通常表示を先に試す。映像が出るか製品側の初回映像エラーが表示されてから閉じる。次に起動専用を試す。出力の `startup_only` と `mode` でモードを確認し、共有する結果は `capture_incomplete` の分類件数、`capture_candidate`、`first_transfer`、表示の成否に絞る。

```powershell
# 先の手順と同じビルド、合成 HLS の URL、転送待ち 0 ms を使用
$env:MYGO_FRAME_SERVER = 'independent'
Remove-Item Env:MYGO_FRAME_STARTUP_ONLY -ErrorAction SilentlyContinue
.\frame-server-startup.test.exe -test.run '^TestFrameServerNativePlayer$' -test.v -test.timeout=45s
$env:MYGO_FRAME_STARTUP_ONLY = '1'
.\frame-server-startup.test.exe -test.run '^TestFrameServerNativePlayer$' -test.v -test.timeout=45s
```

Cloud のヘッドレス試験は通常の `ui.Video` と非同期 Frame Server を使い、時計のみ、PTS のみ、両方を外した合成 tick で準備中のままになり、有効な tick を受けたときに映像が渡ることを検証する。Windows の時計と PTS の不成立分類は実機で採取する。

## 時計の先行が続く場合の再整合候補

親 `3f60b2dc7776d304622e2b689e1cf77ee3a47b19` の NUCBOX 試行では、同じ合成 HLS の分離方式が通常表示・起動専用とも 20 秒で失敗した。通常表示の tick 1084 件に対し時計先行が 1082 件、起動専用は 1085 件中 1085 件だった。両方とも PTS 条件違反、転送候補、GPU 転送は 0 件。COM・MF 初期化と `SEEKED` は成立した。この分類で停止箇所は時計判定まで絞れた。実機で Pause が完了した順序や、再シークで時計が戻るかは未確認。

旧コードでは無音の先行再生を `Pause` で止め、直後の時計でフレームを取得できないと直ちに目標へシークした。Media Foundation の `Pause` と `SetCurrentTime` は非同期で、停止直後の `GetCurrentTime` はフレーム精度にならないことがある。また、戻しシークの完了後、毎回フレームがあって PTS だけ正しいと、時計判定に落ち続けても既存のフレーム送りには進まない。[Pause と時計の仕様](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/nf-mfmediaengine-imfmediaengine-pause) · [シーク通知の仕様](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/nf-mfmediaengine-imfmediaengine-setcurrenttime)

分離方式では Pause のあとに停止中かつシーク中でないことを確認してから戻しシークを発行する。さらに現在のシークの発行前に控えた通知数を使い、フレーム照会の**前に**完了を観測できた tick だけを時計再整合の判定に使う。停止状態で、フレーム PTS が適合しているのに時計だけが先行する tick が同じシークで2回続いたら、元の目標に1回だけ再シークする。通知は Media Foundation からシーク ID を伴わず到着するため、ローカル世代の記録は同一エンジン内の発行順と観測順を表す。受け入れには従来どおり時計 16 ms、PTS の範囲、転送成功を必要とし、初回期限は 20 秒。

Cloud 回帰試験の位置と順序は次のとおり。33 ms は合成テスト値。

| 順序 | MF を模した状態 | 期待する結果 |
|---|---|---|
| 1 | Pause の呼び出しが成功しても `IsPaused=0` | 戻しシークを待機 |
| 2 | `IsPaused=1`、シーク中でない | 元の目標 0 秒または 2 秒に世代 1 を発行 |
| 3 | 時計が目標 +33 ms、PTS は目標。照会中に `SEEKED` が到着 | 転送も再整合も行わない |
| 4 | 照会前に `SEEKED` を観測済み。停止中に時計だけ先行する tick が同じ世代で2回続く | 同じ目標に世代 2 を発行 |
| 5 | 世代 2 でも時計だけが先行し続ける | 転送せず追加の再整合を発行しない |
| 6 | 照会時の時計と PTS がともに元の目標に合致 | 転送成功後に初回表示を許可 |

2 秒のケースは画質切替などで保存した位置が指定される場合を模す。Windows では通常表示・起動専用を同じ合成 HLS で各3回再試行する。通常表示では初回成功後に再生中・停止中の画質切替も行い、時刻表示と停止状態を確認する。既存の試験コマンドを使い、`preroll_pause_pending`、`preroll_pause_confirmed`、`seek_generation`、`clock_ahead_after_seek`、`clock_realign`、初回の転送と表示の件数を照合する。停止完了待ちが発生した試行では `preroll_pause_pending` と `preroll_pause_confirmed` が出る。時計が戻らなければ 20 秒の失敗として扱う。実機でこの候補の再生は未確認。

## 再シーク後も時計だけが先行する場合の集計

親 `cd0985df130489346609097c52dccdfbcf90ed8f` の NUCBOX 試行では、通常 UI と起動専用がそれぞれ 2/3 回で初回表示に成功した。成功4回の初回表示は 741〜963 ms で再整合の発行はなかった。各モードの失敗回では再シークが1回完了し、その後も時計先行の拒否が1086件、転送候補は0件だった。この集計からは時計値の変化は読めない。

分離方式のワーカーは、`OnVideoStreamTick` の PTS と、停止・シーク中の検査後に同じ Media Engine から読んだ `GetCurrentTime` を初回表示判定に使う。準備中に UI に渡す `Position` は要求した目標で、`ConfirmedPosition` は未確定。画質を切り替えると新しいエンジンになる。MF の `Pause` とシークは非同期で、停止後の時計はフレーム単位で正確とは限らない。`SEEKED` は完了通知で、PTS や要求 ID を運ばない。[停止時の時計](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/nf-mfmediaengine-imfmediaengine-getcurrenttime) · [フレーム PTS](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/nf-mfmediaengine-imfmediaengine-onvideostreamtick) · [Media Engine 通知](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/ne-mfmediaengine-mf_media_engine_event)

追加診断は計測の受信側が登録されている場合にだけ動く。シーク世代ごとに既存の読取りを250 ms 間隔で抽出し、各エンジンの `startup` に分類別の件数を出す。キーはローカルシーク世代で、`0` はシーク発行前。記録は世代の終了・初回提示・終了時にまとめて行う。時計と PTS の実値は直前の比較にだけ使い、出力は件数のみ。追加の MF 呼び出し、比較用のタイマー、サンプルごとの割り当てはない。

| 観測 | 診断の読み方 |
|---|---|
| 時計が先へ動く | `clock_forward` と `clock_backward` を `clock_pairs` と照合する。これは `GetCurrentTime` の観測値の比較で、再生音が進んだことまでは示さない。 |
| ずれたまま固定 | `clock_unchanged_ahead_pts_ok` は、PTS が妥当で、時計だけが目標より先のまま同じ値だった比較の件数。`clock_pairs` と等しければ、その世代の比較はすべて固定先行だった。 |
| 時計と PTS の動きが乖離 | `clock_changed_pts_fixed` と `clock_fixed_pts_changed` は、一方の値が変わりもう一方が固定だった件数。プラットフォーム内の時計の実体や、どちらの値が正しいかまでは公開 API から判別できない。 |
| 通知境界をまたぐ | `clock_sample_across_pause_call` は tick 後に Pause を呼んだ観測。`clock_sample_crossed_notification` は tick と時計の読取りの間、`clock_pairs_split_by_notification` は連続する観測の間に通知を確認した件数。`clock_sample_before_seeked` はそのローカル世代の発行後にまだ完了通知を観測していない件数。いずれも値の比較から外す。 |

`clock_samples` に比べ `clock_pairs` が少ない場合、動きを判定できる材料が不足している。別エンジンと別のローカルシーク世代は比較しない。MF の公開通知とフレーム PTS には媒体内部の世代 ID がないため、通知がまたがっていないサンプルでも内部の古いフレームや別時計を完全には除外できない。許容値、初回20秒の期限、再整合の回数に変更はない。Cloud の合成試験は分類、通知境界の除外、集計のリセット、割り当てなしを確認した。Windows 実機でこの診断の集計は未取得。
