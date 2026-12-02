# 無注入 MF の映像連番をアプリ内で照合する

固定の1920×1080/60 fps、30秒 HLS の通常 MF に限定した診断。共通 D3D11 描画の [アプリ出力計測](AppOutput-QPC.md)と同じ台帳に、MF から渡された映像の世代を加える。ここで分かる範囲は **MF のポーリング API から、アプリの描画提出・DXGI Present・テクスチャのマーカー判読まで**。

## 同じ試行で記録する境界

| 境界 | 記録と読み方 |
| --- | --- |
| MF ポーリング | `OnVideoStreamTick` の戻り QPC、HRESULT、`S_OK` で受け取った100 ns単位の映像 PTS。 `S_FALSE` にはマーカー ID を割り当てず、回数とポーリング間隔を別集計する。準備時のポーリングは起動区間として区別する。 |
| 映像転送 | ネイティブサイズやテクスチャ確保の失敗、キー付きミューテックスの取得、`TransferVideoFrame`、解放の結果を元の tick と関連付ける。取得・転送・解放すべてが `S_OK` の場合だけ新しい世代を付ける。同じリング枠を再利用しても別世代になる。 |
| UI 選択とレンダラー参照 | 選択した Bitmap の画像 ID・バージョンと共有テクスチャの世代を関連付ける。レンダラーでは同じ画像とバージョンからだけ世代を引き、参照 QPC を取る。 |
| D3D11 描画と Present | 動画バッチを実際に提出した共通レンダラーの台帳に世代を付ける。提出と Present の前後、HRESULT は既存の同じ QPC の記録を用いる。上書きされた再試行や別レンダラーにフォールバックした場合は判定を閉じる。 |
| マーカー判読 | 同じ世代を参照する従来の二段マーカーを使う。別のピクセルコピーは加えず、Map、判読または読み戻し未回収の結果を元の提出と関連付ける。 |

`OnVideoStreamTick` はその呼び出し時点で MF が返せる映像の問い合わせ。60 fps の素材と60 Hz の表示条件が揃っても、アプリのポーリングと MF のフレーム更新は同位相になるとは限らず、600回の取得・描画・表示を保証しない。欠けた ID が問い合わせから返らなかった場合、デコーダ内の未生成、ポーリング間での通過、MF 内部の選択をさらに区別する証拠はない。`TransferVideoFrame` は現在のフレームを転送し、引数に PTS は持たない。記録した PTS を転送先のコンテンツ ID に結び付けるには、以下の実際のマーカーとの照合が必要。 [OnVideoStreamTick](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/nf-mfmediaengine-imfmediaengine-onvideostreamtick) · [TransferVideoFrame](https://learn.microsoft.com/en-us/windows/win32/api/mfmediaengine/nf-mfmediaengine-imfmediaengine-transfervideoframe)

ログは固定素材の無注入 MF で診断を明示した場合だけ、あらかじめ確保した有界のメモリに保持し、終了時に既存のローカル JSON へ書く。追加のポーリング、GPU コピー、同期待ちは行わない。添付される QPC 読取りとメモリ記録にも負荷があるので、この一回は欠落箇所の診断に使う。QPC の時刻を PTS の起点に使わない。 [QueryPerformanceCounter](https://learn.microsoft.com/en-us/windows/win32/sysinfo/acquiring-high-resolution-time-stamps)

## 新しい証拠を取得できる一回

1. この検証枝の指定 SHA で [元の診断 EXE](AppOutput-QPC.md) をビルドする。通常の60 fps素材と対話セッションを使い、[窓・DPI の実測手順](AppOutput-Geometry.md)と同じ条件を維持する。
2. **起動前に** 同じ素材から参照表を作る。素材のチェックサムを照合し、FFprobe でフレームの提示順タイムスタンプ、FFmpeg で同じ提示順の両マーカーを読み、無注入の全1800 ID と60 fpsの相対 PTS が一致した場合だけ新規ファイルに書く。

```powershell
$reference = Join-Path $out 'mf-hls-reference.json'
python (Join-Path $kit 'attribute_mf.py') --fixture $normal --write-reference $reference
if ($LASTEXITCODE) { throw '固定素材の参照表を確認できません' }
```

3. 既存の `--libmpv-fixture ... --diagnostic-output ... --diagnostic-danmaku-on ...` で **無注入 MF を一回**起動する。30秒完了後に通常終了し、同じ端末で次を実行する。

```powershell
$trace = Join-Path $out 'mf-output.json'
python (Join-Path $kit 'attribute_mf.py') --fixture $normal --reference $reference --trace $trace
```

照合器は8～18秒の区間を挟む前後から、実際の動画マーカーと同じ転送世代の PTS が揃った固有 ID を最低8個ずつ要求する。参照表と MF PTS の起点の差を一つの定数で照合し、全ての対応が100 µs以内で一致することを要求する。この幅は固定素材の PTS 照合専用。時計、世代、マーカー、試行の閉鎖、固定起点が不明なら `unknown`。元のアプリ出力の600 ID 採用要件や WGC の閾値は別のまま。

`missing_ids_by_first_unproven_boundary` は、ポーリングで未返却、転送未証明、未選択、選択後またはレンダラー参照後の描画未記録、Draw 後の `S_OK` 不成立、`S_OK` 後もマーカー証拠なしを分ける。マーカー判読不能は出力の欠落として数えず、**観測不能**として残す。欠落箇所の区別ができても、出力全体の採否は `app_output_admission` と `app_output_control` で読む。物理表示、DWM が選んだフレーム、出力音は対象外。

もし将来、30 fps/60 Hz の無注入メトロノームを使う場合は、別素材、別の参照表、別試行として、余裕のある条件で同じ欠落境界が出るかを調べる。この診断器の採用対象は既定の60 fps素材。30 fpsで連番が揃った結果から60 fpsでの性能を推定しない。

共有するのは SHA、実測条件、境界別件数、採否と理由。台帳、参照表、HLS と EXE は試験端末内で使う。
