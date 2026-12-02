# 操作なしで通常 GUI のゲスト比較を一対行う

比較用 Windows x64 ビルドと `MYGO_COMPARE_NATIVE_UI=1` に、`--diagnostic-guest-play <公開動画 ID>`、`--diagnostic-run-dir <新規の絶対ディレクトリ>` を明示する。URL、再生位置付き ID、相対パス、UNC パス、既存ディレクトリは受け付けない。実行先には端末内のドライブを使う。`--diagnostic-auto-geometry` はこの起動にだけ使う追加指定。通常のタイトル・再生ボタン・キーボード操作での起動は従来どおり。

この起動は新しく作ったディレクトリ内にだけ分離したアプリプロファイルを作る。通常 GUI の最初の描画と初期化を待ち、公開詳細が正しく読み込まれた後に通常の「再生」ボタンと同じ `openPlayer` を一回呼ぶ。通常のゲスト API と HLS 許可を使い、失敗時はその試行を終了する。アカウント情報の読み取りやログイン操作を行わない。最初から標準の高画質設定でゲストに許された最高の映像・音声の組を一つ要求し、弾幕、一覧、追従を有効にする。履歴の記録は分離プロファイル内で無効。

## Windows での準備と起動

実行の許可済み環境で、[比較ビルドと DLL の既存照合手順](AppOutput-Native-UI-Comparison.md)を使う。ゲストで利用できる同じ公開入力を選び、同じ EXE の SHA-256、モニター、CPU/GPU 観測条件、音声出力先、60 Hz を固定する。`sm22327294` の公開長さは23:59で、先頭12分を使える。起動前に端末での許可を確認し、許可が未確認なら試行を始めない。

```powershell
$env:MYGO_COMPARE_NATIVE_UI = '1'
Remove-Item Env:MYGO_COMPARE_NATIVE_GEOMETRY, Env:MYGO_NATIVE_BACKEND, Env:MYGO_UNCAPPED -ErrorAction SilentlyContinue
$videoID = 'sm22327294'
$mfRun = Join-Path $out 'mf-guest-run' # 親 $out のみ存在させる
$app = Start-Process $exe -PassThru -ArgumentList '--diagnostic-guest-play', $videoID, '--diagnostic-run-dir', ('"' + $mfRun + '"'), '--diagnostic-auto-geometry'
```

この後は再生と終了のクリックを行わない。`ready.json` と `geometry.json` が揃ったら、同じ PID を指定して `window_rect.py --native-player --pid $app.Id` でクライアント矩形・位置・DPI を確認する。画面採取は不要。`warmup.json` は既存の確定再生位置が初めて2:00以上になった時点。直ちに、または用意済みの計時記録から、同じ定常区間の指標を採る。出来上がった JSON の読み取りと、プロセスの検査だけを行う。

MF の終了をプロセスの `WaitForExit` と `termination.json` の両方で確認してから、libmpv を開始する。MF の準備、幾何、終了が確認できなければ後続は開始せず、その理由を記録する。次の起動も別の新規実行ディレクトリを使う。

```powershell
if (-not $app.WaitForExit(930000)) { throw 'Guest run did not exit within the bounded window' }
$end = Get-Content -Raw -Encoding utf8 (Join-Path $mfRun 'termination.json') | ConvertFrom-Json
if ($app.ExitCode -ne 0 -or $end.clean_app_exit -ne $true -or $end.reason -ne 'app-position-at-12m' -or $end.geometry_settled -ne $true) {
    throw 'MF did not complete an admissible guest smoke'
}

$env:MYGO_NATIVE_BACKEND = 'libmpv-d3d11'
$env:MYGO_LIBMPV_DLL = $dll # 既存 SHA-256 で照合した絶対パス
$mpvRun = Join-Path $out 'libmpv-guest-run'
$app = Start-Process $exe -PassThru -ArgumentList '--diagnostic-guest-play', $videoID, '--diagnostic-run-dir', ('"' + $mpvRun + '"'), '--diagnostic-auto-geometry'
```

同じ条件で libmpv の `ready`、幾何、`warmup`、終了を確認する。終了後に `geometry.json` 同士と、各アームで取った OS の実クライアント矩形・DPI、`ready.json` の `video_size_px` を照合する。生成ファイルは試験端末内に置く。

## 受領できる証拠

| ファイル | 意味 |
| --- | --- |
| `start.json` | 通常 GUI が準備され、対象の公開詳細から通常の Play 処理を一回発行した。 |
| `ready.json` | 通常プレーヤーが初回映像を持ち、準備中の状態を抜けた。映像サイズを同時に記録する。 |
| `geometry.json` | 明示した自動採取。実際の描画から二回の矩形が安定したときに一度だけ記録する。揃わない場合は3秒以上空けて最大40回、準備区間に限定して試す。必要な描画が得られないときは未確定。 |
| `warmup.json` | 既存の確定再生位置が2:00を超えた最初の観測。 |
| `termination.json` | `App.Run` が戻った後、一連のファイル書き込みを締めた結果。`app-position-at-12m` は既存の確定再生位置が12:00以上になり通常終了を要求した。実時間15分の監視期限、公開詳細・再生の失敗、早い終了や書き込み失敗は別の理由。 |

既存のアプリ再生位置は試行の境界に使う。物理出力、独立した音声時計、フレーム検出、連続した12分間のフレーム提示はこれらの台帳から判定しない。幾何と入力条件が合う一対は [再生・CPU・GPU・A/V 時計スモーク](AppOutput-Native-UI-Comparison.md#客観的なフレーム観測なしで行えるスモーク)として、実際に観測できた項目だけを報告する。客観的な検出器がない場合、引っかかりの順位は `unknown`。
