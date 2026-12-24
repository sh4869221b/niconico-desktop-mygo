# Niconico Desktop MyGo

Windows用の非公式ニコニコブラウザです。[C#版](https://github.com/sh4869221b/niconico-desktop)とは別プロジェクトです。検索結果、投稿動画、マイリスト、動画詳細はGoと[MyGo](https://github.com/egoist/mygo)の独自UIで表示します。通常の画面はWebView2なしで表示でき、公式ログインとコメント弾幕付きの再生は必要なときだけWebView2を開きます。プレーヤーは1つの別ウィンドウを使い回し、検索画面を残します。

## 使い方

- ツールバーの虫眼鏡でキーワードを検索し、歯車で設定を開きます。アイコンにカーソルを合わせるか Tab キーで移動すると、操作名を確認できます。
- **検索 / タグ検索**：キーワードや完全一致タグで検索します。検索欄には動画IDや公式URLも入力できます。「並べ替え」はニコニコ動画の検索画面と同じ項目から選べます。通常検索に接続できない場合、未ログイン時の一部の並べ替えは[スナップショット検索API](https://site.nicovideo.jp/search-api-docs/snapshot)に切り替わります。その場合はフッターに「スナップショット検索」と表示され、結果の更新時刻が異なります。
- 一覧の「最初のページ」は検索条件を保ったまま先頭へ戻ります。検索画面で変更した並べ替えは次回起動時にも使われます。検索結果には、取得できた投稿日時を並べ替えに関係なく表示します。タグと投稿者名から、それぞれタグ検索と投稿動画一覧を開けます。
- **動画詳細 / 再生**：概要欄の動画IDとマイリストID、ニコニコ公式のリンクをアプリ内で開けます。「再生」、動画サムネイル、概要欄の動画リンクは設定で選んだプレーヤーを別ウィンドウで開きます。動画詳細や独自プレーヤーのタグを押すと、メインウィンドウでタグ検索できます。
- **シリーズ**：ユーザーの投稿動画画面や独自プレーヤーの「シリーズ」から、投稿者のシリーズ一覧を閲覧できます。シリーズを選ぶと動画一覧が開き、動画のサムネイルから再生できます。シリーズ・投稿動画・マイリストの動画一覧では、取得できたタグと投稿日時を表示します。タグを押すとタグ検索を開きます。
- **ログイン / 自分のマイリスト**：公式ログインの共有セッションを検索、マイリスト、再生ウィンドウで使います。ツールバーにニコニコのログイン状態を表示し、「再確認」で更新できます。パスワードやCookieをアプリ独自のファイルに保存せず、認証Cookieは対象のニコニコ公式APIのリクエストにだけ使います。外部事業者によるログインは対象外です。
- **☆ 登録 / 視聴履歴**：検索条件、動画、ユーザーやマイリストのリンクを端末内に登録できます。検索結果の固定保存やニコニコ側のマイリスト変更は行いません。プレーヤーで開いた動画は最大100件まで記録します。日時が保存されている場合は、動画一覧・動画詳細・プレーヤーに前回視聴日時を端末のローカル時刻で表示します。プレーヤーでは今回の視聴日時に置き換えず、独自プレーヤーで概要欄を開くと概要欄内に表示します。
- **URLをコピー**：投稿動画一覧や個別マイリストで、[go-nico-list](https://github.com/sh4869221b/go-nico-list)用の正規URLをコピーできます。認証状態は共有しないため非公開リストはgo-nico-listでは取得できません。
- **接続できない場合**：動画の公開情報が取得できなくても、公式プレーヤーを試せます。投稿一覧やマイリストは「公式ページ」を開けます。

登録済み項目と履歴は `%APPDATA%\NiconicoDesktopMyGo\library.json` に保存します。同じMyGo版からの更新では、既存の登録済み項目・視聴履歴とWebView2のセッションを引き継ぎます。C#版からは自動移行しません。

## ビルド

Windows 10/11 x64が対象です。公式画面やログイン状態の利用には [WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/) が必要です。ビルドにはGo 1.27.4以降を使います。

```powershell
go test ./...
go build -trimpath -ldflags=-H=windowsgui -o NiconicoDesktopMyGo.exe .
```

GitHub Actionsの「Windows build」はテスト、静的チェック、Windows x64のビルドを実行し、試用ZIPとSHA-256を成果物として保存します。タグを push するか、`main`で「Windows build」を開いて`vMAJOR.MINOR.PATCH`を指定すると、上記のチェックに合格したファイルだけをGitHub Releasesへ公開します。

Windows x64 の通常のプルリクエスト、main、手動実行、公開用タグでは、配布 ZIP のハッシュと展開後の起動、デバッグ成果物の照合、公式ログインウィンドウの開閉を検証します。プルリクエストと公開しないブランチ上の手動実行では Windows ARM64 の x64 エミュレーション起動も検証します。個別の作業ブランチ名を恒久的な検証条件にしないでください。変更範囲を判定できない場合も検証を実行します。公式ログインのスモークでは実際の認証は行いません。

### 開発者向け計測（通常版には含めません）

目的が分かる名前に計測コードを整理し、既存の build tag は共有ライブラリとの互換性のため保持します。

- **HLS シーク・一時停止復帰** (`mygo_measure58`)：Windows Media Foundation とローカル HLS の遅延、シーク先確定、入力イベントを計測します。合成 HLS で再現するには次を実行します。

```powershell
New-Item -ItemType Directory -Force fixture
ffmpeg -f lavfi -i 'testsrc2=size=320x180:rate=30' -t 600 -c:v libx264 -preset ultrafast -g 60 -sc_threshold 0 -hls_time 2 -hls_playlist_type vod -hls_segment_filename 'fixture/seg%03d.ts' fixture/index.m3u8
python tools/issue58/hls_server.py fixture --log http.jsonl
```

別の PowerShell で未使用のログパスを指定します。F8 で計測開始、F7 で入力、F9 で終了し、ウィンドウを閉じて集計します。

```powershell
$env:MYGO_HLS_URL = 'http://127.0.0.1:8765/index.m3u8'
$env:MYGO_HLS_TRACE = "$PWD/player.jsonl"
go test -mod=readonly -tags mygo_measure58 -run '^TestMeasure58$' -count=1 -timeout=15m .
python tools/issue58/summarize.py player.jsonl http.jsonl --playlist fixture/index.m3u8
```

公開しないブランチ上の CI 手動実行で `hls_measurement` を選ぶと、計測用テスト EXE が取得できます。公開用タグとは併用しません。

- **ライブラリ保存中の入力応答** (`mygo_measure60`)：隔離した合成 500 件のデータで保存・Sync 遅延と入力応答を計測します。通常ビルドの保存処理には計測を含めません。UI と保存キューの回帰は `go test -mod=readonly -tags mygo_measure60 -run '^TestMeasurement60' .` を実行します。対話計測用は `go test -mod=readonly -tags mygo_measure60 -c -o storage-measurement.test.exe .` を使い、環境変数は `storage_responsiveness_measurement_test.go` を参照してください。手動入力 probe は対象テストウィンドウが最前面の場合だけ実行します。
- **弾幕描画** (`mygo_danmaku_render`)：`go test -mod=readonly -tags mygo_danmaku_render -run '^$' -bench Danmaku .` で合成入力を使った比較を行います。
- 通常 CI はタグなしテスト、計測タグの個別ビルド、HLS の回帰テスト、合成 fixture の Python テスト、保存応答の回帰テストを実行します。両計測タグを同時に付けません。

### 共有ライブラリの更新・切り戻し

採用版は `go.mod` と `go.sum` を基準にします。候補は [共有ライブラリのリリース](https://github.com/sh4869221b/niconico-mygo-shared/releases) と既存の Renovate のプルリクエストを確認し、見送る場合は対象版・理由・再確認条件をその PR または Issue に記録します。別の更新処理は追加しません。更新時には #229 の配布ZIP・公式ログインウィンドウの検証と、通常の再生速度・弾幕回帰テストを確認します。速度・弾幕テストはソースから作るテストであり、配布 EXE の実動画再生とは区別します。過去の版へは固定版とチェックサムを含む依存更新コミットを戻して CI を再実行し、前の公開 ZIP と SHA-256 を使って切り戻します。無条件の自動マージは行いません。

公開版はScoopの`mybucket/niconico-desktop-mygo`で導入できます。C#版とは別パッケージです。

## ダウンロードと初回起動

配布元はこのリポジトリの [GitHub Releases](https://github.com/sh4869221b/niconico-desktop-mygo/releases) です。ZIP 版は同じリリースの `NiconicoDesktopMyGo-win-x64.zip` と `SHA256SUMS.txt` を取得し、展開・起動前に PowerShell で照合できます。

```powershell
$line = @(Get-Content .\SHA256SUMS.txt | Where-Object { $_ -match '^[0-9a-fA-F]{64}  NiconicoDesktopMyGo-win-x64\.zip$' })
if ($line.Count -ne 1) { throw '対象 ZIP の SHA-256 を確認できません。' }
$expected = ($line[0] -split '  ')[0].ToLowerInvariant()
$actual = (Get-FileHash .\NiconicoDesktopMyGo-win-x64.zip -Algorithm SHA256).Hash.ToLowerInvariant()
if ($actual -cne $expected) { throw 'SHA-256 が一致しません。起動せず、配布元を確認してください。' }
'公開された SHA-256 と一致しました。'
```

一致は同じ配布元の ZIP と検証値の整合を確認するものです。発行元のコード署名を証明するものではありません。v0.3.0 の初回実機確認では EXE は未署名でした。展開した版の署名状態は次で確認できます。

```powershell
Get-AuthenticodeSignature .\NiconicoDesktopMyGo.exe | Format-List Status,SignerCertificate
```

Windows の警告は、取得方法や端末のポリシーによって異なります。警告が出たらファイル名・発行元・配布元を確認してください。内容を確認できない場合や Windows が実行をブロックした場合は、そこで起動を中止してください。Scoop 版を使う場合もパッケージ名 `mybucket/niconico-desktop-mygo` とバージョン・配布 URL・ハッシュを確認してください。

ZIP / Scoop の初回表示の比較手順と検証状況は [検証記録](https://github.com/sh4869221b/niconico-desktop-mygo/blob/main/docs/validation/issue-59.md) にあります。

クラッシュのアドレスを調べる場合は、同じリリースの[デバッグ成果物と照合手順](docs/release-symbols.md)を使用してください。

## 再生プレーヤーの選択

上部の歯車で設定を別ウィンドウに開き、検索や再生を続けながら選択できます。もう一度歯車を押すと開いている設定が前面に出ます。設定は右上の閉じるボタンまたは Esc で閉じます。切り替えは次に動画を開くときに反映され、アプリを閉じても保持されます。どちらも再生は別ウィンドウです。

- **公式 WebView（既定）**: 従来どおりニコニコ公式のプレーヤーを使います。
- **独自プレーヤー（試験版）**: Windows Media Foundation とアプリ独自の再生操作・日本語コメント表示を使います。ログインは引き続きニコニコ公式画面で行います。公式と同じ弾幕表示、コメント投稿、すべての配信形式・視聴条件には対応していません。
- 独自プレーヤーのシークバーの下には、取得済みの日本語コメントからローカルNGを除いた件数を棒の高さで表示します。カーソルを合わせると区間と件数を確認できます。「設定」で弾幕とは別に表示を切り替えられます。密度表示だけのためにコメントを取得することはありません。
- 「設定」にある「弾幕の描画上限」の既定値は「ディスプレイ同期」です。30、60、120 fps の上限を選べます。動画を2倍速にしても上限は変わりません。実際の表示頻度は画面のリフレッシュレートと負荷によって変わります。
- 「設定」の「独自プレーヤーの弾幕文字サイズ」で、映像の高さ360論理ピクセルを基準とした標準コメントの文字サイズを12～72の整数で指定できます。既定は26です。「適用」で再生中の独自プレーヤーにも反映され、次回起動時も保持されます。`big` と `small` は標準サイズに合わせて変わります。「標準に戻す」で従来の大きさに戻せます。
- 独自モードの「公式 WebView で開く」は、その動画だけを公式プレーヤーで開き直します。設定は変わりません。
- 「概要欄を表示」で映像の上に概要欄を開きます。コメント一覧は映像の右側、狭いウィンドウでは下側に表示され、概要欄と同時に読めます。「投稿動画」は再生を続けながら、メインウィンドウに一覧を開きます。
- 独自プレーヤーで全画面ボタンまたは F11 を押すと、コメント一覧と概要欄が一時的に閉じます。全画面中も両方のボタンから必要な欄を表示できます。Esc・F11・全画面解除ボタンで戻ると、通常時の開閉状態が復元されます。弾幕の表示は独立して切り替えられます。
- 独自モードでは、Windowsで最初の映像を表示できるまで音声を保留します。映像をクリックして再生と一時停止を切り替えられます。操作バーの「再生速度」から0.5倍〜2倍を選べます。対応していない速度はその場で案内します。コメント一覧は再生位置に追従し、手動操作で止まります。「再生位置に追従」で再開できます。行を右クリックすると、そのユーザーのコメントを一覧と弾幕で非表示にできます。「NG管理」で解除できます。匿名IDのNGは動画ごとに適用し、設定は端末内に保存します。

独自モードではニコニコが許可した HLS 配信を読み取ります。再生に必要な配信 Cookie は、その再生中だけ有効なローカル中継が使い、ログイン Cookie は動画情報と再生許可を取得するためのニコニコの限定された経路にのみ送信します。

独自プレーヤーの日本語コメントは、公式プレーヤーに近いサイズ・色・縁取り・スクロールで表示します。上下固定や複数行にも対応し、空きレーンを優先します。混雑時の重なり方、特殊なコメントアート、ニコニコ側のコメント絞り込みは公式と同一ではありません。

## 開発時の依存関係

MyGo とコメント解析・弾幕の共通処理は [niconico-mygo-shared](https://github.com/sh4869221b/niconico-mygo-shared) から取得します。MyGo の更新は共有側で行い、Desktop では `go.mod` の共有モジュールのバージョンを更新します。弾幕の実測配置・シーク時の再構築・描画は共有側で処理し、再生開始前の準備、NG、履歴とログインの扱いは Desktop が管理します。

Windows で `$env:GOWORK = 'off'` を設定し、`go mod verify` と `go test -mod=readonly ./...` を実行します。移行直前の main と描画結果を比較するには、履歴を取得した作業ツリーで次を実行します。比較対象はコミット済みの HEAD です。

```powershell
./tools/compare-comments.ps1 -FramesOnly -Baseline e1c7fcf0a47072d45cbb71ab6aa7cb7101f62dac
```

通常・高密度・2倍速の合成映像を含む93枚で、映像の進行、同時刻のコメント順、表示件数と画像ハッシュを検査します。長時間の描画比較には `-FramesOnly` を外し `-FullHD -RenderD3D11` を指定します。
