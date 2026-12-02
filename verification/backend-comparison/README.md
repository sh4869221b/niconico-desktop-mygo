# MyGo 診断ビルドの弾幕条件を揃える短時間比較

公開候補 `5f5b078e146ec8398726bed4f499db98dbcf74a9` を基に、独立した診断ソース `68ec1fc407a7c2c7cf4f1b31f2a4a63e96816bd5` をタグ付きで一度だけビルドする。最初の一対は **同一 EXE の Media Foundation 対照 → libmpv D3D11、各1プロセス・各1回**。この手順は観測が比較に使えるかを確認する短時間の予備試験。

両側とも `--libmpv-fixture` を用いる。初回の `master.m3u8` は **1920×1080・60 fps の1表現だけ**を指し、画質欄は「自動」のまま操作しない。ウィンドウ名で初回プレイリストを、素材のハッシュと復号メタデータで実画質を照合する。640×480 の過去データとは別の条件。コメントも両側とも候補の同じ生成処理で、時刻2秒から70秒まで2秒間隔で同じ文字列を使う。実際のコメント表示位置も照合する。

## Windows x64 で準備

通常権限と既存の GitHub 認証を使う。Go 1.27.4、Python 3.11 以降、FFmpeg（`libx264` と AAC）、D3D11、通常の音声出力を用意する。`$kit` はこのディレクトリ、コマンドの開始位置は対象リポジトリの既存クローン。

```powershell
$kit = 'C:\path\to\verification\backend-comparison'
$config = Get-Content -Raw -Encoding utf8 (Join-Path $kit 'pair.json') | ConvertFrom-Json
$out = Join-Path $env:TEMP ('MyGo-same-exe-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory $out | Out-Null
$fixture = Join-Path $out 'hls'
python (Join-Path $kit 'make_fixture.py') $fixture
if ($LASTEXITCODE) { throw 'Fixture generation failed' }

git fetch --no-tags origin ('refs/heads/' + $config.candidate.ref)
if ($LASTEXITCODE) { throw 'Diagnostic ref fetch failed' }
git merge-base --is-ancestor $config.candidate.sha FETCH_HEAD
if ($LASTEXITCODE) { throw 'Pinned diagnostic source is absent from the fetched ref' }
$source = Join-Path $out 'candidate'
git worktree add --detach $source $config.candidate.sha
if ($LASTEXITCODE) { throw 'Pinned diagnostic checkout failed' }
$env:CGO_ENABLED = '0'
$env:GOARCH = 'amd64'
$exe = Join-Path $out 'mygo-pair.exe'
Push-Location $source
$tags = $config.candidate.build_tags -join ','
go build -mod=readonly -trimpath -tags $tags -ldflags=-H=windowsgui -o $exe .
if ($LASTEXITCODE) { throw 'Build failed' }
Pop-Location
$exeHash = (Get-FileHash -Algorithm SHA256 $exe).Hash.ToLowerInvariant()
$fixtureHash = python (Join-Path $kit 'verify_pair.py') --check-fixture --fixture $fixture
if ($LASTEXITCODE) { throw 'Fixture verification failed' }
```

公式 v0.42.0 の Windows x64 LGPL ZIP と、展開した `libmpv-2.dll` の SHA-256 を `pair.json` と照合する。DLL は Windows 側で用意し、以下の `$dll` には照合後の絶対パスを入れる。生成スクリプトは高画質の HLS 素材を一つだけ生成する。候補の入口が存在確認する `economy/index.m3u8` も同じ素材を参照する。再生中の画質変更には別素材と別試行を使う。[mpv 公式リリース](https://github.com/mpv-player/mpv/releases/tag/v0.42.0) · [候補の個別機能試験](https://github.com/sh4869221b/niconico-desktop-mygo/blob/5f5b078e146ec8398726bed4f499db98dbcf74a9/docs/validation/libmpv-d3d11.md)

## MF → libmpv を各1回

デスクトップ上のサンプル位置を揃えるため、独立した一時プロファイル二つへ同じ `player` 窓状態を先に書く。MyGo の復元時に画面の作業領域で調整される場合があるので、採否は起動後の物理ピクセル実測で決める。前面・非遮蔽の同一モニター、同一 DPI・リフレッシュ。Windows のアニメーション効果は現状のままにする。比較対象 EXE と合成データは二回とも同じファイルを使う。別のキャプチャ、追加のデバッグ表示、負荷採取ツールを片側だけで使わない。

```powershell
$dll = (Resolve-Path 'C:\path\to\libmpv-2.dll').Path
if ((Get-FileHash $dll -Algorithm SHA256).Hash -ine $config.libmpv.dll_sha256) { throw 'DLL SHA-256 mismatch' }
function Start-ComparisonLane([string]$lane) {
    $roaming = Join-Path (Join-Path $out $lane) 'roaming'
    $local = Join-Path (Join-Path $out $lane) 'local'
    $state = Join-Path $roaming $config.window.appdata_name
    New-Item -ItemType Directory -Path $state, $local -ErrorAction Stop | Out-Null
    $x, $y, $w, $h = $config.window.requested_outer_xywh_px
    @{
        player = @{
            x = $x
            y = $y
            width = $w
            height = $h
            pixelX = $x
            pixelY = $y
            pixelWidth = $w
            pixelHeight = $h
        }
    } | ConvertTo-Json | Set-Content -Encoding ascii (Join-Path $state 'window-state.json')
    $names = @('APPDATA', 'LOCALAPPDATA', 'MYGO_NATIVE_BACKEND', 'MYGO_LIBMPV_DLL', 'MYGO_LIBMPV_HWDEC')
    $old = @{}
    foreach ($name in $names) { $old[$name] = [Environment]::GetEnvironmentVariable($name, 'Process') }
    try {
        $env:APPDATA = $roaming
        $env:LOCALAPPDATA = $local
        $env:MYGO_LIBMPV_DLL = $dll
        [Environment]::SetEnvironmentVariable('MYGO_NATIVE_BACKEND', $config.backend_env.$lane, 'Process')
        Remove-Item Env:MYGO_LIBMPV_HWDEC -ErrorAction SilentlyContinue
        if ((Get-FileHash $exe -Algorithm SHA256).Hash -ine $exeHash) { throw 'Executable SHA-256 mismatch' }
        $currentFixtureHash = python (Join-Path $kit 'verify_pair.py') --check-fixture --fixture $fixture
        if ($LASTEXITCODE -or $currentFixtureHash -ne $fixtureHash) { throw 'Fixture changed' }
        $motion = Join-Path $out ($lane + '-danmaku.json')
        Start-Process $exe -ArgumentList '--libmpv-fixture', ('"' + $fixture + '"'), $config.danmaku_diagnostic.flag, ('"' + $motion + '"') -PassThru
    } finally {
        foreach ($name in $names) { [Environment]::SetEnvironmentVariable($name, $old[$name], 'Process') }
    }
}

$app = Start-ComparisonLane 'mf'
```

MF の窓で下記の確認を行い、通常どおり閉じる。プロセスの終了を確認してから次を実行する。

```powershell
if (-not $app.WaitForExit(15000)) { throw 'MF process still running' }
$app = Start-ComparisonLane 'libmpv-d3d11'
```

libmpv 側も一対の観測が終わったら通常どおり閉じ、同様にプロセス終了を確認する。

- 開いた試験窓で `合成 HLS · master.m3u8`、開始0、弾幕・一覧・追従 ON、音量80%、ミュート解除、等速を確認する。最初から設定を変えず、連番480〜1079（素材の8秒以上18秒未満）を試す。条件を外した場合は `unknown` とし、シークで戻したり繰り返したりしない。
- 試験プロセスを指定して `python (Join-Path $kit 'window_rect.py') --pid $app.Id` を実行する。両側で外枠、クライアント、DWM 可視枠、映像・マーカー ROI と弾幕原点の物理座標を一致させる。このコマンドは外枠・クライアント・DWM 可視枠を読む。映像・マーカー ROI と弾幕原点は採用対象の観測器などで実測し、ウィンドウ寸法から推定しない。libmpv 側だけの診断欄で映像位置が異なる場合は `unknown`。候補の表示変更やバックエンド別の ROI 補正は行わない。
- 映像連番は素材の二段マーカーだけから読む。セル中心は映像内の `x = 0.125 + (col + 0.5)/32`、`y = 0.9, 0.9625`。左右の白、列1の黒、列2–14の上下反転を検証し、上段の下位ビット順で復号する。UI や弾幕の変化は別に観測する。音声時計は libmpv の WASAPI/`audio-pts` と MF 側の独立した検証済み音声時計の有無を個別に記録する。MF の映像 PTS や再生位置で代用しない。音声時計は聴取・音切れを証明しない。

## 弾幕の診断オプトインと採用条件

二つのタグがある Windows x64 の診断ビルドで、合成フィクスチャ入口に `--diagnostic-danmaku-on <新規JSONの絶対パス>` を明示した場合だけ、試験用の一時ブラウザーが既存の「弾幕を表示」方針を使う。オプションなしでは診断タグ付きでも従来どおり OS に従う。OS のアニメーション効果、MyGo の ReduceMotion 自体、UI のほかの動作は変えない。

アプリは Windows のクライアント領域アニメーション設定を読み取り専用で起動前と通常終了時に確認する。画面で観測した最初・最後の MyGo ReduceMotion、弾幕方針、実効弾幕フラグ、中途で観測した変化の有無、オーバーライド適用の有無を新しいローカル JSON に記録する。終了後に `mf-danmaku.json` と `libmpv-d3d11-danmaku.json` を確認し、記録は試験端末内で使う。

- 両側で元の Windows 設定が同じで、各側の前後の読み取りが成功して安定していること。MyGo ReduceMotion はその設定を反映する。Windows のアニメーション効果が OFF なら、MyGo ReduceMotion は ON のまま。
- 両側で明示オーバーライドが適用され、前後とも方針 `show` かつ弾幕が有効で、中途の観測状態も変化していないこと。これは設定の証拠であり、動く弾幕の目視や映像連番は別に確認する。
- 受領できない、空の JSON、異なる状態、読み取り失敗は `danmaku_condition: unknown` とし、映像比較も採用しない。Windows の設定変更や通常版でのオーバーライドを試さない。

## 窓限定 WGC の採用

有効な証拠がある場合だけ、すでに許可された**同一の窓限定観測器・設定・観測負荷**を使う。自窓限定の WGC を別プロセスの窓に転用しない。このソースは WGC の起動、対象範囲の変更、新たな権限取得を行わない。過去の自窓正常対照では捕捉されなかった連番があり、採用済みの校正として扱えない。

既存の条件を維持する。正常・200ms保持・通知欠落・遮蔽・取得停止の各合成校正で元の合否を確認し、対象窓と範囲、映像と独立した UI の証拠、窓と ROI、カバレッジ、既知の取得／キュー欠落、時計の起点・周波数・単調性が検証済みであることを確認する。WGC の先行上限は **1 ms**、古さは **2 s**、既存のアプリ時刻アンカーを使う場合の読み取り幅は **100 µs**。既存ゲートの合格はこの3数値だけから推定しない。同じ観測器設定でも候補の診断行によるアプリ内負荷は残る。この一対から描画方式だけの性能差を結論づけない。

```powershell
$evidence = Join-Path $out 'evidence.json'
python (Join-Path $kit 'verify_pair.py') --template | Set-Content -Encoding ascii $evidence
# 元の合格証拠と実測に基づき、埋められる値だけを記入する。
$mfMotion = Join-Path $out 'mf-danmaku.json'
$mpvMotion = Join-Path $out 'libmpv-d3d11-danmaku.json'
python (Join-Path $kit 'verify_pair.py') --evidence $evidence --exe $exe --fixture $fixture --motion-mf $mfMotion --motion-libmpv $mpvMotion
```

各試行の `candidate_sha`・`exe_sha256`・`fixture_receipt_sha256` は手順で照合した値。WGC の `observer_sha256` と `config_sha256` は許可済み観測器の実ファイルと実際の設定の SHA-256（小文字）。合否と負荷のフラグは既存の観測証拠から転記し、空欄の根拠は推測しない。 `marker_ids` は採用対象区間で実際に取得した順の番号。同一画像の再取得は同じ番号として残す。取得時刻や時計エラーの原因は元のローカル記録で確認する。片側でも不足、合成校正の失敗、実矩形差、異なる観測器設定があれば `video_timing: unknown`、終了コード2。成功は短い一対の映像観測の採用だけを表す。UI／弾幕の観察と音声時計は `observations` に分けて記入する。音声時計の出所は libmpv の `libmpv-audio-pts`、MF の独立して検証できたプロセス時計は `qualified-process-audio-clock`。取得できた時刻をミリ秒で記入し、時計が不明または進まなければ `unknown` のままにする。画像、PCM、ログ、実機パス、個人情報を公開する必要はない。

Cloud の比較テストは `python -m unittest discover -s verification/backend-comparison -v`。診断ソースの `go test -mod=readonly -run '^Test(FixtureDanmakuRequiresDiagnosticBuild|OrdinaryFixturePlayerFollowsOSMotion)$' .` は、通常ビルドの OS 追従をヘッドレス UI で確認する。Windows 用の実験タグのみの試験 EXE と両タグの診断アプリはクロスビルドできる。Windows の起動と OS 読み取り、実矩形・弾幕位置、窓限定 WGC、実音声は未確認。
