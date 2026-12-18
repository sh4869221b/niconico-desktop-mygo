# MyGo

[niconico-mygo-shared](https://github.com/sh4869221b/niconico-mygo-shared) の `mygo` パッケージを使用します。共有版の初版は [MyGo v0.11.1](https://github.com/egoist/mygo/tree/a6b1443931c10e6308c5fec726ec9544ee54bba5) に [Desktop #220](https://github.com/sh4869221b/niconico-desktop-mygo/pull/220) までの変更を反映したものです。共有側で更新し、アプリ側は [go.mod](../go.mod) でバージョンを指定します。配布 ZIP には [MyGo のライセンス](../third_party/mygo-LICENSE) を含めます。

Windows では WebView2 の `NavigationId` で開始・コミット・完了を照合します。継続中のIDへリダイレクト先を記録し、失敗した場合はそのリクエスト先を返します。公式別窓は、受理した開始と現在のキャンセルを通知する追加イベントを使います。

公式別窓で再生中だった動画を復元する際は、再開操作を WebView2 の `Runtime.evaluate` に `userGesture` 付きで渡します。時刻の取得や一時停止の復元は通常のスクリプト評価を使います。

独自プレーヤーでは最初のフレームを音声より先に準備し、一時停止中のシーク後はデコードしたフレームが表示されるまで描画を要求します。スライダーの操作確定、最小化中の待機、ウィンドウ配置にもアプリ側の差分があります。

Windows x64 の回帰テストはルートで以下を実行します。配布 ZIP は Windows に入っている WebView2 Evergreen Runtime を使用します。

```powershell
$env:GOWORK = 'off'
$env:CGO_ENABLED = '0'
$mygo = 'github.com/sh4869221b/niconico-mygo-shared/mygo'
go test -mod=readonly ./... "$mygo/internal/windows" "$mygo/ui" "$mygo/ui/video" "$mygo/internal/text" "$mygo/internal/gpu" "$mygo/internal/scene"
go test -mod=readonly -tags mygo_webview_regression -v $mygo
node --test player_web.test.cjs
```
