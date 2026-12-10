# D3D11VA の終盤シーク診断

180 秒の 720p60 合成素材を、インストール済み FFmpeg と既存の MyGo プレイヤーで比較します。試験は 2 秒付近から一時停止し、176.750 秒へシークします。先頭の 170 秒を視聴する手順は比較対象の現象を再現する必要がある場合に使います。

~~~powershell
python .\fixture.py $media --ffmpeg $ffmpeg --avsync-long --tone-amplitude 0.36
& .\Run-MyGoSplitComparison.ps1 -FFmpeg $ffmpeg -FixtureDir $media -Adapter 0 -Plan SeekBoundary -Transport Split -OffsetOnly
& .\Run-MyGoSplitComparison.ps1 -FFmpeg $ffmpeg -FixtureDir $media -Adapter 0 -Plan SeekBoundary -Transport Split -OffsetOnly -TrimBeforeReadback
~~~

従来の経路は先頭から復号し、D3D11 面を CPU へ読み戻してから対象時刻まで捨てます。選択式の経路は D3D11 面のままで同じタイムスタンプ条件を適用し、残った最初の面を確認してから読み戻します。復号開始位置、PCM、CFR、時刻の引き直しは共通です。旧子プロセス回収、確定位置、再開後の PCM、両世代の実ハードウェア証明を確認します。ログには PCM の内容や画素を含めず、診断値だけを記録します。

独立な診断として、合成プレイリスト中の直前候補と一断片分の先行読みを残し、同じ init・セグメントを使う短いプレイリストと比較できます。

~~~powershell
python .\compare_seek_prefix.py "$media\long-offset\high\index.m3u8" --ffmpeg $ffmpeg --ffprobe $ffprobe
~~~

この試験では、元プレイリストの共通時刻を保持し、最初のパケットのキーフレーム印、出力映像の PTS とピクセル、PCM 全バイトのハッシュを照合します。最初に出力を受け取る時間を別に記録します。早いシークで先行断片を十分に取れない場合は先頭から処理します。キーフレーム印だけでは実配信の独立性を証明できません。断片間の時刻不連続がある場合や、出力の同一性を確認できない場合は、既存の先頭走査を維持します。短縮プレイリストは本試験の対照で、プレイヤーには統合していません。
