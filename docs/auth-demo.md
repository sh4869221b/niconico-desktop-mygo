# MyGo ログイン試験版

Windows x64 用 ZIP を展開し、`NiconicoDesktopMyGo-auth-demo.exe` を起動します。ウィンドウのタイトルは `Niconico Desktop MyGo - Authentication Demo` です。

## 模擬ログイン

1. 「模擬ログインウィンドウを開く」を押します。入力欄のあるネイティブな別ウィンドウが開きます。本物の情報は入力しないでください。
2. 空欄のまま「模擬ログイン」を押すと、入力エラーが表示されます。
3. 「試験用の値を入力」で固定のダミー値を入れるか、画面にある試験用アドレスとパスワードを入力します。入力欄のパスワードはマスク表示になります。
4. 「模擬ログイン」を押すと別ウィンドウが閉じ、親ウィンドウに「模擬ログイン成功（試験用）」と表示されます。「キャンセル」やウィンドウの閉じる操作でも入力欄を消去します。

入力値は試験用ウィンドウ内で固定値と比較します。親ウィンドウに渡るのは試験の成否だけです。

## 既定ブラウザーへの切り替え試験

「既定のブラウザーで試験を開始」を押し、ローカルの試験ページで「成功を返す」または「拒否を返す」を選びます。MyGo の試験ウィンドウに戻って結果を確認できます。ブラウザーを閉じた場合はアプリの「試験をキャンセル」を押すか、30秒待ちます。試行ごとに新しい待受ポートと state を使用します。

試験ページとコールバックは `127.0.0.1` で動き、ダミー認証の結果だけを返します。ニコニコの本物の認証は未接続です。ニコニコ動画の会員向け再生や非公開マイリストに必要なクライアント登録・権限は、公開資料からは確認できていません。 [ドワンゴの外部サービスログインへの言及](https://dwango.co.jp/news/5106365978640384/) · [RFC 8252](https://www.rfc-editor.org/rfc/rfc8252.html)

## ソースからのビルド

```powershell
$env:GOARCH = 'amd64'
$env:CGO_ENABLED = '0'
go test -mod=readonly -tags 'mygo_external_auth_demo mygo_nowebview' ./...
go build -mod=readonly -tags 'mygo_external_auth_demo mygo_nowebview' -ldflags '-H=windowsgui' -o NiconicoDesktopMyGo-auth-demo.exe .
```

Windows では試験用タグと `mygo_nowebview` の組み合わせが必要です。試験版の起動処理は一時ディレクトリを使います。通常ビルドは既存の起動処理を使います。
