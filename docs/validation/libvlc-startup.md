# Windows LibVLC の初回映像が出ない場合

NUCBOX では `1cfa1cb90648c2c306c802fac692e722237b0e64` の Media Foundation 対照で映像・弾幕・シークを確認でき、LibVLC は初回映像待ちの期限に達しました。その試行のループバック HLS サーバーには要求が届いていません。

## 診断の起動

合成 HLS と公式 VLC ZIP は [LibVLC 比較実験](libvlc.md) の手順で準備します。サーバー用の PowerShell で、試行専用のログを指定して起動します。

```powershell
$fixtureLog = Join-Path $lab ("startup-http-" + [guid]::NewGuid() + ".jsonl")
python tools/issue58/hls_server.py "$lab\hls" --log $fixtureLog
```

もう一方の PowerShell で同じ `$lab` を使います。診断コミットをローカル checkout した状態で、診断用 EXE をビルドします。

```powershell
go build -mod=readonly -tags mygo_libvlc -o "$lab\mygo-startup-diagnostic.exe" .
$env:MYGO_LIBVLC_DIR = Join-Path $lab 'vlc-3.0.24'
$env:MYGO_LIBVLC_DIAGNOSTICS = '1'
& "$lab\mygo-startup-diagnostic.exe" --playback-fixture http://127.0.0.1:8765/
```

診断は合成 HLS の入口で有効です。最初のフレームまでの観測と、失敗画面に残る `LibVLC startup` の一行を使います。通常の初回映像待ちの期限は20秒です。診断から別の HTTP を発行しません。表示されるのは固定ラベル、真偽値、DLL ロード失敗時の Win32 番号です。

| 表示 | 対応する段階 |
| --- | --- |
| `step=dll-path` / `dll-load` / `core-check` | VLC ZIP の配置、DLL のロード、ロード済みコアが指定ファイルと一致するか。Windows の `dll`、`core-dll`、`plugins` と各プラグインの真偽値は指定展開先にある項目を表します。 |
| `step=api-bind` / `version-check` / `instance-new` | API 解決、LibVLC 3.0 のバージョン確認、プラグインの初期探索を含むインスタンス生成。 |
| `catalog=http:… adaptive:… ts:… vmem:…` | 初期化後にコアのモジュール表に登録された項目。登録後のモジュール使用と ACL による実行許可は別途 Windows で確認が必要です。 |
| `step=media-new` / `media-mrl-check` / `player-new` / `media-set` / `media-assignment-check` | URL の登録とプレーヤーへの割当て。`mrl` と `media` の `match` は API で照合できたことを表します。 |
| `step=callbacks-set` / `waiting-start` / `preplay-state` / `audio-prepare` / `play` | 映像コールバックを登録し、再生要求とネイティブ関数の戻りを待つ段階。`play=rejected` は LibVLC が再生要求を受理しなかった状態です。 |
| `step=input` / `frame` | `play=accepted` の後の状態と到達点。`input`、`demux`、`decoded` は LibVLC 統計の正値を観測したかを示し、`frame` は映像コールバックの到達を示します。 |

`step=input` と `play=accepted` まで進み、HLS の要求が0件なら、DLL のロードと LibVLC の再生要求までは到達しています。モジュール表と `state` を合わせて、HTTP のアクセス開始前後を絞り込みます。LibVLC の統計は非同期で更新され、マニフェスト取得を常に反映するとは限りません。要求の有無はループバックサーバーの集計で判定します。

診断プロセスを閉じてからサーバーを止め、サーバー用の PowerShell で次の集計を実行します。

```powershell
@(Get-Content -LiteralPath $fixtureLog | ForEach-Object { $_ | ConvertFrom-Json } |
  Where-Object { $_.event -eq 'request' -and $_.method -eq 'GET' }).Count
```

照合に使うのは画面の `LibVLC startup` の一行と GET 件数です。VLC ZIP、展開先のパス、プロキシ設定の値、サーバーログ本文の共有は不要です。

参照資料。[Windows の LoadLibraryExW](https://learn.microsoft.com/en-us/windows/win32/api/libloaderapi/nf-libloaderapi-loadlibraryexw)・[VLC 3.0.24 のメディア統計](https://github.com/videolan/vlc/blob/6de05adcbaf2e8b85fe86aad4169393098628119/include/vlc/libvlc_media.h)
