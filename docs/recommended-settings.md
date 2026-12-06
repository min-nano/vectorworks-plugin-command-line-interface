# Vectorworks の推奨設定

CLI は、人が画面を見ていない状態で Vectorworks を操作する前提で使用します。Vectorworks がダイアログを表示すると、
人が応答するまで処理が停止し、遠隔の作業ではその応答のために画面の操作（とその承認）が必要になります。本ページは、
**Vectorworks の設定で表示を抑止できるダイアログと、その設定**（推奨設定）を記述し、設定では抑止できないダイアログと
その扱いを併記します。CLI は推奨設定を適用した状態で使用します。

- **設定は利用者が Vectorworks の画面で行います。プラグインと CLI は設定を変更せず、設定のファイルも書き換えません**
  （[設計「本番環境で常駐させる前提」](design.md#本番環境で常駐させる前提安全性)。「開発元不明のプラグイン」の表示の間隔を
  日時の書き換えで抑止しないことも同じ理由。[構成「拡張機能の非登録」](plugin/architecture.md#拡張機能の非登録)）。
- 推奨設定は、CLI を使用する計算機の利用者の設定（mac・Windows とも利用者ごと）に適用します。利用者の GUI での作業にも
  作用するので、各項目に作用を記述します。
- 項目の名前は Vectorworks の公式のヘルプ（英語）の名称を併記します。日本語の画面での名前と、設定の効き方の一部は、
  SDK リファレンスの [#365](https://github.com/min-nano/vectorworks-developer-sdk-reference/issues/365) で実機の確認を
  待機しています（下記「確認の状況」）。
- 対象は Vectorworks 2026 です。2025（`vw2025`）にも同名の項目があると想定していますが、確認していません。

## 環境設定を開く手順

mac・Windows とも、メニューの「ツール」→「オプション」→「環境設定」（Tools > Options > Vectorworks Preferences）で開きます。
設定は次回の起動以降も維持されます（公式のヘルプによる。実機の確認は SDK リファレンスの #365）。

## 推奨設定

| ダイアログ | 推奨設定 | 利用者の作業への作用 | 確認の状況 |
| --- | --- | --- | --- |
| フォントの置き換え（Font Mapping） | 使用する図面とテンプレートを**一度 GUI で開き、ダイアログを OK で閉じて対応を記憶させ、図面を閉じる**（不足するフォントをインストールしてもよい） | なし（記憶した対応は「画面」の「フォントの対応を編集」で変更できる） | SDK リファレンスの #365 で確認を待機 |
| 自動保存の確認 | 「自動保存」の「保存の前に確認」（Confirm before save）を**無効**にし、**「元のファイルに上書き」（Overwrite original file）も無効**にする（バックアップのコピーのみを保存する）。「バックアップの保存先」（Autosave a backup copy to）は**書き込める固定のフォルダ**にする | 自動保存の度に確認されず、バックアップのコピーが指定したフォルダに保存される。元のファイルは自動保存では書き換わらない | SDK リファレンスの #365 で確認を待機 |
| バックアップのフォルダを作成できない警告 | `save` の保存先とする**全ての**フォルダに、**`VW Backup` フォルダ**（同名のファイルではなく）を前もって作成しておく | 環境設定によっては、保存の度に図面と同じ大きさのコピーが `VW Backup` に作成される（[ツール「`save`」](plugin/tools.md#図面を操作するツールdocumentssaveclose)） | 作成してあれば表示されないことは確認済み（[Findings「Documents」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#新しいパスへの保存で親のフォルダに書き込めないとき304)）。設定で抑止できるか（どの設定が `VW Backup` を作成させるか）は SDK リファレンスの #365 で確認を待機 |
| 軽微な警告 | 「セッション」の「軽微な警告をステータスバーに表示」（Display minor alerts on status bar）を**有効**にする | 軽微な警告がダイアログではなくステータスバーに表示される | 対象となる警告の範囲は SDK リファレンスの #365 で確認を待機 |
| アップデートの確認 | 「セッション」の「アップデートの確認」（Check for Updates）を、確認しない設定にする | 更新は利用者が手動で確認する | SDK リファレンスの #365 で確認を待機 |

各項目の補足です。

- **フォントの置き換え**は、図面が使用するフォントが計算機に無い場合に、図面を開く途中で表示されます。設定で表示を止める
  項目は無く、対応を記憶させることで以後の表示を防ぎます（[公式のヘルプ「Mapping missing fonts」](https://app-help.vectorworks.net/2026/eng/VW2026_Guide/Start/Mapping_missing_fonts.htm)の記述による。実機の確認は SDK リファレンスの #365）。**記憶は環境設定に保存されるので、環境設定を初期化すると再び表示されます**（同じく公式のヘルプによる）。
  このダイアログの最中に CLI のツールが図面を閉じ、Vectorworks が異常終了した事例があります
  （[#183](https://github.com/min-nano/vectorworks-plugin-command-line-interface/issues/183)）。新しいテンプレート・図面を CLI で
  使用する前に、GUI で一度開き、対応を記憶させてから閉じます（開いたままにすると `quit` が図面の残存を理由に終了しない）。
- **自動保存の確認**は、自動保存の間隔に達する度に表示されるダイアログで、CLI の操作とは無関係に表示されうるため無効にします。
  自動保存そのものは無効にしません（利用者の GUI での作業の保護を維持するため）。但し、確認を無効にした状態で「元のファイルに
  上書き」が有効だと、呼び出し元が `close` で破棄するつもりで書き込んだ変更が、自動保存によって利用者の元のファイルへ確認なしに
  保存されうる（`save` が上書き保存をせず、`close` が変更を破棄する設計と矛盾する）ので、元のファイルへの上書きも無効にします。
  バックアップの保存先を図面の隣（`VW Backup`）のままにすると、CLI が開いた図面が書き込めないフォルダにある場合に、自動保存が
  バックアップのフォルダを作成できない警告を表示しうるので、固定のフォルダにします。CLI が作成した無題の図面を自動保存がどう扱うか
  （ダイアログを表示するか）は、SDK リファレンスの #365 で確認を待機しています。
- **バックアップのフォルダを作成できない警告**は、`save` の保存先のフォルダに `VW Backup` を作成できない場合に、保存の度に
  表示されます（保存は成功する。[ツール「`save`」](plugin/tools.md#図面を操作するツールdocumentssaveclose)）。保存先のフォルダに
  `VW Backup` フォルダが既に存在すれば表示されません（同名のファイルが存在する場合は表示される）。`save` は毎回新しい
  `to` を必要とするので、保存先のフォルダを新たに作成する呼び出し元は、その度に `VW Backup` も作成します。`save` の際に `VW Backup` を作成させる設定が自動保存の設定
  （「バックアップの保存先」）か否かは、SDK リファレンスで推定に留まっています
  （[Findings「Documents」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#新しいパスへの保存で親のフォルダに書き込めないとき304)）。
- **アップデートの確認**は、更新のサーバーに接続できない場合にダイアログを表示します
  （[公式のヘルプ「Setting Vectorworks preferences」](https://app-help.vectorworks.net/2026/eng/VW2026_Guide/Preferences/Setting_Vectorworks_preferences.htm)）。
- 環境設定の「セッション」の「保存された設定をリセット」（Reset Saved Settings）は、ダイアログの位置や「今後表示しない」の
  選択を既定に戻します。推奨設定を適用した後は使用しません。

## 設定では抑止できないダイアログ

| ダイアログ | 表示される場面 | 扱い |
| --- | --- | --- |
| 開発元不明のプラグイン | 起動の途中。無効のプラグインがあれば毎回、全て有効でも約 24 時間おき | 抑止できない（[Findings「Plug-in Modules」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Plug-in%20Modules.md)）。ダイアログの最中もツールは図面を操作できる。ボタンは現在は人が押し、#133 の後は呼び出し元が選択する（[構成「拡張機能の非登録」](plugin/architecture.md#拡張機能の非登録)・[検証方法](plugin/verification.md#開発元不明のプラグインのダイアログ)） |
| 閉じる・終了の確認（未保存の図面） | GUI で閉じる・終了する場合 | CLI の `close` は確認を表示せずに閉じ、`quit` は図面が開いていれば終了しない（[ツール](plugin/tools.md#図面を操作するツールdocumentssaveclose)）。設定は不要 |
| 上書き保存の警告・「すでに開かれています」 | 図面自身のパス・開いている図面のパスへの保存 | `save` は上書き保存を提供せず、開いている図面のパスを拒否する（[保存先の検証](plugin/save-target.md)） |
| 読み取り専用・使用中の確認 | ロックされた・他で使用中のファイルを GUI・`open -a` で開く場合 | CLI のツールの外で表示される。人が応答する |
| 他のプラグインの機能が表示するダイアログ | 他のプラグインのツールを呼び出した場合 | 提供者がダイアログを表示しない取り決め（[他のプラグインのツール](plugin/interop.md)） |

これらと、推奨設定を適用しても表示されたダイアログは、呼び出し元がダイアログを読み取って押すコマンド
（[#133](https://github.com/min-nano/vectorworks-plugin-command-line-interface/issues/133)）で扱う予定です。
Vectorworks 自身のモーダルのダイアログの最中に書き込み・`app` のツールを受け付ける問題は
[#183](https://github.com/min-nano/vectorworks-plugin-command-line-interface/issues/183) で扱います。

## 確認の状況

推奨設定の効き方（表示が抑止されること・日本語の画面での項目の名前）は、SDK リファレンスの
[#365](https://github.com/min-nano/vectorworks-developer-sdk-reference/issues/365) で mac と Windows の実機の確認を
待機しています。確認が `Findings/` に反映された後、本ページの「確認の状況」の列をその節へのリンクに置き換えます
（[#186](https://github.com/min-nano/vectorworks-plugin-command-line-interface/issues/186)）。
