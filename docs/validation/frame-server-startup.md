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
