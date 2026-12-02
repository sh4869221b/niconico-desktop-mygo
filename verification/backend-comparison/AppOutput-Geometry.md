# アプリ出力計測の矩形を一回で確認する

旧版の `unexpected-video-quad` は、変換、UV、透明度、同一バッチの複数インスタンスを一つの理由にまとめていた。旧版の出力だけでは該当分岐を特定できない。

## コードで再現できたこと

`ui.Video(...).Fit(ui.Contain)` は `fitIn` でレターボックスまたはピラーボックスを計算する。DIP 上の表示先を交差・減算して Src の割合を求め、`Painter.snap` は表示先の端をデバイスピクセルに丸める。GPU ビルダーは Src の端を UV に換算する。**1044×661 px の合成 viewport**と同じ合成ペインでも、実際の UI Painter と GPU ビルダーを通すテストで、144 DPI 相当では右端 UV が `1.00000012`、168 DPI 相当では下端が `0.999999881` になった。旧版の `[0,0,1,1]` との完全一致で両方とも拒否される。テストのペイン位置と DPI は合成条件。

| 検査箇所 | 座標と判定 |
| --- | --- |
| 描画先 | `gpu.Instance.Rect` は頂点列ではなく、viewport 内の XYWH。シェーダーは頂点 ID 0–3 で左上・右上・左下・右下の三角形ストリップを作る。幅・高さが正の軸平行変換を適用し、反転・傾斜・射影は拒否する。 |
| 平行移動と DPI | `Transform0.w` は変換時の AA フラグ。変換行の XYZ と別の意味を持つ。DIP からピクセルに変換した端数平行移動は、整数ピクセルだけを畳み込む `TranslationFolder` を通って残り得る。明示された正の軸平行スケール・平行移動はシェーダーどおり投影する。 |
| 素材と UV | 実際の Draw が参照した SRV のテクスチャを `GetDesc` で確認する。固定素材は BGRA8 の1920×1080。両ストリップ（x 240–1199、y 972・1039）を入力 UV 内に完全に含むことを要求する。UV 端の許容は100万分の1だけで、1920幅の約0.002 texel。投影には元の UV を使う。 [D3D11 GetDesc](https://learn.microsoft.com/en-us/windows/win32/api/d3d11/nf-d3d11-id3d11texture2d-getdesc) |
| クリッピング | 投影した両ストリップが viewport と画像・解析クリップの内部に入り、行ごとに実際の描画 scissor に含まれることを確認する。追加のアルファマスク、検証できない角、マーカーの一部しか描かれない更新は `unknown`。同じ画像バージョンだけの再描画は新しい映像 ID に数えない。 |

幅・高さ、UV、座標値が壊れた場合や、同じ SRV が複数の映像インスタンスに対応していた場合は判定を閉じる。マーカーのコピーは、実際に Draw が参照したテクスチャのキー付きミューテックスを保持する間に行う。白黒ガード、上下補数、時系列、QPC、Present、標本全体の連番要件は [アプリ出力の採用手順](AppOutput-QPC.md)を適用する。物理表示やキャプチャ結果の証明とは別の記録。

## 窓寸法と計測寸法

| 項目 | 読み方 |
| --- | --- |
| 指定した窓矩形 | 試験用一時プロファイルの復元入力。MyGo の Windows 復元は保存済みの物理座標から表示先を選び、保存した `width` / `height`（DIP）をその表示先の DPI で変換する。作業領域による調整や既定枠もある。 |
| 実測のウィンドウ | 既に起動した試験プロセスを `window_rect.py --pid` で確認する。外枠、DWM 可視枠、クライアントのスクリーン矩形と、その窓の DPI を別々に読む。 [GetClientRect](https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-getclientrect) · [GetDpiForWindow](https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-getdpiforwindow) |
| 描画と素材 | 台帳の `draw_size_px` または `viewport_px` は D3D11 描画先の寸法。 `scene_scale` は UI の描画倍率で、ズームも影響し得る。 `video_rect_px` とマーカーの投影はその viewport の原点からのピクセル。 `surface_size_px` は読み戻した素材テクスチャの実測寸法。 |
| キャプチャ寸法 | WGC 等を別試験で使う場合は、観測器が読んだ実フレームの `ContentSize` を別項目で扱う。この手順からキャプチャ寸法は得られない。 |

要求値と実測値が異なるだけでは判定器の拒否理由にならない。既定のプレーヤーは1060×700 DIPの外枠を要求する。実クライアント寸法だけから、保存状態の復元失敗、枠を除いた差、DPI や作業領域の影響を特定することはできない。

## 次の確認は無注入 MF を一回

1. このブランチの指定 SHA から、[元の QPC 診断手順](AppOutput-QPC.md)のタグ付き EXE をビルドする。照合済みの無注入 HLS と別の一時プロファイルを使い、測定中の窓サイズ・DPI・倍率・弾幕条件を固定する。希望寸法を反映させるための追加操作より、実際に成立した寸法の記録を優先する。
2. 通常の MF で一回起動し、再生中に `window_rect.py --pid $app.Id` を実行する。30秒の再生完了と通常終了後に同じ端末上で次を実行する。

```powershell
python (Join-Path $kit 'analyze_output.py') --geometry (Join-Path $out 'mf-output.json')
python (Join-Path $kit 'analyze_output.py') --fixture $normal --trace (Join-Path $out 'mf-output.json')
```

- `first_geometry` には最初に両行が描画範囲に入った場合の入力と投影、`geometry_failures` には拒否理由ごとの件数と最初の入力、viewport、倍率、scissor を記録する。非有限な数を含む入力はフラグで示す。`--geometry` はこの境界の確認専用で、台帳の採否は `--trace` で確認する。
- 矩形を通過しても、別の境界で失敗した場合は `unknown` とする。旧拒否と同じ条件が観測できた場合だけ、実機の理由に結び付ける。映像の600 IDが全て揃い、`control: matched` になれば、MF での計測経路を初めて確認できる。
- 共有用の結果は SHA、ウィンドウ／viewport／素材の各寸法、DPI、代表的な拒否理由または採否と有効な件数に絞る。JSON、生成媒体、EXE は端末内に置く。WGC の再実行、libmpv、保持の試行はこの一回に含めない。
