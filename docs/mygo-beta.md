# MyGo ベータ版の同梱ソース

アプリの `go.mod` は `github.com/egoist/mygo v1.0.0-beta.13` を指定し、
`replace` で `dependencies/mygo` をビルドする。

- [上流の公開リリース](https://github.com/egoist/mygo/releases/tag/v1.0.0-beta.13) は
  `fbcf77d06fc99d7571974b5dc8e1c98bbdc32995`。上流の MIT ライセンスを
  `dependencies/mygo/LICENSE` と配布用の `third_party/mygo-LICENSE` に保持。
- 従来の同梱範囲（ルート、i18n、netproxy、style、transfer、ui、ui/video と
  必要な internal パッケージ）のソースと埋め込み素材を同タグから取得した。
  今回は internal/appbackend、jsexpr、sessionproxy、update/pq も含めた。
  上流のサンプル、開発サイト、テスト実行ファイル、未使用の動画は含めず、
  このアプリの回帰試験とその素材を引き継いだ。Bun と mise の設定は main の版を保持。
- 旧 beta の `c0c35cb` を上流 beta.2（`5a4a5d1`）と、
  main の `ad843cc` を上流 v0.11.1（`a6b1443`）と比較した。
  分岐点 `0358e7b` からの main 側の追加分は #185、#186、#201、#207–212 を参照。

## 引き継いだ差分

- WebView2 のナビゲーション ID、埋め込みページの全画面とウィンドウ状態、
  ユーザー操作からの再生、互換性テストを保持した。式と文の実行は
  beta.13 の internal/jsexpr の両経路で同じ操作フラグを渡す。
  公式ログイン別窓の状態と WebView の差し替えにはシグナルを使う。
- Media Foundation の初回フレーム、音量と速度、再シーク、停止中のシーク確認、
  スライダーのプレビュー、#58 の計測用ビルドを保持した。旧 engine_video.go の
  冒頭の弾幕計測待ちは ui/video.go の tickEngine に統合した。待ちが終わった後、
  同じ静止画でも描画に渡し、D3D11 またはソフトウェア描画の提示で音声を解放する。
  最小化中のタイムアウトは Context.WindowHidden と native_start_clock.go で扱う。
- main のコメント解析・NG・レーン再構築、文字サイズ、冒頭と再生中の先読み、
  DirectWrite の独立計測、輪郭・サブピクセル・アトラス再利用、GPU の事前確保と
  遮蔽判定を移植した。位置指定テキストは retained UI の DrawOver からまとめて描く。
  負の座標は通常の Text と同じ style.Offset を通してピクセル比較を維持する。
- Batch、RemapRow、ツールチップのラベル、言語指定、日本語 IME の確定前の
  Enter 抑止と取消、一覧の位置とコメント操作を保持した。IME はアプリの
  search_input.go と上流の ui/textinput.go、Windows の surface.go を使う。
  ui/tester.go の FrameAfter は合成動画の検証で時計を正確に進める。

## 上流の実装を使った箇所

- ui/tester_text.go の Tester.KeyRepeat は旧追加分と同じ Repeat イベントを送る。
  ui/shaperich.go の TextLayout は上流で公開された。文字計測・描画では
  main の LabelLayout を使い、フォント世代の照合とキャッシュは現行の
  findLayout、hashParams、Generation に合わせた。
- internal/text/dwrite_windows.go の family はフォント登録時に破棄する
  256 件の picks を持ち、旧 1 件の family キャッシュを置き換える。
  raster.go の lastPlace と glyphFast を残し、ラベル用の縁と塗りの
  組み合わせキャッシュとともに破棄する。初回のカラーアトラス確保と
  字形の保持期間は上流に合わせ、テストも実際に満杯・期限切れの状態を作る。
- internal/gpu/gpu.go の glyphInstance、prepare と batchLast はクリップの
  共用とインスタンスへの直接書き込みを行う。従来の連続グリフ用分岐は
  この経路に統合した。旧 ui/rasterscale.go の inlineTransform はなく、
  beta.13 の Painter.glyphs は変形のない一連の描画を AppendGlyphs で処理する。
  共有動画テクスチャの ID は scene.NextNativeID を使う。
- 旧 beta に残った .gitignore、GL、mobile、web、翻訳の一部は上流 v0.11.1
  と同一だったため、対応する beta.13 のファイルに揃えた。

通常の Windows CI では回帰テスト、vet、配布用とデバッグ用のビルドを実行する。
この Draft では展開した配布物の起動と公式ログイン別窓も確認する。
負荷測定は手動の Comment benchmark に分離している。
