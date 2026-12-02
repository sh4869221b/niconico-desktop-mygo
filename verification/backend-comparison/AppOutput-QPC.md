# MF と libmpv のアプリ出力を同じ QPC で比較する

30 fps と60 Hzの新しい比較対照は [30 fps メトロノーム手順](AppOutput-Metronome30.md) を使う。

同じ Windows x64 診断 EXE と固定 1920×1080/60 fps の合成 HLS を使う。対象は MyGo が新しい映像を含む描画を提出し、そのスワップチェーンが Present の結果を返すまで。WGC を起動せず、既存の WGC 採用手順は別に適用する。旧版の矩形拒否から再確認する場合は、[無注入 MF を一回実行する手順](AppOutput-Geometry.md)を先に使う。 無注入 MF で描画矩形を通過した後に連番が欠ける場合は、[MF の境界ごとの診断](AppOutput-MF-Stages.md)を使う。

## 同じ境界で得られる記録

MF と libmpv は、ともに BGRA の共有テクスチャを MyGo の D3D11 描画に渡す。描画命令の映像インスタンス、テクスチャとクリップを確認し、新しい合成画像バージョンなら、キー付きミューテックスを保持している間に同じテクスチャのマーカー2行（計7,680バイト）をステージングにコピー提出する。後続の UI 描画で待ちなしの Map を試し、白黒ガードと上下補数を照合する。診断は GPU を待たず、読み戻しが間に合わない場合は `unknown`。画像はファイルに保存しない。

- `marker` は実際の描画で参照した映像の合成 ID。`marker_source_pts_ns` はその ID の元素材上の正規化時刻（`floor(ID × 10⁹ / 60)`）。保持フレームは同じ元素材時刻を示す。エンジンの再生位置や、libmpv のフレーム目標時刻を PTS として代用しない。
- `draw_qpc` は当該スワップチェーンへの描画命令提出後、`present_enter_qpc` / `present_return_qpc` は Present/Present1 の呼び出し前後。HRESULT と試行回数を同じ提出番号で記録する。予定描画、呼出間隔だけ、描画を含まない通知を映像更新として数えない。
- 同じ画像バージョンの再描画、映像バッチを含まない UI 描画、新しい画像バージョンでの同じ内容 ID を区別する。通常対照での意図しない同じ内容 ID、逆順、連番欠落、欠けた／破損したマーカー、Present の再試行や `S_OK` 以外、時計や描画矩形の異常は `unknown`。
- 記録は `diagnostics/v0111-native-qpc` と同じく OS の QPC を直接読む。古い試験の UI コールバックやライター提出だけでは映像内容を特定できないため、新しい二重マーカー照合を使う。QPC の連続2読取りの中央値、矩形検査・コピー提出・Map・判読を囲む CPU 経過時間の合計と回数を記録する。後者は GPU コピー、ドライバやほかの UI への影響、計測全体の増分を含まない。後日の負荷比較は同じ EXE のフラグなし対照と別に行う。

Present の `S_OK` は API の受理を示す。Microsoft の `GetLastPresentCount` は呼出回数、`GetFrameStatistics` は最後のサンプルで、表示側の `PresentCount` と呼出回数は一致するとは限らない。複数モニターなどの制約もある。対応する flip スワップチェーンで、同じ Present を一意に照合できた対象だけなら表示側統計を別に評価できるが、この短い診断では両方式で全 ID の完了を安全に追う保証がない。`GetFrameStatisticsMedia` もフレームごとの照合保証を追加しない。指標はアプリ出力まで。DWM が選んだフレーム、物理表示、聴取音、A/V 同期は未判定。[GetLastPresentCount](https://learn.microsoft.com/en-us/windows/win32/api/dxgi/nf-dxgi-idxgiswapchain-getlastpresentcount) · [GetFrameStatistics](https://learn.microsoft.com/en-us/windows/win32/api/dxgi/nf-dxgi-idxgiswapchain-getframestatistics) · [DXGI_FRAME_STATISTICS](https://learn.microsoft.com/en-us/windows/win32/api/dxgi/ns-dxgi-dxgi_frame_statistics) · [GetFrameStatisticsMedia](https://learn.microsoft.com/en-us/windows/win32/api/dxgi1_3/nf-dxgi1_3-idxgiswapchainmedia-getframestatisticsmedia)

## 最初の短い対照

Windows の設定とアクセス条件は既存のまま。Go、Python、FFmpeg（libx264/AAC と ffprobe）、照合済み v0.42.0 の DLL の準備、別々の一時プロファイル、固定窓矩形、コメント・音量・等速・通常終了は[既存の比較手順](README.md)に従う。ソースはこのファイルがある検証ブランチの指定 SHA を使う。既存 README にある別候補のチェックアウトと、WGC の起動はこの試行では使わない。

```powershell
$kit = Join-Path $PWD 'verification\backend-comparison'
$out = Join-Path $env:TEMP ('MyGo-output-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory $out | Out-Null
$normal = Join-Path $out 'hls-normal'
$hold = Join-Path $out 'hls-hold'
$exe = Join-Path $out 'MyGo-output.exe'
$env:CGO_ENABLED = '0'
$env:GOARCH = 'amd64'
go build -mod=readonly -trimpath -tags 'mygo_experiment_mpv,mygo_compare_danmaku,mygo_compare_output' -ldflags=-H=windowsgui -o $exe .
if ($LASTEXITCODE) { throw 'Build failed' }
$exeHash = (Get-FileHash $exe -Algorithm SHA256).Hash.ToLowerInvariant()
python (Join-Path $kit 'make_fixture.py') $normal
if ($LASTEXITCODE) { throw 'Normal fixture failed' }
python (Join-Path $kit 'make_fixture.py') --hold200 $hold
if ($LASTEXITCODE) { throw 'Hold fixture failed' }
python (Join-Path $kit 'analyze_output.py') --check-controls $normal $hold
if ($LASTEXITCODE) { throw 'Synthetic control verification failed' }
```

`--check-controls` は予想どおりの動画 ID を符号化後に読み返し、両素材の AAC パケットの SHA-256 とタイムスタンプが同じこと、10秒付近で AAC が途切れないことを確認する。601番目から12フレーム（ID 600–611、200 ms）の映像を ID 599 で保持し、ID 612 から再開する。AAC 確認は素材についてで、MF/libmpv の再生中の音声連続性は別途検証が必要。

既存の `Start-ComparisonLane` の環境変数・一時プロファイル・素材／EXE 照合を使い、`Start-Process` の引数を次の順にする。DLL の SHA は既存 `pair.json` で照合する。別ゴルーチンに回る uncapped Present はこの診断では採用外。`MYGO_UNCAPPED` を設定していない試験プロセスを使う。

```powershell
$motion = Join-Path $out ($lane + '-danmaku.json')
$trace = Join-Path $out ($lane + '-output.json')
Start-Process $exe -ArgumentList '--libmpv-fixture', ('"' + $fixture + '"'), '--diagnostic-output', ('"' + $trace + '"'), '--diagnostic-danmaku-on', ('"' + $motion + '"') -PassThru
```

まず `$fixture = $normal` を固定して MF → libmpv を各1回。既存の `window_rect.py` で外枠とクライアント座標を確かめ、同じモニター、DPI、リフレッシュと弾幕位置を維持する。各素材の再生完了後に通常終了してから次のプロセスへ進む。JS/Python 等による追加の映像キャプチャは不要。結果の照合は以下の通り。

```powershell
python (Join-Path $kit 'analyze_output.py') --fixture $fixture --trace (Join-Path $out 'mf-output.json') (Join-Path $out 'libmpv-d3d11-output.json') --motion (Join-Path $out 'mf-danmaku.json') (Join-Path $out 'libmpv-d3d11-danmaku.json')
```

両方式で同じ EXE、素材、QPC 周波数、描画領域と映像のクワッド、元の Windows 設定と有効な弾幕条件を確認する。通常対照が両方 `control: matched` の場合に限り、独立した新規一時プロファイルと JSON パスで `$fixture = $hold` の一対を各1回行う。通常対照が不明の場合は欠けた境界や条件を確認する。この時点では長尺や別入力へ進まない。

### 数値の読み方

素材8秒以上18秒未満の正規化 ID を対象に、通常は600個、保持では保持を除く588個の新しい映像 ID と後端の採取を求める。同じ画像を使った追加描画に関係なく、連続する新しい映像 ID 間の提出・Present 入口・戻りの間隔、提出と戻り間隔の p95、Present 呼出時間の p95、最大間隔を読む。通常は150 ms 以上の Present 戻り間隔が0件なら合格。保持は ID 599 → 612 だけに150–350 ms の間隔があれば合格。理想値は約216.7 msで、通常の1フレーム分16.7 msを引いた値が約200 ms。150 msは短い正常／注入対照の検出境界で、物理表示や小さな引っかかりについての閾値ではない。

`measured-app-output-pair` は有効なアプリ出力台帳が揃ったことを示す。両側の `control` も確認し、どちらかが `unknown` や `gap-observed` なら対照合格として扱わない。JSON、生成 HLS と EXE は端末内に置き、共有する場合は SHA、条件、採否と集計値を用いる。
