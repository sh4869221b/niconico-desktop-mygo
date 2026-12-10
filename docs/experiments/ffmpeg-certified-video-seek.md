# 分離 PCM での検証済み合成映像ウィンドウ

前提は試験ブランチが生成した 180 秒の fMP4 HLS です。試験 ZIP はコードと実行手順を含みます。PowerShell 7 とインストール済みの FFmpeg / FFprobe を使います。

~~~powershell
python .\fixture.py $media --ffmpeg $ffmpeg --avsync-long --certified-seek-source --tone-amplitude 0.36
python .\prepare_video_seek.py "$media\long-offset\high\index.m3u8" --ffmpeg $ffmpeg --ffprobe $ffprobe
& .\Run-MyGoSplitComparison.ps1 -FFmpeg $ffmpeg -FixtureDir $media -Adapter 0 -Plan SeekMid -Transport Split -OffsetOnly -CertifiedVideoSeek
& .\Run-MyGoSplitComparison.ps1 -FFmpeg $ffmpeg -FixtureDir $media -Adapter 0 -Plan SeekBoundary -Transport Split -OffsetOnly -CertifiedVideoSeek
~~~

11.250 秒と 176.750 秒が対象です。通常の 0 ms 音声素材を試す場合は `long/high` も事前検証し、`-OffsetOnly` を外します。0 秒は元のプレイリストで始動します。選択位置を含む断片の直前を始点とし、その後は同じ断片を最後まで順に使います。与える時刻原点は元の FFprobe の値です。PCM は同じ元プレイリストを従来どおり先頭から処理します。

事前検証は、独立 VOD の宣言・共通の fMP4 初期化部・実際の最初の AVC アクセスユニットが IDR であることを確認し、元と短縮後でトリム直後の元 PTS と最初の 8 枚のハッシュを比較します。試験起動時に同じ合成素材の SHA-256 を再照合し、ローカルで最大 16 MiB の圧縮素材だけをスナップショットします。事前検証時間はシークの計測と別です。実配信で宣言やキーフレーム印だけを根拠に使うアルゴリズムではありません。

D3D11VA は #203 の読み戻し前トリムを有効にし、シーク後の実 D3D11 面を引き続き要求します。ログの `certified-source-proof` は事前検証、`hardware-source-pts` は D3D11VA の実際の先頭、`video-seek-input` は実際に採用した経路です。証明不能、時刻不一致、または最初の映像を渡す前の取得失敗では元の先頭走査に戻ります。すでに提示を始めた経路の後発エラーは、別世代の画像を混ぜず従来どおりエラーを返します。

同じコマンドに `-FailCertifiedRange` を付けると、最初の候補断片を HTTP 416 で拒否します。旧候補の回収後、同じ PCM を維持したまま元の映像経路で再開します。証明ファイルのない素材を試す場合は `-ExpectFullPrefix` を指定します。
