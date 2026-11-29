# #57: 別窓・公式 WebView からのフォーカスと読み上げ

状態: **旧ビルドでタグ検索後の見出しフォーカスの欠落を確認。修正ビルドの Windows 実機追試が必要**。
Windows x64 artifact `15267190837`、main `5d178f00d545b2ae57c5a1c955f631d8e3cab3ec`（[Windows CI](https://github.com/sh4869221b/niconico-desktop-mygo/actions/runs/46153497683)）を専用プロファイルで起動した。公開動画 `sm1097445` の詳細から公式 WebView 別窓を開き、Alt+F4 で閉じてメインで Tab を一度押すと「音楽」タグに枠が付き、Enter でタグ検索へ遷移した。UIA が返した focused 要素は検索欄のままだった。Alt+Left での戻りと F6 の領域移動でも、描画と UIA の差が見られた。

NucBox で PR #114 の `757f8613031f0d7faffe6a3f8bed288bb5cc0a84`、Windows x64 artifact `15266374986` を未ログイン・隔離プロファイルで再試験した。購読状態にかかわらず Windows の通知を送る候補でも、Tab 後に「音楽」の青枠とタグ検索を確認し、Windows のアクセシビリティ表示は検索欄を focused と判定した。
自動テストは、ウィンドウのフォーカス復帰、Tab・F6 が選んだ要素と native accessibility tree の一致、および購読がない場合の Windows プロバイダーの通知経路を検証する。実際の Windows UIA クライアント、別窓の WebView2、Narrator / NVDA の発話は以下で確認する。

旧 PR head `9a8d62d79d5110a2f363eca6bb2a3d29dcfc2e20`（統合コミット `a5410f35461e6a05727db7cbc26ca6b9d7663614`）の NucBox 試行では、3 回のキーボード遷移で操作前のタグ／「戻る」の名前が画面、独立 UIA、Narrator History で一致しました。操作直後の結果側は Pane となり、見出しの発話はありませんでした。詳細へ戻った際の読み込み完了の重複発話も観測しました。Cloud の再現テストではアプリが出す完了通知は 1 回で、重複発話の発生経路は未特定です。

修正ビルドでは動画詳細または独自プレーヤーのタグをキーボードで開くと、結果見出しに一度だけフォーカスを移します。成功・0 件・通信失敗で見出しを維持し、利用者が読み込み中に Ctrl+L などでフォーカスを移した場合はその位置を保ちます。0 件、失敗、再試行の案内と既存の読み込み通知は従来どおりです。

```powershell
git rev-parse HEAD
go test -mod=readonly -run 'Test(TagTransitionKeepsNativeResultKeyboardAccessible|TagResultsKeepHeadingOnEmptyOrFailedLoad|PlayerTagKeyboardActivationFocusesMainResultHeading|PointerTagActivationKeepsExistingFocusBehavior|DetailReturnQueuesOneAppLoadedAnnouncement|NativeControlsReturnAfterOfficialModeIsDismissed|PlaybackWindowFocusReturnKeepsTabAndF6InNativeRegions)$' -count=1 -v .
go test -mod=readonly -run '^TestUIAFocusPublishesWinEventWithoutUIAEventSubscription$' -count=1 -v github.com/egoist/mygo/internal/windows
go build -mod=readonly -o NiconicoDesktopMyGo-a11y.exe .
```

## NucBox の記録手順

既に使える Narrator、次に NVDA を **別々に**実施。未導入のものは未検証とする。Windows ビルド・読み上げソフト/版・アプリ exact SHA・キー操作を記録する。
読み上げを有効にして次の各遷移を 3 回実施し、画面録画（音声とキー操作付き）に窓名・実際のフォーカス枠・発話の全文・重複発話・待ち時間を残す。

1. メインの動画詳細→タグ→検索結果。キーボードでタグへ移り Enter。どの窓が前面になり、最初に何を読み、Tab でどこへ進むか。
2. 独自プレーヤー別窓→タグ→メインの検索結果。再生継続と、前面窓・フォーカス枠・UIA の一致を確認。
3. メインの公式ページ→「独自UIに戻る」。マウスとキーボードを分け、復帰直後・最初の Tab 後の窓名/要素/発話を記録。
4. 公式 WebView の動画→タグ検索がメインに開く場合も、別窓内の復帰とメインへの移動を別に記録する。
5. 再現に使った動画で公式別窓を Alt+F4 で閉じ、メインで Tab を1回。画面の枠、`global_focus`、同じ窓の `nodes[].focused` を記録してから Enter でタグ検索を確認する。Alt+Left と F6 もそれぞれ試す。Narrator / NVDA を起動する前の UIA スナップショットと、発話を記録する試行は別に残す。

## 読み取り専用 UIA スナップショット

実機でアプリの PID を確認。対象アプリ以外の名前やテキストは記録しない。

```powershell
Get-Process NiconicoDesktopMyGo-a11y | Select-Object Id,MainWindowTitle
powershell -NoProfile -File tools/issue57/snapshot-uia.ps1 -ProcessId <PID> -Label before-tag -Output before-tag.json
# 対象アプリに戻って遷移操作。PowerShell を前面に戻す前に録画で即時フォーカスを残す
powershell -NoProfile -File tools/issue57/snapshot-uia.ps1 -ProcessId <PID> -Label after-tag -Output after-tag.json
```

このコマンドを PowerShell にフォーカスして実行すると、その操作自体がフォーカスを変える。即時フォーカスの証拠にする場合は、別の操作者/タスクから実行するか、次のように **バックグラウンドのプロセス**を事前予約してからアプリへ戻る。主観的な「戻った」と混ぜない。

```powershell
$script = (Resolve-Path tools/issue57/snapshot-uia.ps1).Path
$job = Start-Job -ArgumentList $script,<PID>,"$PWD/after-return.json" -ScriptBlock {
    param($script,$targetProcess,$destination)
    Start-Sleep -Seconds 8
    & $script -ProcessId $targetProcess -Label after-return -Output $destination -FocusOnly
}
# 8 秒以内にアプリへ戻り、検証する遷移を実施
Wait-Job $job | Receive-Job
Remove-Job $job
```

`-FocusOnly` は対象アプリの全体フォーカスを問い合わせ、ツリーを巡回しません。窓の各要素も確認するときはスイッチを外します。`global_focus`、`global_focus_process_id`、各窓の UIA `focused` / `focusable` / `bounds` と録画を対応付けます。別 PID の子要素は名前や本文を採取しません。WebView2 の子要素は別プロセスになる場合があるため、PID だけで一致を判定しません。
UIA snapshot は 1 時点の tree であり、読み上げの発話やイベント順を保証しない。スクリプトは UI 操作・設定変更を行わない。

## Windows プロバイダーとクライアントの照合

検証用 EXE の起動 PowerShell で、新しい絶対パスを `MYGO_UIA57_TRACE` に設定する。既存の隔離プロファイルで起動したプロセスだけに設定を継承し、終了後に変数を取り除く。

```powershell
$env:MYGO_UIA57_TRACE = Join-Path ([System.IO.Path]::GetTempPath()) ("mygo-uia57-" + [guid]::NewGuid() + ".jsonl")
$tracePath = $env:MYGO_UIA57_TRACE
# 検証用を隔離プロファイルで起動し、次の試行を実施
Remove-Item Env:MYGO_UIA57_TRACE
```

1. メインの詳細を表示した状態でバックグラウンドからスナップショットを 1 回取得し、UIA ツリーを有効にする。
2. `sm1097445` の詳細から公式 WebView 別窓を開く。上の `Start-Job` で別の出力を事前予約したうえで、別窓を Alt+F4 で閉じてメインで Tab を一度押す。取得が終わるまでフォーカスを変えずに「音楽」の青枠を記録する。その後 Enter でタグ検索を確認する。同じ現象を普段のアクセシビリティ表示と、新しく起動したスナップショットの両方で確認する。
3. スナップショットの `global_focus_started_utc` と `global_focus_finished_utc` の範囲を JSONL と照合する。`parent_wm_set_focus` と `surface_wm_set_focus` で親から native surface への復帰、`foreground_focus_hwnd` で前面入力キューを確認する。`tree_received` の `tree_focus` は描画後に UI が渡した ID、`focus_committed` はプロバイダーが公開した ID。続く `provider_get_focus` と `provider_has_keyboard_focus` の応答を同時刻の Windows クライアント結果と比べる。
4. HWND が戻っていなければ復帰経路を調べる。描画後のツリーに新しい ID が現れなければ UI からツリーまでを調べる。新しい ID を `GetFocus` が返し、対応要素の真偽も一致するのにクライアントの結果だけが古ければ、クライアントまたは UIA のキャッシュを調べる。クライアントの問い合わせに該当するコールバックがなければ、別プロバイダーの選択も切り分ける。

診断用アプリは既存の [artifact 15268125171](https://github.com/sh4869221b/niconico-desktop-mygo/actions/runs/46155973112/artifacts/15268125171)（head `6eff9e633459c40c7ce24bb7763a08da1397ae9f`）をそのまま使用できます。新しいスナップショットの試験では、一般のアクセシビリティクライアントや読み上げソフトは別の回にし、この回に並行の UIA 問い合わせができるだけ入らないようにします。取得後に次を実行します。

```powershell
python tools/issue57/compare_focus.py after-return.json $tracePath
python -m unittest discover -s tools/issue57
```

MyGo の子要素は 64 bit のノード ID を下位・上位の符号付き 32 bit に分け、UIA の RuntimeId の末尾に渡します。総合判定はスナップショット取得区間内の `GetFocus` と同一要素への `HasKeyboardFocus` が一致する場合に限ります。クライアントが別要素のプロパティだけを問い合わせた場合、総合判定は `inconclusive` ですが、`get_focus_suffix_relation` で `GetFocus` との末尾比較を残し、`client_node_property_queries` でクライアントが示した要素への問い合わせを数えます。これらを使い、プロバイダーから応答がなかった場合と、応答した要素がクライアント表示と異なる場合を分けます。共有するのは比較結果の JSON と試験条件だけにします。[Windows の RuntimeId 仕様](https://learn.microsoft.com/en-us/windows/win32/api/uiautomationcore/nf-uiautomationcore-irawelementproviderfragment-getruntimeid)

診断ファイルは新規作成時だけ書き込む。フォーカス診断は最大 12,000 行で、記録するのはイベント、UTC、数値のウィンドウ・要素 ID、role、真偽だけ。名前、入力文字列、URL は含まない。I/O を伴うので、診断なしでの挙動と比較し、所要時間の測定には使わない。

## Narrator の読み上げ履歴と UIA イベント数

Windows では、アプリが `Announce` に渡すテキストを専用の polite live region の Name に保持します。更新済みの Name は UIA から取得でき、通知には `LiveRegionChanged` を使います。この専用要素については、同じ更新で Name のプロパティ変更通知も送る経路をなくしました。通常要素の Name 変更、UIA と WinEvent のフォーカス通知、検索完了の通知条件は従来どおりです。

1. 隔離プロファイルで Narrator と NVDA を別々に使います。動画詳細→タグ、独自プレーヤー別窓→タグ、公式メイン→独自UI を各 3 回、連続して同じタグを検索する操作も実施します。見出しと次の Tab、別窓を Alt+F4 で閉じた後のフォーカスも記録します。0 件やエラーを試せる場合は、案内と再試行ボタンを確認します。
2. 各試行の開始・終了 UTC と、完了・0 件・エラー通知の履歴出現回数を記録します。履歴だけを見た場合は音声未聴取と記載します。音を聴取できる場合は、履歴件数と実際に聞こえた回数を別に数えます。
3. 同じ手順を `MYGO_UIA57_TRACE` を指定した新規プロセスで繰り返し、アプリを終了した後に下の例で試行の UTC 範囲とメイン窓に絞ります。読み込み開始も 1 件のイベントなので、完了通知の件数と取り違えないよう、操作と記録の順序を照合します。

```powershell
# 各値はその試行で記録した UTC と、対象トレースのメイン窓 HWND に置き換える
$from = [datetimeoffset]::Parse('<start UTC>')
$until = [datetimeoffset]::Parse('<end UTC>')
$main = [uint64]'<main window hwnd>'
Get-Content -LiteralPath $tracePath | ForEach-Object { ConvertFrom-Json -InputObject $_ } |
  Where-Object {
    $_.event -eq 'uia_polite_live_region' -and $_.parent_hwnd -eq $main -and
    [datetimeoffset]$_.utc -ge $from -and [datetimeoffset]$_.utc -le $until
  } | Select-Object utc, state
```

`state` が true の行は `UiaRaiseAutomationEvent` が失敗を返さなかった試行です。クライアントへの配信や発話を示す値ではありません。このイベントはフォーカス診断の上限とは別に最大 512 行まで記録されます。共有するのはイベント数・順序・履歴件数と試験条件です。読み上げテキストやトレース本体はローカルに残します。

| SHA / 読み上げ/版 | 遷移/操作 | 復帰直後の窓と画面枠 | UIA focused の名前/role | 最初の発話 / 重複 | 最初の Tab 後 | 判定 |
|---|---|---|---|---|---|---|
| 45edceb / 初回報告 | 公式→独自 UI | 復帰確認、差の報告あり | 詳細未記録 | 未検証 | 未検証 | 部分確認 |
| 新 exact SHA / Narrator | 各遷移 | 未実施 | 未実施 | 未実施 | 未実施 | 未検証 |
| 新 exact SHA / NVDA | 各遷移 | 未実施 | 未実施 | 未実施 | 未実施 | 未検証 |

- [x] Cloud: native tree / キーボード遷移の回帰テスト
- [ ] NucBox: snapshot スクリプトの動作確認
- [ ] NucBox: Narrator のタグ・別窓・公式復帰と音声記録
- [ ] NucBox: NVDA の同じ遷移と音声記録
- [ ] 差が再現した必要な遷移だけ修正し、同条件で再測定
