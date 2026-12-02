# 通常プレーヤーの MF／libmpv 比較モード

通常の独自プレーヤーでは、libmpv 専用の診断欄が映像に割り当てられる領域を変える。比較モードは両方式でこの欄を描画せず、再生中の映像・コメント・操作欄に同じレイアウトを使う。弾幕、コメント一覧と追従、OS アクセシビリティ、再生開始や時計の処理は従来どおり。通常の初回待機や失敗の表示も残る。比較モードで診断欄の統計を別途サンプリングする処理はない。必要な復号方式や音声時計の証拠がなければ、その観測は `unknown` とする。

クリックやキー入力を使わない隔離ゲスト試行は [自動起動と12分の手順](AppOutput-Native-Guest-Run.md)を使う。映像・コメント矩形の採用基準は下記と同じ。

## 明示して有効にする

Windows x64 でこの枝の指定 SHA をチェックアウトしてビルドする。専用タグ `mygo_compare_native_ui` と `MYGO_COMPARE_NATIVE_UI=1` の両方が揃った場合だけ有効になる。測定対象の実再生は、合成診断フラグを付けずに通常のアプリを開き、独自プレーヤーを使う。

```powershell
$kit = Join-Path $PWD 'verification\backend-comparison'
$out = Join-Path $env:TEMP ('MyGo-native-ui-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory $out | Out-Null
$env:CGO_ENABLED = '0'
$env:GOARCH = 'amd64'
$exe = Join-Path $out 'MyGo-native-ui-compare.exe'
go build -mod=readonly -trimpath -tags 'mygo_experiment_mpv,mygo_compare_native_ui' -ldflags=-H=windowsgui -o $exe .
if ($LASTEXITCODE) { throw 'Build failed' }
Get-FileHash $exe -Algorithm SHA256
```

実施が許可された端末では、各アーム専用の一時プロファイルを設定済みの起動シェルで次を使う。MF では `MYGO_NATIVE_BACKEND` を未設定にする。libmpv では確認済み DLL の絶対パスを指定し、[既存の DLL SHA-256](README.md)と合うことを確認する。両方式で同じ EXE を照合し、起動順を事前に固定する。普段使うプロファイルをコピーせず、試験用の表示設定で弾幕、一覧、追従を有効に揃える。一時プロファイルの `APPDATA/NiconicoDesktopMyGo/native-display.json` を使う場合は両側とも `{"danmaku":"show","hideComments":false,"showOverview":false,"stopCommentFollow":false}`。Windows の設定はそのまま使う。

```powershell
$env:MYGO_COMPARE_NATIVE_UI = '1'
# アームごとに別の新規絶対パスを使う。
$env:MYGO_COMPARE_NATIVE_GEOMETRY = Join-Path $out 'mf-geometry.json'
# MF の起動シェル
Remove-Item Env:MYGO_NATIVE_BACKEND -ErrorAction SilentlyContinue
# libmpv の起動シェルでは代わりに次を設定
# $env:MYGO_COMPARE_NATIVE_GEOMETRY = Join-Path $out 'libmpv-geometry.json'
# $env:MYGO_NATIVE_BACKEND = 'libmpv-d3d11'
# $env:MYGO_LIBMPV_DLL = $dll
$app = Start-Process $exe -PassThru
```

## 矩形の確認と12分の窓

公開動画 `sm22327294` は公式スナップショット検索の `lengthSeconds` が1439秒、公式サムネイル情報が **23分59秒**。12分に足りる長さがある。試行時に同じ許可済み入力と画質を両方式で確認し、同じ先頭から再生2分までを起動側、2:00以上12:00未満を定常の10分として事前に固定する。利用可否や実際の画質は公開メタデータで確認した長さと別に判定する。[公式スナップショット検索結果](https://snapshot.search.nicovideo.jp/api/v2/snapshot/video/contents/search?q=&targets=title&fields=contentId%2ClengthSeconds&filters%5BcontentId%5D%5B0%5D=sm22327294&_sort=-startTime&_limit=1&_context=MyGo-Cloud-Diagnostics) · [公式サムネイル情報](https://ext.nicovideo.jp/api/getthumbinfo/sm22327294)

両アームで動画、一覧、弾幕が揃い、再生位置に追従している状態を確認する。独自プレーヤーを前面に置き、最初の2分のうちに弾幕が流れているところで **Ctrl+Shift+F8** を一度押す。再生やウィンドウを動かさず、指定ファイルに完全な JSON が書かれるのを確認する。正常に開いた独自プレーヤーについて、起動 PID で実際のクライアント矩形・位置・DPI も記録する。出力は座標と DPI で、タイトルは出力しない。

```powershell
python (Join-Path $kit 'window_rect.py') --native-player --pid $app.Id
Get-Content -Raw -Encoding utf8 $env:MYGO_COMPARE_NATIVE_GEOMETRY | ConvertFrom-Json
```

JSON は既存レイアウト後の二回の描画から作る。`geometry` の映像 `clipped_video_xywh_px` は実際の映像画像の描画命令に変換とシーンのクリップを適用した矩形。`viewport_xywh_px` は映像要素、`danmaku_canvas_xywh_px`、`comment_panel_xywh_px`、`comment_list_xywh_px` は描画時の各領域。値はクライアント原点を基準とするフレームバッファ上の `x,y,w,h`。`framebuffer_scale` は表示倍率込みの DIP→ピクセル倍率で、`window_scale` と `window_dpi` は倍率補正前の値を表す。DPI は既存の `window_rect.py` でも照合する。特殊なマスクなどで矩形を証明できなければ該当範囲は未確定。

前景で再生中の映像が二回とも準備済みで、矩形と尺度が一致したときだけ `video_settled: true`。実際の弾幕キャンバスと一覧・パネルが二回揃い、追従中で矩形・尺度が一致したときだけ `comments_settled: true`。二つは独立した判定で、継続監視や物理表示の確認は含まない。採取は一プロセス一回で、キー入力前には矩形を読まず、二回目の描画後に別ゴルーチンでファイルを新規作成する。画像・動画 ID・タイトル・コメント本文は記録しない。欠落、片側の未安定、違う矩形があれば採否は `unknown`。

アームが `mf`、`libmpv-d3d11` の順で、各 `paint_samples` が2、四つの `*_settled` が真、両側の `geometry` 全フィールドが一致することを確認する。`window_rect.py` の `client_xywh_px` が両側同一で、その幅・高さが各 `framebuffer_px`、`window_dpi` が各台帳の DPI と一致することも確認する。モニター・60 Hz、画質・fps・音量・音声出力先を揃え、矩形や設定が途中で変わった試行は固定条件の比較から外す。JSON は端末に置く。

```powershell
$mf = Get-Content -Raw -Encoding utf8 (Join-Path $out 'mf-geometry.json') | ConvertFrom-Json
$mpv = Get-Content -Raw -Encoding utf8 (Join-Path $out 'libmpv-geometry.json') | ConvertFrom-Json
$schema = 'mygo-native-comparison-geometry-v1'
if ($mf.schema -ne $schema -or $mpv.schema -ne $schema -or $mf.backend -ne 'mf' -or $mpv.backend -ne 'libmpv-d3d11' -or
    $mf.paint_samples -ne 2 -or $mpv.paint_samples -ne 2 -or
    $mf.video_settled -ne $true -or $mpv.video_settled -ne $true -or
    $mf.comments_settled -ne $true -or $mpv.comments_settled -ne $true -or
    ($mf.geometry | ConvertTo-Json -Compress) -cne ($mpv.geometry | ConvertTo-Json -Compress)) {
    throw 'Geometry unknown or different'
}
```

## 客観的なフレーム観測なしで行えるスモーク

両側の幾何条件が一致していれば、**再生・CPU・GPU・A/V 時計のスモーク**として既定の一対を完了できる。採取操作は2分の準備区間に収める。許可済みの既存手段で揃う項目だけを、同じ2:00〜12:00の窓とサンプリング条件で記録する。

- **再生**は初回映像、計画区間の完走、再バッファ、弾幕・一覧・追従を個別に記録する。
- **CPU/GPU**は同じ範囲のプロセスを事前に定義して、CPU 時間の増分、GPU の実測エンジン名・利用率と採取間隔を残す。プロセスやエンジンを帰属できない値は `unknown`。
- **A/V 時計**は既存の許可済み観測から、由来を確認した映像位置と独立した音声時計を別々に記録する。時刻の進行、長い停止や差を検討できる範囲を併記する。OS の聴取出力は別で、MF の再生位置や UI の秒表示を音声時計に使わない。幾何台帳は時計を取得しないため、独立時計が得られないアームはその項目を `unknown` とする。

客観的なフレーム観測器の校正が未取得なら、**映像の停止件数・間隔と引っかかりの順位は `unknown`** のまま。CPU/GPU、聴感、時間表示から補完しない。[長尺の観察計画](AppOutput-MF-Hold-Stages.md#長尺の実再生-ab-で初めて調べること)
