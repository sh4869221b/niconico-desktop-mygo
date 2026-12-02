# 固定30 fpsのMF初回映像診断

MF の初回映像が出なかった試行は起動失敗として扱う。10秒からの200 ms保持を評価するには、再生がそこまで進み、既存の [30 fps の全 ID・間隔の判定](AppOutput-Metronome30.md)を通過する必要がある。初回20秒は既存の可視時間の期限。診断の `opened_qpc` はプレーヤーを開く直前なので、この時刻から期限までの QPC 経過は可視時間とは別に読む。

## 先頭区間の比較

同じ合成レシピを使うが、通常と保持は別々の FFmpeg 符号化で生成する。Cloud で生成した30 fpsの一対では、master と high のプレイリスト、先頭セグメントの H.264 構成と最初の映像パケット、60映像パケットの PTS、DTS、フラグが一致した。保持前の5つの TS セグメントは全て SHA-256 が異なり、先頭セグメントで符号化データと全画面の復号ハッシュが一致したのはそれぞれ60件中5件だった。これは生成結果の差で、初回失敗との因果は分からない。合成対照のチェックで確認する連続 AAC と二段マーカーの一致条件は従来どおり。

手元の素材で `--check-controls` を通してから、次で先頭5本のバイト一致を調べる。素材の切り貼りや再エンコードをこの診断に加えない。

```powershell
python (Join-Path $kit 'analyze_output.py') --fps 30 --check-controls $normal $hold
if ($LASTEXITCODE) { throw 'Fixture verification failed' }
foreach ($file in @('master.m3u8', 'high/index.m3u8') + @(0..4 | ForEach-Object { 'high/seg{0:D3}.ts' -f $_ })) {
    $a = (Get-FileHash (Join-Path $normal $file) -Algorithm SHA256).Hash
    $b = (Get-FileHash (Join-Path $hold $file) -Algorithm SHA256).Hash
    [pscustomobject]@{ file = $file; equal = ($a -eq $b) }
}
```

独立 Frame Server の旧診断では、候補のフレームが取得できても時計条件で落ち、転送に進めない例があった。この枝は従来の MF 経路を使う。既存の読み取りで同じ境界を区別するため、時計と PTS の不成立ビットの考え方だけを使った。製品の `GetCurrentTime` 判定、シーク・フレーム送りの分岐、ポールの回数、描画、初回期限は元のまま。Microsoft の仕様では `Pause` とシークは非同期で、停止後の時刻はフレーム精度とは限らない。[独立方式での起動調査](https://github.com/sh4869221b/niconico-desktop-mygo/blob/b23675e0ac59bb7e33849f32255d506723e9153b/docs/validation/frame-server-startup.md) · [Pause](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/nf-mfmediaengine-imfmediaengine-pause) · [SetCurrentTime](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/nf-mfmediaengine-imfmediaengine-setcurrenttime) · [OnVideoStreamTick](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/nf-mfmediaengine-imfmediaengine-onvideostreamtick)

## 次に許可された1試行

最も情報を増やせるのは、固定 hold 素材・通常 GUI 入口・MF の1回に起動集計を付けること。前回の保持素材が端末にあれば、その SHA-256 台帳とファイルを照合して再使用する。別生成の素材は別の入力として記録する。Windows 設定や既存許可を前提とし、アプリ許可の変更を伴う場合は試行しない。通常対照や libmpv をこの起動調査のために繰り返す必要はない。

[30 fpsの準備・起動設定](AppOutput-Metronome30.md)の診断タグと Windows GUI リンク指定でこの枝をビルドする。新しい一時プロファイル、同じモニター・窓位置・クライアント寸法・弾幕条件を使い、`Start-ComparisonLane` 内で `$fixture = $hold` の MF 起動引数の末尾に `--diagnostic-mf-startup` を加える。素材と EXE の SHA 照合はそのまま使う。

```powershell
Start-Process $exe -ArgumentList '--libmpv-fixture', ('"' + $fixture + '"'), '--diagnostic-output', ('"' + $trace + '"'), '--diagnostic-danmaku-on', ('"' + $motion + '"'), '--diagnostic-mf-startup' -PassThru
```

前面で操作せずに待つ。初回期限の表示が出たらメッセージの分類を確認して通常終了する。同じアプリ内の再試行は使わない。初回映像が出たらその試行のまま30秒を完走して通常終了し、単独トレースで保持条件を確認する。以前の別 EXE の合格記録と混ぜて同一 EXE の比較を成立させない。

```powershell
$record = Get-Content -Raw -Encoding utf8 $trace | ConvertFrom-Json
if ($record.backend -ne 'mf' -or $record.fixture_fps -ne 30 -or
    $record.fixture_receipt_sha256 -ne $fixtureHash -or $record.exe_sha256 -ne $exeHash -or
    !$record.mf_startup) { throw 'Startup evidence unavailable' }
$record.mf_startup | ConvertTo-Json -Depth 6
python (Join-Path $kit 'analyze_output.py') --fps 30 --fixture $fixture --trace $trace
```

集計は初回結果で固定される。`qpc_valid` が真で、全体の `qpc_hz` と `end_qpc_hz` が一致するときに限り、同じ QPC の最初の時刻を比較する。`counts_by_value` の値は回数で、`other_values` があればその段階の値の内訳は一部不明。比較用の生台帳は端末に置く。

| 観測 | この試行で分かること |
| --- | --- |
| `open-failed`、`set-source` が未記録または失敗 | MF の初期化〜ソース指定の境界。`set-source` 成功は HLS の読込み完了を示さない。`decoder-error` は UI に HRESULT が出る場合にその数値も採る。 |
| `loopback_requests` が master／high まで、`ready-state` が0のまま | ローカル受信と MF のメタデータ準備を区別する。GET は入口の受領件数で、HTTP 成功、受信バイト数、MF による消費は不明。`hold-segment` がなければ、初回結果まで当該セグメントへの GET は受けていない。あっても先読みの可能性があり、10秒の再生到達は示さない。 |
| `tick` に0がない | 1 (`S_FALSE`)、その他 HRESULT、照会なしを分ける。`phase` は0ロード、1停止、2シーク、3無音先行再生。`seek` が成功でも非同期完了は別。`seek-notification-observed` は既存の分岐で完了通知数が増えたことを観測した回数。 |
| `tick` に0があり、転送に入らない | `tick-seeking`、`capture-still-seeking`、`capture-not-paused`、`capture-gate` を照合。ビットは 1=非有限時計、2/4=時計が手前／先、8=負の PTS、16/32=PTS が手前／先。0は既存の時計・PTS ゲート通過。 |
| ゲート通過後に `startup-frame-accepted` がない | 映像寸法、面の確保、キー付き mutex、転送の既存結果を区別する。`transfer-copied` は転送と mutex 操作が全て `S_OK`。 |
| `startup-frame-accepted` の後に `presentation-deadline` | MF は最初の画を捕捉し、UI の初回提示ハンドシェイクに到達しなかった。`ui-start-presented` はそのハンドシェイク完了であり、物理表示や音を証明しない。 |

失敗と同じ境界が再現した場合は上表の観測段階まで報告する。成功した場合は当該試行の成功として記録し、以前の失敗は原因不明のまま残す。台帳を完結できない場合も原因は `unknown`。追加の連続試行は行わない。
