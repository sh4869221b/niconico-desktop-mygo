# Windows x64 の libmpv 0.42.0 と MyGo の合成再生

基点は MyGo アプリの `54338f0fe4e79fb4081b2a9fd0fc11b9c9edfc35`。以前の実装 `5f5b078e146ec8398726bed4f499db98dbcf74a9` の D3D11 ブリッジ、`079e23c900146864cc0dc1d3995e39cb1e6f4c4c` の終了観測、`7db5d129bbbb5e1733f7b6ee21667e225e696624` の二トラック HLS 対照を利用した。標準起動は従来の画質設定・Media Foundation を使う。

## 描画経路と DLL

mpv に渡す初期化時の ID3D11Device と、各描画で渡す BGRA8 の ID3D11Texture2D の生成デバイスは同じ。専用の描画ワーカーが描き、書き込み側 keyed mutex の解放が成功したフレームだけを公開する。別デバイスの MyGo コンポジターは既存の NT ハンドル経路と同じ排他で読み取る。3枚のリングで表示中と最新の未表示フレームを保護する。描画先の更新と MyGo の初回画像を含む Present の受理を別々に数える。`hwdec=d3d11va` を要求し、実際のデコーダーを `hwdec-current` で報告する。`no` はソフトウェア復号。音声出力は WASAPI、アプリの映像時刻は mpv の time-pos。 [0.42.0 の D3D11 ヘッダー](https://github.com/mpv-player/mpv/blob/v0.42.0/include/mpv/render_d3d11.h) · [mpv の実装](https://github.com/mpv-player/mpv/blob/v0.42.0/video/out/d3d11/libmpv_d3d11.c)

使用するのは mpv 公式の `libmpv-v0.42.0-x86_64-w64-mingw32-lgpl.zip`、client API 2.6。公式リリースは結合バイナリを LGPLv3 として説明し、ZIP に LICENSE.LGPL が入る。DLL は利用者または使い捨て CI が別途準備する。アプリは DLL の SHA-256 を照合して明示パスからロードする。配布物は作成しない。 [公式リリースとライセンス](https://github.com/mpv-player/mpv/releases/tag/v0.42.0)

| 入手物 | SHA-256 |
|---|---|
| 公式 x64 LGPL ZIP | `8e5f77430efc53ef175804ba6618527e3af0448a0dcabf04d3cc72659d1a6fce` |
| 展開した libmpv-2.dll | `94fb87247732c59915cd59808bc582e843a71c22214b7b6c1e5563aa8149cef4` |

## 合成対照と Windows CI

各ケースで FFmpeg の testsrc2 と正弦波から、12秒、160×90・15 fps、AAC、各6個の fMP4 フラグメントを生成する。正常対照は連番、不連続対照は第4区間に EXT-X-DISCONTINUITY を置き、最初の3区間と同じ時刻・内容を別の通番で繰り返す。どちらも各トラックの宣言は12秒。配信は固定のループバックサーバー内で完結する。

Linux FFprobe 7.1.5 で測ったパケット末尾は次の通り。各ストリームの PTS＋持続時間の最大値を使い、250 ms を超える DTS 逆行を数えた。

| ケース | 映像末尾 | 音声末尾 | 逆行（映像 / 音声） |
|---|---:|---:|---:|
| balanced | 12.133 秒 | 12.011 秒 | 0 / 0 |
| timestamp-reset | 6.133 秒 | 6.016 秒 | 1 / 1 |

Windows CI はタグ付き・通常版を両方ビルドし、不正な引数を診断 EXE が終了2で拒否することを確認する。同じ2本を等速で公式 DLL の null 音声・映像出力に通して EOF、再生位置、進行する音声 PTS と同じサンプルで取得できた再生位置を記録する。さらに別試験で、実際の D3D11 デバイスの専有テクスチャに libmpv で赤と青を描き、画素を照合する。CI の D3D11 試験は実際に選んだ WARP の有無を表示する。ヘッドレスの MyGo UI 試験は製品と同じ描画関数に合成動画・コメントを渡し、時刻に応じた出現・消滅を検査する。この3項目の後、同じ使い捨て Windows ランナーで下記の診断 EXE を起動し、アプリ内の通常の映像・弾幕と WASAPI を組み合わせた結果を別途判定する。mpv と同じ GetDefaultAudioEndpoint(eRender, eMultimedia) を読み取り、出力があれば正常→不連続の順で全条件を検査する。E_NOTFOUND の環境では別試験として不連続の映像・終了・解放だけを確認し、WASAPI 未観測でアプリが終了1を返すことを必須とする。その他の照会エラーは不明。端末名や識別子は取得しない。

## Windows の合成プレイヤーから確認する

Windows x64、Go は go.mod の版、PATH 上に libx264 対応 ffmpeg を用意する。x64 LGPL DLL を専用のディレクトリに展開し、コンソールから以下を実行する。PowerShell の最初のコマンドは展開先に合わせる。

```powershell
$env:MYGO_LIBMPV_DLL = (Resolve-Path '.\mpv-lgpl\libmpv-2.dll').Path
Get-FileHash $env:MYGO_LIBMPV_DLL -Algorithm SHA256
go build -mod=readonly -tags mygo_experiment_mpv -o "$env:TEMP\MyGo-mpv042-fixture.exe" .
& "$env:TEMP\MyGo-mpv042-fixture.exe" --libmpv-fixture balanced
if ($LASTEXITCODE -eq 0) {
    & "$env:TEMP\MyGo-mpv042-fixture.exe" --libmpv-fixture timestamp-reset
}
```

入口は指定された2ケースから素材を生成して、既存の `drawNativeVideo`・初回画像ゲート・弾幕を使う。プロフィールや本番の HLS 中継を開く前に分岐する。合成画面を表示したままにする。各試験は設定・セッションを要求せず、端末には JSON の要約を1件出す。素材生成は最大30秒、GUIの観測は28秒、通常終了時のワーカー解放確認は3秒。自動試験の外側にもプロセス期限を設ける。

| 観測 | 合格条件 |
|---|---|
| 映像 | ソース寸法と転送先寸法がともに160×90、赤と青の2色を転送先から確認、GPU書き込み複数回、MyGo の初回 Present ゲート通過、CPU ラスター要求0、弾幕を含むシーン構築2回以上 |
| 音声 | current-ao が wasapi、audio-pts が開始1.5秒以内から3秒以上進み、最終位置との差が1秒以内 |
| 終了 | エラー・手動閉鎖の前に eof-reached またはデータ付き END_FILE/EOF を観測。12秒宣言が既知で、位置が正常11.5–12.75秒、不連続5.5–6.75秒。イベント未受信時は件数0のまま。ワーカー解放を確認 |
| 不合格・不明 | 一項目でも欠けたら終了1。ウィンドウ閉鎖、初期化失敗、バックエンドエラー、期限切れは要約の別の値に残る |

画素確認は合成の既知位置1ピクセルを各色最大2回だけ製作者側テクスチャから読み、真偽だけを残す。弾幕計数はシーン構築回数。これらの値から物理画面の提示、可聴音、A/V 同期精度、実再生の引っかかりや性能は判定できない。

以前の実配信では 1439.200 秒の長さに対し、エンジンが開いた状態で 636.079 秒に eof-reached が立ち、END_FILE の理由は観測できなかった。入力の時刻は不明。この事例は配信・時刻の独立した採用条件として未解決。今回の合成不連続は対照用の既知の入力であり、同じ原因である根拠は得られない。
