# Windows配布版のアドレスを調べる

GitHub Releasesに配布ZIPと同じタグの `NiconicoDesktopMyGo-debug-win-x64.zip` および `DEBUG-SHA256SUMS.txt` がある場合は、そのデバッグ成果物を使います。ファイルはタグのリリースに保管されます。通常のZIPやScoopからの起動にデバッグ成果物の取得は必要ありません。

1. 同じリリースの `DEBUG-SHA256SUMS.txt` とデバッグZIPのSHA-256を照合します。
2. 展開した `BUILD-MATCH.txt` で、調査対象の配布ZIPとEXE、デバッグEXEのSHA-256を確認します。3つとも一致する組を使います。コミットとバージョンもこのファイルに記録されています。
3. 障害記録にある障害時のアドレスから、同じ記録にある対象モジュールのロード時ベースを引いてRVAを求めます。そのRVAに、PEヘッダーの優先イメージベースを足した16進アドレスを、デバッグEXEを指定した `go tool addr2line` に渡します。優先イメージベースは `dumpbin /headers` の `image base` で確認できます。

```powershell
"<PEの優先イメージベース + RVA の16進アドレス>" | go tool addr2line .\NiconicoDesktopMyGo-debug.exe
```

Windowsのビルド時に、実行可能セクションとアドレス、Goの読み取り専用テーブル、アンワインド情報、アプリのリソースが対応していることを検証します。配布EXEのエントリポイントとアプリ関数を、デバッグEXEから関数・ソース行へ解決できた組だけを保存します。デバッグ成果物がなかった旧リリースは、当時の配布EXEを使って調査できます。
