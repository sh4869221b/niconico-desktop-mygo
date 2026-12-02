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
| 待機とイベント | `poll_phase` は 0 がロード、1 が停止、2 がシーク、3 が先行再生。`ready_state` と `event` の 10（メタデータ）、11（データ）、17（シーク完了）、1007（フレーム送り完了）、1009（初回フレーム通知）を照合する。 |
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
