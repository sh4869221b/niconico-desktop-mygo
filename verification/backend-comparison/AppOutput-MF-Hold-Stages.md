# 30 fps 保持対照の MF 段階診断

対象は固定1920×1080/30 fps、30秒の合成 HLS 保持素材のみ。通常30 fpsの300 ID、保持30 fpsの294 ID、後端確認、150–350 msの保持検出条件は [従来の手順](AppOutput-Metronome30.md)のまま。保持後に別の ID が欠けた試行は、保持境界を計測できても比較採否は `unknown`。

## 次の一回で取る証拠

許可済み Windows 環境でこの枝の指定 SHA を、既存の診断タグと GUI リンク指定でビルドする。可能なら前回と同じ保持素材を SHA 照合して使う。別の生成素材は別の入力として記録する。既存の60 Hz、実測矩形・DPI、弾幕、一覧、追従、音量、品質固定を維持する。新しい隔離プロファイル・出力パスで、通常 GUI の MF を1回だけ起動する。試行中に画質変更、シーク、一時停止をしない。

```powershell
$fixture = $hold
$reference = Join-Path $out 'mf-hold30-reference.json'
python (Join-Path $kit 'attribute_mf.py') --fps 30 --fixture $fixture --write-reference $reference
if ($LASTEXITCODE) { throw 'Fixture reference verification failed' }

# Start-ComparisonLane の MF 環境、EXE と素材の SHA を照合した状態で起動
Start-Process $exe -ArgumentList '--libmpv-fixture', ('"' + $fixture + '"'), '--diagnostic-output', ('"' + $trace + '"'), '--diagnostic-danmaku-on', ('"' + $motion + '"'), '--diagnostic-mf-stages' -PassThru

# 30秒の再生と通常終了後、同じ端末で照合
python (Join-Path $kit 'attribute_mf.py') --fps 30 --fixture $fixture --reference $reference --trace $trace
```

`--diagnostic-mf-stages` は明示指定時に、同じ QPC で既存 `OnVideoStreamTick` の結果／PTS、転送の結果と世代、UI の選択、レンダラー参照・描画・Present、元のマーカー判読を記録する。追加の tick、画像コピー、タイマー、同期は不要。起動と定常を分けて最大8192 pollを保持し、終了時に既存のローカル台帳へ書く。枠超過や世代照合不成立は `unknown`。既存の起動専用診断を併用できるが、定常欠落の切り分けには段階フラグだけを先に使う。 [既存のMF各境界](AppOutput-MF-Stages.md) · [OnVideoStreamTick](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/nf-mfmediaengine-imfmediaengine-onvideostreamtick)

FFprobe と FFmpeg の参照表は全900提示スロットの PTS と二段マーカーを確認する。300〜305番のスロットは各々別の提示 PTS を持ち、内容は299で同一。マーカー299は PTS 起点の根拠に使わず、前後それぞれ8個以上の固有マーカーと共通起点で他のスロットを照合する。100 µsはここでの素材 PTS 同定だけの幅。予定した反復スロットは欠落に数えない。元のスロット299と反復スロットの返却は区別して記録する。

- `intentional_hold.marker_boundary` は299→306の両端で、各提出の二段マーカーと `S_OK` を確認できた場合の局所間隔。途中に異なる新規マーカーや観測不能、Present 不成立があれば局所値も `unknown`。採用判定は `app_output_admission` と `app_output_control` を読む。局所値を全区間の成功に繰り上げない。
- `missing_ids_by_first_unproven_boundary` は予定した保持以外を、MF poll 未返却、転送未証明、UI 未選択、描画なし、Present 受理なし、マーカー観測不能に分ける。終端から各段階を推定しない。
- `not_returned_poll_context` は前後に実際に返ったスロット、poll 番号・最大間隔・途中の `S_FALSE`。未返却はアプリの問い合わせ境界での観測。内部デコード、MF の候補選択、照会間を通過した可能性は残る。物理表示、聴取音は対象外。

## 再生時計を追加して調べる場合

段階だけで欠落箇所が絞れ、別途比較する必要がある場合に限り、同じ MF 保持条件の別の許可済み試行で `--diagnostic-mf-stages --diagnostic-mf-clock` と指定する。定常の既存 poll と転送が戻った後、UI 所有スレッドで `GetCurrentTime` を1回読み、直前・直後の QPC と poll の番号を記録する。時計値を再生制御に使わない。読み取りが遅ければ同じフレームの UI 選択以降と次の poll に影響し得る。

出力には検証できた区間の読取回数、異常値数、QPC で囲んだ経過の合計・p95・最大値、欠けたスロットの近くの元の読取りを示す。この経過は API と計測の境界を含み、走行全体への増分は同じ条件の時計なし試行との比較でしか推定できない。欠落、境界横断、時計の不正値があれば、その時計証拠は制限または `unknown`。起点・精度・poll との厳密な位相が未検証なので、期待 PTS が poll の間に入ったかは `unknown` のまま。再生位置は音声出力時計でも物理提示でもない。 [GetCurrentTime](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/nf-mfmediaengine-imfmediaengine-getcurrenttime) · [QPC](https://learn.microsoft.com/en-us/windows/win32/sysinfo/acquiring-high-resolution-time-stamps)

## 長尺の実再生 A/B で初めて調べること

短い合成対照で観測経路を確認した後、実施の許可があるときに**1対だけ**行う。開始前に同じ診断候補の EXE と確認済み DLL を照合し、通常プレーヤーの MF と libmpv を新しい隔離プロファイルで順に起動する。事前に方式の順を決めて記録し、起動時は MF の `MYGO_NATIVE_BACKEND` を未設定、libmpv は `libmpv-d3d11` を指定する。同一の許可済みコンテンツの同一先頭区間を使い、画質・fps・音量・音声出力先・弾幕・一覧・追従・等速、窓位置と実測クライアント矩形、モニターと60 Hzを固定する。通常 UI の libmpv 診断欄で映像矩形が変わり得るので、実測した映像矩形も比較条件に入れる。入力や画質が途中で変わる、映像矩形が揃わない場合の比較採否は `unknown`。時計・段階・合成マーカーのフラグは実再生に付けない。

| 区間 | 事前に決める観察 |
| --- | --- |
| 起動〜再生2分 | 初回映像の成功・期限、起動所要、再バッファ、実効画質と条件を記録。定常区間の件数とは別に集計。 |
| 再生2〜12分 | 操作なし。同じ動きの多い区間に対する見かけの映像停止、UI／弾幕の連続性、聴取の途切れを個別に観察。端末内では再生位置と続いた長さを記録。再バッファ表示や画質変化を別に記録。 |

映像計時の定量比較は、両方式で同じ設定・負荷の許可済み観測器が既存の窓限定校正に合格した場合だけ行い、同じ10分窓の150 ms以上の停止件数と最長間隔を報告する。校正なし、映像内容の静止との区別なし、観察漏れのいずれかがあれば定量比較は `unknown`、目視メモは症状候補として扱う。UI と音も独立に計測できた場合だけ定量化する。始動失敗や条件逸脱があれば一対を止める。共有するのは匿名化した条件、集計、採否のみ。実データ、台帳、メディア、バイナリは端末に置く。
