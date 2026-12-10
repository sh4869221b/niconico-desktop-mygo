# FFmpeg HLS の CMAF 拡張子互換性

## 最小要件

HLS デマルチプレクサーのコンテナ形式と断片拡張子の照合に `.cmfv` と `.cmfa` を加えた修正が必要です。既定の拡張子チェックを有効にしたまま、同じ配布物の FFmpeg と ffprobe を使います。

- 開発側の修正は [f3c3a6ecfb](https://github.com/FFmpeg/FFmpeg/commit/f3c3a6ecfb230c56a8ff9d219d79d5981b2aa4f3) です。
- 7.1 系の修正は [a44dcc770e](https://github.com/FFmpeg/FFmpeg/commit/a44dcc770ebd9e00e5c3907dd2cb938f0551d7a9) で、[7.1.2 の祖先です](https://github.com/FFmpeg/FFmpeg/compare/a44dcc770ebd9e00e5c3907dd2cb938f0551d7a9...n7.1.2)。
- 記録された `n7.1.1-57-g1b48158a23` は、[7.1.1 から 57 コミット後](https://github.com/FFmpeg/FFmpeg/compare/n7.1.1...1b48158a23) です。初期の [許可リスト追加](https://ffmpeg.org/pipermail/ffmpeg-cvslog/2025-June/149040.html) は入っていますが、[形式との照合修正より 50 コミット前](https://github.com/FFmpeg/FFmpeg/compare/1b48158a23...a44dcc770ebd9e00e5c3907dd2cb938f0551d7a9) です。この比較はコミット由来の識別で、端末上の実行ファイルのハッシュ照合ではありません。

## 固定した Windows x64 ポータブル配布物

[FFmpeg が案内している BtbN の Windows ビルド](https://ffmpeg.org/download.html#build-windows) の [2026-07-31 リリース](https://github.com/FFmpeg-Builds/FFmpeg-Builds/releases/tag/autobuild-2026-07-31-14-10) を使います。

| 項目 | 値 |
|---|---|
| ZIP | `ffmpeg-n7.1.5-12-g1fdbca85aa-win64-gpl-shared-7.1.zip` |
| 配布 ZIP の SHA-256 | `3e61e96b44bce30f0fad9fc31955be7fe4d6690d6a5a2b65c62494e262f8369e` |
| 配布元の `checksums.sha256` 自体の SHA-256 | `8051fa7760c174bde7adedbf7b5e6a123d145846affc2a0e69c25b2c5cea7d54` |
| FFmpeg ソース | [1fdbca85aa](https://github.com/FFmpeg/FFmpeg/commit/1fdbca85aaea513c9cc6c14d347f76543346d3da) |
| 7.1 系の修正との関係 | [a44dcc770e を含む](https://github.com/FFmpeg/FFmpeg/compare/a44dcc770ebd9e00e5c3907dd2cb938f0551d7a9...1fdbca85aa) |

Windows CI は配布元のチェックサムと ZIP の両方を照合し、一時フォルダーへ展開します。配布 ZIP の同梱 DLL と通知類をそのまま使い、インストールや PATH 変更は行いません。配布元から展開した同じ `bin` の `ffmpeg.exe` と `ffprobe.exe` を指定します。

## 比較方法

ローカルの合成 fMP4 HLS をループバックだけで提供します。映像・音声入りの `.m4s` と `.cmfv`、音声のみの `.m4s` と `.cmfa` は、それぞれ断片のファイル名拡張子だけを変えた対です。FFprobe のストリームと FFmpeg のデコード済みフレームの SHA-256 を比較します。実配信・アカウント・GPU 復号・音声端末はこの比較の対象外です。

~~~powershell
python .\tools\ffmpeg_experiment\check_cmaf_compatibility.py --ffmpeg "$bin\ffmpeg.exe" --ffprobe "$bin\ffprobe.exe" --expect-version-prefix n7.1.5-12-g1fdbca85aa
~~~
