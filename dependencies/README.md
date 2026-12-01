# MyGo

`mygo/` のベースは [MyGo v0.11.0](https://github.com/egoist/mygo/tree/cb40805b11f4042c027e001b3ad53030fe46d636) です。このアプリが使うパッケージを `go mod vendor` で抽出し、上流の `go.mod` と Windows の回帰テストに必要なソース・フィクスチャとともに収録しています。ルートの `go.mod` でローカルのソースとアプリの依存版を指定しています。

Windows では WebView2 の `NavigationId` で開始・コミット・完了を照合します。継続中のIDへリダイレクト先を記録し、失敗した場合はそのリクエスト先を返します。公式別窓は、受理した開始と現在のキャンセルを通知する追加イベントを使います。

公式別窓で再生中だった動画を復元する際は、再開操作を WebView2 の `Runtime.evaluate` に `userGesture` 付きで渡します。時刻の取得や一時停止の復元は通常のスクリプト評価を使います。

独自プレーヤーでは最初のフレームを音声より先に準備し、一時停止中のシーク後はデコードしたフレームが表示されるまで描画を要求します。スライダーの操作確定、最小化中の待機、ウィンドウ配置にもアプリ側の差分があります。

Windows x64 の回帰テストはルートで `go test -mod=readonly ./... github.com/egoist/mygo/internal/windows github.com/egoist/mygo/ui github.com/egoist/mygo/ui/video` と `node --test player_web.test.cjs` を実行します。配布 ZIP は WebView2 Runtime を同梱せず、Windows に入っている Evergreen Runtime を使用します。
