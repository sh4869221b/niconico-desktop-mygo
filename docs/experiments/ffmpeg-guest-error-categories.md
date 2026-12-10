# 公開動画の FFmpeg エラー分類

Draft #204 の設定やデコーダー選択はそのまま使えます。診断を入れた Windows x64 ZIP の `Run-MyGoGuestComparison.ps1` を実行すると、失敗時に `stage=guest-decoder-diagnostic` と固定の段階・カテゴリだけを表示します。

- 段階 `probe-start`、`probe-response`、`probe-validation` は FFprobe の起動・応答・形式条件です。`avi-header`・`video-avi`・`split-pcm` は映像 AVI や分離音声の入力と出力です。
- `segment-extension-mismatch` は、HLS デマルチプレクサーが断片の拡張子と検出したコンテナ形式の照合を拒否したことを示します。`hls-fragment-open` や `container-data` は後続のエラーにも付きます。`hardware-proof-missing` は初回ハードウェア面が確認できなかった結果で、単独では根因を示しません。
- 同様に `stream-selection`、`timestamp`、`filters`、`http-access`、`http-transport` などは固定パターンに基づく診断です。`unclassified` は一致する語句がないか、プロセスが有効な標準エラーを返さなかった場合です。URL・パス・認証値・生出力は転記しません。

同じゲスト配信の明確な対照が必要な場合は、動画を保存せず 0.4 秒のデコードだけを実行できます。GUI は起動しません。

~~~powershell
$env:MYGO_GUEST_PREFLIGHT_ID = $id
$env:MYGO_GUEST_PREFLIGHT_FFMPEG = $ffmpeg
try {
    & .\mygo-guest-fixture.test.exe '-test.run=^TestGuestPublicPreflight$' '-test.v' '-test.timeout=45s'
} finally {
    Remove-Item Env:MYGO_GUEST_PREFLIGHT_ID, Env:MYGO_GUEST_PREFLIGHT_FFMPEG
}
~~~

Cloud の公開動画 `sm1097445`、エコノミー、照合値 `781a16c9eef7ff4a` では、`1b48158a23` の Linux ビルドが `segment-extension-mismatch.hls-fragment-open.container-data` で停止し、同じ条件の Debian 7.1.5 は CPU デコードを完了しました。版番号だけで全ての配布物を同一とみなさず、Windows 上のインストール済みの実行ファイルでもこの対照を実行してください。

同じ圧縮バイトの拡張子だけを比較するローカル試験もできます。合成素材の追加コピーは一時ディレクトリ内だけに作ります。

~~~powershell
python .\fixture.py $media --ffmpeg $ffmpeg
python .\compare_hls_suffixes.py "$media\offset\high\index.m3u8" --ffmpeg $ffmpeg
~~~

Cloud の `1b48158a23` では `.m4s` が成功、`.cmfv` が拡張子不一致、Debian 7.1.5 では両方成功しました。この枝は診断を追加するだけで、拡張子、FFmpeg の許可リスト、実配信・通常版の動作は変更しません。
