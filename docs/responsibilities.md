# 画面・再生・永続化の担当範囲

公式ページ、Web プレーヤー、独自プレーヤーの間で移動できます。別の動画や画質に切り替わってから届く結果は、その操作を始めたページや再生処理に所属します。この区別を画面の寿命、外部サービスとの通信、データの変換、設定の保存にも適用しています。

| 変更前 | 現在の担当 | この境界にした理由 |
| --- | --- | --- |
| 起動関数から設定を読み、画面と終了イベントも管理 | `startup_settings.go` の `newBrowser` がファイルを読み、`main.go` がウィンドウ作成・サービス接続・終了を担当。入力と表示は `browser.go` | 起動時に一部の設定が壊れていても、他の設定を復元し、元ファイルを保護できる |
| 保存項目、画面遷移、動画情報のリンクが別々に URL を解釈 | `routes.go` の `resolveNavigation` が識別用 URL と実際に開く対象を返す。許可する Web URL とサムネイルの配信先は `internal/nicourl` | 開始時刻・検索の並び・ページ番号を保持。アプリで扱わない条件は公式画面に渡す |
| 一覧の通信・セッション・応答変換が画面の判断と混在 | `catalog_http.go` が接続先、上限、タイムアウトを管理。WebView2 との変換は `session_cookies.go`。一覧・検索・公開動画の変換は `catalog_list.go`、`catalog_search.go`、`catalog.go` | 未取得の行もページ内の位置を維持し、非公開一覧の情報を公開検索に使わない。通信なしで変換を検証できる |
| 公式画面とプレーヤーが個別に新規ウィンドウを判定 | `internal/nicourl.ParsePopup` が共通の条件を判定。`official_webview.go` と `player_webview.go` が各ビューのイベントを処理 | 通常の移動、ログイン、動画再生の行き先は別。閉じたビューの通知を新しい画面に適用しない |
| 画質 UI・配信取得・中継がトラックやプレイリストを解釈 | `internal/delivery` の `Outputs`、`Allowed`、`Extension`、`RewritePlaylist` がデータを処理。HTTP は `native_stream.go` と `native_hls.go` | 変換を再生・通信なしで試験できる。再生許可の取得と、再生中だけ存在するローカル中継の Cookie を分離 |
| 独自プレーヤーの描画処理で配信準備、デコーダーと再開位置も管理 | `native_session.go` が再生要求の所有権、初回表示、失敗時の復帰と時刻取得を担当。`native_player.go` は表示と操作を担当 | 画質切替も新しい再生要求として扱う。閉じたストリームの結果を破棄し、音量・一時停止・再生位置を復元 |
| コメント取得とプレーヤーに NG 適用・表示順の規則が混在 | `native_comment_data.go` で本文行と弾幕を対応付け、`visible` で同じ行を抽出。`native_metadata.go` は取得と世代照合、`native_comments.go` は画面に反映 | 一覧と弾幕で表示順が違っても、同じ投稿者を非表示にできる。再取得や NG 変更でヒートマップも更新 |
| メイン画面の保存コールバックが登録・視聴履歴・ファイル更新を兼務 | `library.go` の `addPin`、`recordVisit` が変更を判断。`history_record.go` がプレーヤーから記録要求を作り、`library_store.go` が排他下で再読込・適用・保存。書き込み手順を `internal/settingsfile` に統一 | 保留中の編集を再試行できる。遅延したタイトル更新で削除済みの履歴や他プロセスの新しい視聴を置き換えない |

## 変えない契約

- プロファイル名 `NiconicoDesktopMyGo`、WebView2 セッション名 `niconico-desktop-mygo`、ファイル名、JSON のフィールド、登録 500 件・視聴履歴 100 件の上限は同じです。既存の Go 版のデータ変換は不要です。
- ログイン状態の保存は WebView2 に任せます。API 専用 Cookie はカタログでだけ使用し、再生には対象ドメインと用途を限定した Cookie を使います。サムネイル取得は匿名のままです。
- 設定、NG、音量、画質、履歴には異なる保存条件があります。通常終了時は各保存の完了を待ち、失敗時は再試行できる状態を保ちます。OS のセッション終了時は従来どおり音量保存の待ち時間を制限します。
- コメントの正規化・配置と時刻表示は [go.mod](../go.mod) で固定した共有モジュールの公開 API を利用します。過去の形式も扱うコメント変換、動画単位の匿名投稿者、初回表示の待ち方、ヒートマップの終端と区分数は本アプリの仕様です。MyGo、Media Foundation、Direct3D の本体には変更がありません。

## 回帰の確認

1. `go test ./...`、`go vet ./...`、レース検査に対応する環境で `go test -race ./...`、`node --test player_web.test.cjs` と `python -m unittest discover -s tools/issue58 -p "test_*.py"` を実行します。
2. Windows では [配布形式の試験](../.github/workflows/ci.yml) の ZIP と SHA256SUMS.txt を照合して新しいフォルダーへ展開します。PowerShell で `$env:RUNNER_TEMP = $env:TEMP` を設定して、リポジトリ直下から `./tools/releasecheck/smoke.ps1 '展開先\NiconicoDesktopMyGo.exe' 'Niconico Desktop MyGo dev'` を実行します。公式ログイン画面は [専用の試験手順](official-login-window-test.md) に沿って開閉のみを確認します。
3. 変更前のコミットがあるチェックアウトで `./tools/compare-comments.ps1 -Baseline 077a21ee09ff4bf80738b489accd6ba02766c384 -FramesOnly` を実行します。合成コメントと映像を使用します。実機の D3D11 描画も含む比較には `-FramesOnly` を `-RenderD3D11 -FullHD -Rounds 5` に変更します。普段使うプロファイルや認証情報のコピーは不要です。
