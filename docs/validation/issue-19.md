# Issue #19 — 全ページのタイトル絞り込みを確認する

## 公開投稿動画の Windows 追試

診断表示を導入した PR head `35419cfb38c78d325bfc6d6fb6c1f7d430ca9b11` の通常アプリは、統合コミット `1710917fc928d2c6a648517e1a8a74db58d67b53` の [Windows x64 artifact 15270858458](https://github.com/sh4869221b/niconico-desktop-mygo/actions/runs/46164953272/artifacts/15270858458) にあります。この手順を追加した後の head を試す場合は、[PR #120](https://github.com/sh4869221b/niconico-desktop-mygo/pull/120) に記載した対応する workflow と配布物を使います。試行には head、統合コミット、run、artifact、照合済み SHA-256 を記録します。

外側の artifact を展開し、そのフォルダーで内側の ZIP を照合してから別の検証用フォルダーに展開します。以下は新しい PowerShell で実行し、`$exe` に検証用 EXE のパスを設定します。

```powershell
$zip = 'NiconicoDesktopMyGo-win-x64.zip'
$expected = ((Get-Content -LiteralPath 'SHA256SUMS.txt' | Select-Object -First 1) -split '\s+')[0]
$actual = (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash
if ($expected -ne $actual) { throw 'Windows 配布 ZIP の SHA-256 が一致しません。' }

$root = Join-Path ([IO.Path]::GetTempPath()) ("MyGo-19-" + [guid]::NewGuid())
$env:APPDATA = Join-Path $root 'Roaming'
$env:LOCALAPPDATA = Join-Path $root 'Local'
New-Item -ItemType Directory -Path $env:APPDATA, $env:LOCALAPPDATA | Out-Null
Start-Process -FilePath $exe -ArgumentList 'https://www.nicovideo.jp/user/1582258/video'
```

1. 未ログインで開いた投稿一覧の 1 ページ目の先頭を控えます。「次へ」で、2 ページ目に「じゅうべえくえすとRTA_8時間24分51秒_Part5/12」 (`sm22519437`) があり、1 ページ目に出ないことを確認します。並び順が変わっていたら、現在の 2 ページ目から 1 ページ目にないタイトルと動画 ID を選びます。
2. 1 ページ目へ戻り、「一覧全体を絞り込む」で選んだタイトルを入力します。初回の件数・所要時間、または失敗したページ番号と画面に出た分類を記録します。取得制限の場合は待機案内に従い、初回と再試行を分けて記録します。成功結果を開き、動画 ID を照合します。
3. Alt+Left で結果へ戻り、「絞り込みを解除」します。1 ページ目の先頭が元に戻り、「次へ」で 2 ページ目を表示できることを確認します。公開データ自体の変更を見つけた場合はその旨を残します。

## 一覧の表示と絞り込みの待ち時間

通常の 1 ページ目と全件絞り込みの最初の GET は、同じ URL、ページ番号、ページサイズ、並び順、API ヘッダーを使います。検索語は端末内で照合します。通常表示は 1 ページだけを取得し、絞り込みは専用の取り消し可能な処理でページを順番に取得します。以前に表示したページのデータを全件の結果に混ぜません。「絞り込みを解除」で通常の一覧を開けます。

HTTP の 1 回の上限は 12 秒です。全件絞り込みの通信には 30 秒の共通期限があり、タイムアウト時に時間が残っていれば 250 ms 待って同じページを 1 回だけ取り直します。再試行の枠は全ページで 1 回です。HTTP / API の取得制限を含むステータス異常には自動で再試行しません。打ち切りや取り消しが起きた場合は部分結果を表示しません。認証付きの一覧で WebView のセッション取得が進行中の場合、取得が返り次第取り消しを確認して通信を止めます。

NucBox の `8d6037f370c8bc37d215b77efd87dab3c094ed97` では全件絞り込みの初回と手動再試行がいずれも 1 ページ目でタイムアウトし、その後「絞り込みを解除」で通常の 1 ページ目を 100 件表示できました。新しい診断では失敗したページと、接続・ヘッダー待ちか本文読み込み中かを記録します。通信の内部ログ、資格情報、ヘッダーや本文は採取しません。

## 認証付きの一覧を、自動テストで確認する

```powershell
go test -mod=readonly -run '^TestOwnCollectionFilterThroughAuthenticatedRoute$' -count=1 -v .
```

通常のセッション Cookie 選別とアカウント確認を、合成 Cookie とローカルの HTTP トランスポート代役で実行します。アプリの「マイリスト」ボタンから非公開一覧を開き、25 件以上の構成で 2 ページ目の動画を抽出し、動画を開いて戻り、解除後に既定順とページ移動を確認します。公開 API への Cookie 非送信、入力したタイトルのローカル処理、Cookie 期限後のログイン案内も確認します。実サービス通信や既存アカウントの操作を伴いません。

## 認証付きの一覧を、Windows 実機で確認する条件

操作者が利用できる既存の検証用アカウントと、すでに 25 件以上ある自分のマイリストを用意します。隔離用に起動した同じアプリに既存の検証用セッションがある場合に利用するか、操作者自身が通常の「ログイン」から認証します。検証のために通常プロファイルのコピー、Cookie の抽出・注入、アカウントやマイリストの作成・変更は行いません。

「ログイン済み」表示から「マイリスト」→対象一覧へ進み、公開版と同じ要領で 2 ページ目にしかない動画を抽出し、動画 ID と解除後の順序を照合します。記録は build、ページ、件数、ID 一致の可否と画面の分類に限ります。利用できるセッションや既存の複数ページ一覧がない場合は実機の認証経路を未実施と記録します。合成テストの結果と、実際の WebView 認証と API 応答の結果を分けます。
