# 通常プレーヤーの MF／libmpv 比較モード

通常の独自プレーヤーでは、libmpv 専用の診断欄が映像に割り当てられる領域を変える。比較モードは両方式でこの欄を描画せず、再生中の映像・コメント・操作欄に同じレイアウトを使う。弾幕、コメント一覧と追従、OS アクセシビリティ、再生開始や時計の処理は従来どおり。通常の初回待機や失敗の表示も残る。比較モードで診断欄の統計を別途サンプリングする処理はない。必要な復号方式や音声時計の証拠がなければ、その観測は `unknown` とする。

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
# MF の起動シェル
Remove-Item Env:MYGO_NATIVE_BACKEND -ErrorAction SilentlyContinue
# libmpv の起動シェルでは代わりに次を設定
# $env:MYGO_NATIVE_BACKEND = 'libmpv-d3d11'
# $env:MYGO_LIBMPV_DLL = $dll
$app = Start-Process $exe -PassThru
```

## 矩形の確認と12分の窓

公開動画 `sm22327294` は公式スナップショット検索の `lengthSeconds` が1439秒、公式サムネイル情報が **23分59秒**。12分に足りる長さがある。試行時に同じ許可済み入力と画質を両方式で確認し、同じ先頭から再生2分までを起動側、2:00以上12:00未満を定常の10分として事前に固定する。利用可否や実際の画質は公開メタデータで確認した長さと別に判定する。[公式スナップショット検索結果](https://snapshot.search.nicovideo.jp/api/v2/snapshot/video/contents/search?q=&targets=title&fields=contentId%2ClengthSeconds&filters%5BcontentId%5D%5B0%5D=sm22327294&_sort=-startTime&_limit=1&_context=MyGo-Cloud-Diagnostics) · [公式サムネイル情報](https://ext.nicovideo.jp/api/getthumbinfo/sm22327294)

両アームで動画、一覧、弾幕が揃い、再生位置に追従している状態を確認する。正常に開いた独自プレーヤーについて、起動 PID で実際のクライアント矩形・位置・DPI を記録する。出力は座標と DPI で、タイトルは出力しない。

```powershell
python (Join-Path $kit 'window_rect.py') --native-player --pid $app.Id
```

`window_rect.py` で確認できるのはウィンドウの矩形。映像とコメントの実領域は、既に許可された方法で、動画・コメントが揃った状態で別に照合する。窓・DPI・モニター・60 Hz、画質・fps・音量・音声出力先を揃える。実測領域が取れない、揃わない、途中で変わる場合は定量比較の採否を `unknown` とする。起動・再バッファ、映像の定量計時、UI と音声は [長尺の観察計画](AppOutput-MF-Hold-Stages.md#長尺の実再生-ab-で初めて調べること)に従って別々に記録する。窓限定校正が取れていない場合、停止件数・間隔の定量比較は `unknown` のまま。
