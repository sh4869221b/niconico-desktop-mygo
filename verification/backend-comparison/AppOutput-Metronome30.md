# 60 Hz のままで行う30 fpsの比較対照

同一 Windows x64 診断 EXE で、MF → libmpv の順に、各対照の**同一 HLS ディレクトリ**を各1回使う。映像は固定1920×1080/30 fps、長さ30秒、表示は既存の60 Hz。比較対象は共通 D3D11 描画の提出から Present の戻りまで。WGC、物理表示、聴取音は別の観測範囲。

## 素材と採用条件を先に固定

| 対照 | 8秒以上18秒未満の ID | 判定 |
| --- | --- | --- |
| 30 fps 無注入 | 240–539の全300 IDと後端の確認 | 150 ms以上の新しい映像 ID 間隔が0件 |
| 30 fps 保持 | 300–305を除いた全294 IDと後端の確認 | 299→306だけに150–350 msの Present 戻り間隔 |
| 既存の60 fps | 無注入600 ID、保持588 ID | [既存の採用条件](AppOutput-QPC.md) |

保持の素材では、10.000秒から6スロットの画を ID 299 に置き換えて10.200秒の ID 306 で再開する。保持による増分は **200 msちょうど**。通常周期33.333 msを加えた299→306の理想間隔は233.333 ms。アプリ出力の150–350 msは検出を確認する範囲。素材の時間指定は、符号化後の**全900スロット**の提示 PTS、二段マーカーと両素材で一致する連続 AAC パケットで確認する。

同一画像バージョンでの再描画は新規映像に数えない。新規画像バージョンで同じ ID が続く場合、保持対照の ID 299 だけを許す。意図しない欠落・重複や未確認の描画は `unknown`。30 fpsでの合格は、この表示条件で比較経路が使える証拠になる。60 fpsの出力採否は別に判定する。

## 実機で最初に行う一対

既存の60 Hz が選択されていることを読み取りで確認し、表示モードと Windows アニメーション設定をそのまま使う。[既存の Windows 準備と脚本](README.md)の DLL SHA-256、プロセス別の一時プロファイル、音量80%・等速・弾幕・一覧・追従を使う。起動シェルから `MYGO_UNCAPPED` を設定せず、再生開始時の固定 high を確認し、再生中の画質変更やシークを行わない。実際に成立した同じ窓位置とクライアント寸法、同一モニター・DPI を `window_rect.py --pid` で確認する。ウィンドウ状態の要求値は実測値と別に記録する。

この検証枝の指定 SHA のチェックアウトで、先に EXE と二つの素材を作成する。DLL は既存の検証済み絶対パスを使う。

```powershell
$kit = Join-Path $PWD 'verification\backend-comparison'
$config = Get-Content -Raw -Encoding utf8 (Join-Path $kit 'pair.json') | ConvertFrom-Json
$out = Join-Path $env:TEMP ('MyGo-30fps-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory $out | Out-Null
$normal = Join-Path $out 'normal-30'
$hold = Join-Path $out 'hold-30'
$exe = Join-Path $out 'MyGo-output.exe'
$env:CGO_ENABLED = '0'
$env:GOARCH = 'amd64'
go build -mod=readonly -trimpath -tags 'mygo_experiment_mpv,mygo_compare_danmaku,mygo_compare_output' -ldflags=-H=windowsgui -o $exe .
if ($LASTEXITCODE) { throw 'Build failed' }
$exeHash = (Get-FileHash $exe -Algorithm SHA256).Hash.ToLowerInvariant()
python (Join-Path $kit 'make_fixture.py') --fps 30 $normal
if ($LASTEXITCODE) { throw 'Normal fixture failed' }
python (Join-Path $kit 'make_fixture.py') --fps 30 --hold200 $hold
if ($LASTEXITCODE) { throw 'Hold fixture failed' }
$controls = python (Join-Path $kit 'analyze_output.py') --fps 30 --check-controls $normal $hold | ConvertFrom-Json
if ($LASTEXITCODE -or $controls.fixture_fps -ne 30) { throw 'Fixture verification failed' }
```

既存の `Start-ComparisonLane` を使うとき、60 fps専用の素材照合行を次の30 fps用照合に置き換える。トレースと弾幕台帳の保存先は対照ごとに新しい別ディレクトリにする。通常では `$fixture = $normal`、`$fixtureHash = $controls.normal_receipt` を設定する。EXE の SHA の照合は既存手順どおり。

```powershell
$checked = python (Join-Path $kit 'analyze_output.py') --fps 30 --check-fixture $fixture | ConvertFrom-Json
if ($LASTEXITCODE -or $checked.fixture_receipt_sha256 -ne $fixtureHash) { throw 'Fixture changed' }
$trace = Join-Path $out ($lane + '-output.json')
$motion = Join-Path $out ($lane + '-danmaku.json')
Start-Process $exe -ArgumentList '--libmpv-fixture', ('"' + $fixture + '"'), '--diagnostic-output', ('"' + $trace + '"'), '--diagnostic-danmaku-on', ('"' + $motion + '"') -PassThru
```

MF の通常終了後、同じ素材で libmpv を起動して通常終了する。30 fps の診断では libmpv 固有の詳細表示行を両側で省き、表示枠を揃える。MF 固有の60 fpsの段階追跡も30 fpsの両側では有効にしない。画面確認と共通描画プローブ、通常の再生経路を揃える。

```powershell
python (Join-Path $kit 'analyze_output.py') --fps 30 --fixture $fixture --trace (Join-Path $out 'mf-output.json') (Join-Path $out 'libmpv-d3d11-output.json') --motion (Join-Path $out 'mf-danmaku.json') (Join-Path $out 'libmpv-d3d11-danmaku.json')
```

**両方式で通常対照が `control: matched` の場合だけ**、新しい対照用出力ディレクトリと新しいプロファイルで `$fixture = $hold`、`$fixtureHash = $controls.hold_receipt` を使い、同じ MF → libmpv の一対へ進む。そこで保持が検出できれば、30 fpsの短い比較で同じ証拠を取れることを確認できる。60 fpsの原因を調べる作業は次の節の独立した分析で扱う。

保持対照で MF の初回映像期限に達した場合、[固定30 fpsのMF初回映像診断](AppOutput-MF-Startup.md)で初回処理と保持検出を切り分ける。

初回映像と保持境界が取れても他の連番が欠ける場合は、[30 fps保持のMF段階診断](AppOutput-MF-Hold-Stages.md)で欠落の境界を調べる。長尺比較の条件も同じ手順に記載した。

## 60 fpsの MF 未返却を調べる

既存の MF 台帳・元の無注入 HLS・その参照表が残っている端末で、再生せず次を実行する。参照表の作り方は [MF の境界ごとの診断](AppOutput-MF-Stages.md) にある。

```powershell
python (Join-Path $kit 'mf_poll_phase.py') --fixture $original60 --reference $reference60 --trace $trace60
```

欠落 ID ごとに前後の **実際に返った ID**、その poll の番号、QPC 上の戻り間隔と最大の隣接間隔、間にある `S_FALSE` 件数を集計する。前後の返却 PTS と欠落の参照 PTS の順序は分かる。旧台帳の `tick_return_qpc` はホスト時刻で、`S_OK` の PTS は返された画の時刻。素材との PTS 対応の残差が0でも、poll 時点の再生位置を示す独立採取はない。この入力で `expected_pts_vs_polls` は `unknown`。

オプションの `--clock` と `--epoch-evidence` は、別途検証済みの独立採取がある場合だけ使う。この枝の EXE は独立採取器を追加していない。証拠は同一のトレースと素材の SHA、検証済み起点資料の SHA、同一 QPC 周波数を持つ `mygo-mf-independent-poll-clock-v1`。起点資料で、再生位置を素材の最初の動画 PTS 基準に換算できること、換算と読取りを合わせた誤差上限が1 ms以下であることを確認する。 `GetCurrentTime` の前後の読み取りを同じ poll の QPC で挟み、再生中・1倍速・シークなしの範囲で単調性と進み方を検証する。対応する全 poll の有効な上下限が揃って初めて、期待 PTS が隣接する poll 戻り時刻の間に厳密に入ったかを報告する。QPC ブラケットや起点資料を `S_OK` のフレーム PTS から組み立てることはできない。 [GetCurrentTime](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/nf-mfmediaengine-imfmediaengine-getcurrenttime) · [QPC](https://learn.microsoft.com/en-us/windows/win32/sysinfo/acquiring-high-resolution-time-stamps)

### poll の取りこぼしを調べる次の設計

`ui.videoEngine.advance` は UI フレームにつき1回 `Frame` を呼ぶ。MF はそこで `OnVideoStreamTick` を呼び、返った最新フレームを `TransferVideoFrame` へ渡す。`Interval` の1/60秒は UI に次回を要求する周期で、実行の完了や垂直帰線に対する位相を保証しない。Microsoft はフレームサーバーの問い合わせを垂直帰線ごとに呼び、`S_OK` 後に現在の画を転送し、`S_FALSE` 後は次の垂直帰線を待つよう案内している。 [OnVideoStreamTick](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/nf-mfmediaengine-imfmediaengine-onvideostreamtick) · [TransferVideoFrame](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/nf-mfmediaengine-imfmediaengine-transfervideoframe)

まず既存の UI 所有スレッド上で、同じ一回の poll の前後に再生時計を読む診断が候補になる。再生時計の起点と精度の証拠を先に用意する。追加読み取りで転送や次の poll が遅れ得るため、そのコストも記録する。poll が遅れていると分かった場合に限り、別実験で対象出力の垂直帰線通知を所有スレッドへ一回だけ届ける設計を検討する。`WaitForVBlank` はブロッキングなので UI スレッドで待たせず、通知の合流・遅着・出力の移動を検証する。通知側は MF を呼ばず、既存の一系統の tick→transfer を保つ。それでも UI が忙しければ回数は増えない。期待 PTS の通過が poll 間にあった場合も、MF の内部でいつ画が取得可能だったかは別に残る。 [WaitForVBlank](https://learn.microsoft.com/en-us/windows/win32/api/dxgi/nf-dxgi-idxgioutput-waitforvblank)

Go の別ゴルーチンで同じ MF を追加ポーリングする案は採用しない。現在のエンジンは STA で生成され、UI が所有するリングと `shown` を更新する。COM ポインターの生渡しや D3D のマルチスレッド保護だけでは、COM のアパートメント規則、二重 tick と転送順、停止・seek・所有権を満たせない。単独の常駐スレッドへ移すなら COM の所有とメッセージ処理、tick・transfer・shutdown の一体移設、世代の安全な引き渡しが必要で、今回の対照とは分離する。 [COM の STA](https://learn.microsoft.com/en-us/windows/win32/com/single-threaded-apartments) · [D3D11 のマルチスレッド保護](https://learn.microsoft.com/en-us/windows/win32/api/d3d11_4/nn-d3d11_4-id3d11multithread)
