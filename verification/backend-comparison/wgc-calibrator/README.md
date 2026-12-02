# WGC の合成自窓校正

Windows x64 の独立した正常対照。生成した合成連番 0–89 を固定 360×208 px の自窓だけに表示し、自窓の HWND だけを WGC に渡す。取得対象の指定・選択はなく、カーソルが無効であることを開始前に読み返す。WGC の境界枠には触れない。必要なライブラリは Windows 標準の D3D11、DXGI、WinRT、WGC と Go 標準ライブラリ。対応する Windows 10/11 の対話デスクトップ、D3D11 アダプター、WGC の自窓取り込みとカーソル設定 API が必要。API 失敗や取り込み寸法の相違はローカル JSON の `native_failure` に記録される。[自窓を渡す Windows API](https://learn.microsoft.com/en-us/windows/win32/api/windows.graphics.capture.interop/nf-windows-graphics-capture-interop-igraphicscaptureiteminterop-createforwindow)

## Windows で正常対照を一回実行

検証ブランチの指定コミットをチェックアウトしたディレクトリを使う。利用が確認済みの対話デスクトップで、固定の表示条件のまま、合成窓を覆ったり移動したりせずに一回実行する。60 Hz を前提に従来と同じ 60 fps の連番を選ぶ。Go の版はリポジトリの `go.mod` を確認する。

```powershell
$kit = Join-Path $PWD 'verification\backend-comparison'
$exe = Join-Path $env:TEMP 'MyGoWgcCalibrator.exe'
$ledger = Join-Path $env:TEMP 'mygo-wgc-synthetic-local.json'
go build -trimpath -o $exe ./verification/backend-comparison/wgc-calibrator
if ($LASTEXITCODE -ne 0) { throw '校正器のビルドに失敗' }
Get-FileHash -Algorithm SHA256 $exe
$lines = & $exe -fps 60
$nativeExit = $LASTEXITCODE
if (-not $lines) { throw "校正器が台帳を返しませんでした (exit $nativeExit)" }
[IO.File]::WriteAllLines($ledger, [string[]]$lines, [Text.UTF8Encoding]::new($false))
python (Join-Path $kit 'compare_wgc_boundaries.py') $ledger
$reviewExit = $LASTEXITCODE
"native=$nativeExit review=$reviewExit"
```

- ネイティブ終了コード 0 は `matched-self-window-normal-only`。90 個の生成と `S_OK`、両方のマーカーによる全 ID の昇順取得、取得・返却と時計の健全性、閉鎖を要求する。先頭の認証済み準備画像と同一 ID の連続取得は許容する。
- ネイティブ終了コード 2 は `unknown`。照合器の終了コード 0 は台帳を判定できたことを示す。採用判定ではない。台帳・時計の条件が不足すると、照合器も終了コード 2 になる。
- 共有する場合は Git と EXE のハッシュ、実行した fps、終了コード、観測したユニーク件数、該当 ID の判定に絞る。JSON は合成診断専用で、EXE とともにローカルに置く。

これは正常対照一条件の校正。保持、通知欠落、遮蔽、取得停止、MyGo の窓での観測器の適用範囲、MF 対 libmpv の採用は [既存の判定手順](../README.md) に従う。将来取り込み上限を検討する場合は、安定した同一 60 Hz 環境で別の `-fps 30` 正常対照から始められる。各試行とも 90 個全てを求める。

## 境界の記録

1. 画素生成、D3D11 バックバッファへの更新提出、同じ更新後の GPU イベント完了の観測時刻、DXGI Present 前後と HRESULT を記録する。GPU イベントは待たず、観測できなければ省略する。生成、GPU 完了の観測、Present 成功は別々の証拠になる。[D3D11 イベント問い合わせ](https://learn.microsoft.com/en-us/windows/win32/api/d3d11/ne-d3d11-d3d11_query) · [DXGI Present](https://learn.microsoft.com/en-us/windows/win32/api/dxgi/nf-dxgi-idxgiswapchain-present)
2. WGC は専用スレッドでポーリングし、コールバックを設けない。成功した取得ごとに取得番号、元の `SystemRelativeTime`、取得と返却の QPC を記録する。必要な合成マーカー領域だけをステージングへコピー提出し、取得フレームを返却する。元のサーフェスを保持せず、返却後に別テクスチャを待たない Map で読み、同じ取得番号に読み戻しとデコードの時刻を記録する。リングが満杯ならその取得の読み戻し欠落を記録する。[WGC フレームの取得と返却](https://learn.microsoft.com/en-us/windows/apps/develop/media-authoring-processing/screen-capture#acquire-capture-frames)
3. 両側の QPC 周波数を開始と終了で照合する。WinRT の 100 ns の時刻を QPC tick に変換し、同一時計軸とタイムスタンプの順序、先行 1 ms 以下、古さ 2 s 以下を確認する。メディアアンカーは使わない。各マーカーは同じ画像内の二つの行に、別のタグと検査値で置く。一方の行が読めない場合、もう一方で同じ取得の ID を識別できるときだけ取得後の判読欠落を示せる。[WinRT TimeSpan](https://learn.microsoft.com/en-us/uwp/api/windows.foundation.timespan) · [QPC](https://learn.microsoft.com/en-us/windows/win32/sysinfo/acquiring-high-resolution-time-stamps)

`S_OK` と GPU 完了だけで DWM がその ID を選んだかは決まらない。ID を帰属できないステージング欠落や、Present 成功から WGC 取得までの観測の空白は原因不明とする。この校正で扱うのは合成画素の記録であり、物理的な提示や聴取音は対象外。
