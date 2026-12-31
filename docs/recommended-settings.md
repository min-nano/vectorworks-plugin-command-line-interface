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
- 項目の名前は日本語の画面のものです（公式のヘルプ（英語）の名称を併記）。各項目の効き方は、SDK リファレンスの
  [Findings「Preferences」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Preferences.md)（mac と Windows の Vectorworks 2026・日本語で確認。片方の OS でのみ確認した項目は Findings に記載）に依拠します。
- 対象は Vectorworks 2026 と 2025（`vw2025`）です。2025 も項目の名前と効き方が 2026 と同じでした（mac と Windows。2025 には「ワークシート」の
  区画が無い。[Findings「Preferences」「VW 2025」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Preferences.md#vw-2025)）。

## 環境設定を開く手順

mac は「Vectorworks」メニュー →「環境設定...」、Windows は「ツール」→「オプション」→「環境設定...」で開きます。区画と
項目の名前は両方で同じで、公式のヘルプの「セッション」（Session）に当たる項目は「その他」にあります
（[Findings「Preferences」「環境設定の開き方と項目の名前」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Preferences.md#環境設定の開き方と項目の名前日本語)）。

## 推奨設定

| ダイアログ | 推奨設定 | 利用者の作業への作用 |
| --- | --- | --- |
| フォントの置き換え（Font Mapping） | 使用する図面とテンプレートを**一度 GUI で開き、ダイアログを OK で閉じて対応を記憶させ、図面を閉じる**（不足するフォントをインストールしてもよい） | なし（記憶した対応は「画面」の「フォントの置き換え...」で変更できる） |
| 自動保存の確認・バックアップのフォルダを作成できない警告 | 「自動保存」の「確認ダイアログボックスを表示」（Confirm before save）を**切**にし、「コピーを保存:」を選び、「任意の場所に設定:」で**書き込める固定のフォルダ**を指定する（`VW Backup` の警告が表示されないことは mac と Windows で確認） | 自動保存は元のファイルを書き換えず、コピーを指定したフォルダに保存する |
| 自動保存（無題の図面） | 呼び出し元が、無題の図面を**自動保存の間隔より前に `save` するか `close` する**。それを守れない無人の計算機では「自動保存設定 [N] 分毎」を**切**にし、`save` の保存先とする全てのフォルダに `VW Backup` フォルダを前もって作成する | 自動保存を切にした場合は、利用者が手動で保存する |
| 軽微な警告 | 「その他」の「重要でない警告をステータスバーで代替」（Display minor alerts on status bar）を**入**にする | 軽微な警告がダイアログではなくステータスバーに表示される |
| アップデートの確認 | 「その他」の「アップデータを確認」（Check for Updates）を**「しない」**にする（選択時に 1 度だけ通知が表示される） | 更新は利用者が「ヘルプ」メニューから手動で確認する |
| ファイルの関連付け（Windows で 2025 と 2026 を併用する場合） | 2025 を起動したときに表示される「Vectorworks ファイルの関連付け」で、**一度 GUI で「いいえ、そのままにしておきます」と「このアラートを再表示せずに、常に選択した動作を実行する」を選ぶ** | `.vwx` の関連付けは変わらない（2026 のまま） |

各項目の補足です（根拠は特記の無い限り [Findings「Preferences」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Preferences.md)）。

- **フォントの置き換え**は、図面が使用するフォントが計算機に無い場合に、図面を開く途中で表示されるモーダルのダイアログです。
  表示を止める設定は無く、対応を記憶させることで以後の表示を防ぎます。記憶は環境設定に保存されるので、環境設定を初期化すると
  再び表示されます（公式のヘルプ「[Mapping missing fonts](https://app-help.vectorworks.net/2026/eng/VW2026_Guide/Start/Mapping_missing_fonts.htm)」による。実機では確認していない）。その図面を開いたまま「フォントの置き換え...」で対応を削除しても表示されます（mac は環境設定を閉じた時点、Windows は環境設定を開いたまま直ちに）。このダイアログの最中に CLI の
  ツールが図面を閉じ、Vectorworks が異常終了した事例があります
  （[#183](https://github.com/min-nano/vectorworks-plugin-command-line-interface/issues/183)）。新しいテンプレート・図面を CLI で
  使用する前に、GUI で一度開き、対応を記憶させてから閉じます（開いたままにすると `quit` が図面の残存を理由に終了しない）。
- **自動保存**は、「元のファイルを上書き」のまま確認を切にすると、呼び出し元が `close` で破棄するつもりで書き込んだ変更が、
  利用者の元のファイルへ確認なしに保存されうる（`save` が上書き保存をせず、`close` が変更を破棄する設計と矛盾する）ので、
  「コピーを保存:」にします。保存先を「フォルダを元のファイルと同じ場所に設定」のままにすると、`save` の保存先に `VW Backup` を
  作成できない場合に OK のみの警告が保存の度に表示されます（[ツール「`save`」](plugin/tools.md#図面を操作するツールdocumentssaveclose)）。
  「任意の場所に設定:」ではこの警告は表示されません（mac と Windows で確認。
  [Findings「Preferences」「自動保存」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Preferences.md#自動保存確認を切りコピーを固定のフォルダへ無題の図面は確認を切っても毎回モーダルが出る)）。
- **無題の図面**（テンプレート（`.sta`）から開いた図面など、一度も保存していない図面。`documents` の `untitled` が真）は、
  確認を切にしても自動保存の間隔ごとにモーダルのダイアログが表示されます。利用者の GUI での作業のために自動保存を維持する場合、
  呼び出し元は無題の図面を自動保存の間隔より前に `save` で保存するか `close` します。それを守れない無人の計算機では自動保存を
  切にします。自動保存を切にした計算機で `VW Backup` の警告を避けるには、`save` の保存先とする全てのフォルダに `VW Backup`
  フォルダ（同名のファイルではなく）を前もって作成します
  （[Findings「Documents」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#新しいパスへの保存で親のフォルダに書き込めないとき304)）。
- **軽微な警告**の設定がステータスバーへ移すのは、Vectorworks が軽微と指定した警告のみです。それ以外の警告は設定によらず
  モーダルのダイアログで表示されます。
- **アップデートの確認**は、更新のサーバーに接続できない場合にダイアログを表示するとされます（公式のヘルプ）が、「しない」の
  効果は観測できていません（[Findings「Preferences」「その他の項目」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Preferences.md#その他の項目)）。害は無いので推奨設定とします。
- **ファイルの関連付け**のダイアログは、2026 に関連付けられた計算機で 2025 を起動すると表示されるモーダルのダイアログです（Windows）。
  選択はレジストリ（`HKCU\Software\Nemetschek\Vectorworks 30` の `File Associations Ask`）に記憶されるとみられ、2026 の起動では
  表示されませんでした（[Findings「Preferences」「その他の項目」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Preferences.md#その他の項目)）。
- 「その他」の**「取り消し不可の警告を表示」**（既定は入）は変更しません。不要情報消去・クラスとレイヤの削除・単位の変更のいずれでも、
  この設定による警告は表示されず、抑止の対象となるダイアログが見つかっていないためです（同じ節）。
- 環境設定の「保存された設定をリセット」（Reset Saved Settings）は、ダイアログの位置や「今後表示しない」の選択を既定に戻します。
  推奨設定を適用した後は使用しません。

## Windows で Tailscale を使用する場合

Windows の実機（Windows 11 ARM64 の仮想マシン）で、Tailscale（1.106.5 と 1.106.6）の動作中に Vectorworks を起動すると、図面を
開かなくても Vectorworks のメモリの使用量が毎秒約 60 MB ずつ増加し、数分で計算機のメモリを使い切って応答しなくなりました。
2025 と 2026 の両方で発生し、2025 では `cli` を取り除いても同じでした。Tailscale のサービスを停止した状態では増加しません。

- **Tailscale のサービスを停止した状態で Vectorworks を起動します。** 起動の完了（`vw2026 call ping` の応答）から 1 分程度の後に
  サービスを再開しても、増加しません（2025 と 2026 で確認）。停止と再開は、管理者の PowerShell の `Stop-Service Tailscale` と
  `Start-Service Tailscale` です。停止している間は、Tailscale を経由する接続は切断されます。
- 切断（`tailscale down`）のみでは増加します。増加が始まった後にサービスを停止しても止まらないので、Vectorworks を終了して
  起動し直します。
- 原因は特定していません。増加の間、Vectorworks 本体のスレッドの 1 つが Windows の管理情報（WMI）の結果を処理し続けています。
  Tailscale のアダプターが MAC アドレスを持たないこととの関係が疑われます。

## 設定では抑止できないダイアログ

| ダイアログ | 表示される場面 | 扱い |
| --- | --- | --- |
| 開発元不明のプラグイン | 起動の途中。無効のプラグインがあれば毎回、全て有効でも約 24 時間おき | 抑止できない（[Findings「Plug-in Modules」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Plug-in%20Modules.md)）。ダイアログの最中はツールが `busy` で拒否される（Vectorworks 自身のモーダルのダイアログ）。ボタンは呼び出し元が `vw2026 dialog press` で選択する（「続ける」は `default`。ウィンドウの閉じるボタンは終了にあたるので CLI は押さない。[構成「拡張機能の非登録」](plugin/architecture.md#拡張機能の非登録)・[検証方法](plugin/verification.md#開発元不明のプラグインのダイアログ)）。人の居ない起動の手順は[次節](#起動の手順開発元不明のプラグイン) |
| 閉じる・終了の確認（未保存の図面） | GUI で閉じる・終了する場合 | CLI の `close` は確認を表示せずに閉じ、`quit` は図面が開いていれば終了しない（[ツール](plugin/tools.md#図面を操作するツールdocumentssaveclose)）。設定は不要 |
| 上書き保存の警告・「すでに開かれています」 | 図面自身のパス・開いている図面のパスへの保存 | `save` は上書き保存を提供せず、開いている図面のパスを拒否する（[保存先の検証](plugin/save-target.md)） |
| 読み取り専用・使用中の確認 | ロックされた・他で使用中のファイルを GUI・`open -a` で開く場合 | CLI のツールの外で表示される。人が応答する |
| 他のプラグインの機能が表示するダイアログ | 他のプラグインのツールを呼び出した場合 | 提供者がダイアログを表示しない取り決め（[他のプラグインのツール](plugin/interop.md)） |

これらと、推奨設定を適用しても表示されたダイアログは、呼び出し元が `vw2026 dialog list` で読み取り、`vw2026 dialog press`
で押します（使用方法は `vw2026 help dialog`。根拠は [Findings「Dialogs from Other Processes」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Dialogs%20from%20Other%20Processes.md)）。
mac では CLI を起動するアプリ（端末・Claude のアプリなど）にアクセシビリティの許可が必要です。Windows では、Vectorworks を
管理者として実行している場合、CLI も管理者として実行しないと押せません。
Vectorworks 自身のモーダルのダイアログの最中に書き込み・`app` のツールを受け付ける問題は
[#183](https://github.com/min-nano/vectorworks-plugin-command-line-interface/issues/183) で扱います。

## 起動の手順（開発元不明のプラグイン）

「開発元不明のプラグイン」のダイアログは設定で抑止できず、応答するまで Vectorworks は起動を完了しません。人が画面を
見ていない状態で起動する呼び出し元（スクリプト・AI エージェント）がダイアログを越える手順（コマンド・待機・終了コードの扱い）は
`vw2026 help launch` の「Starting without a person」に記述しています。手順は、`ping` の `started`（[ツール「ping」](plugin/tools.md#ping)）が
真になるまで待機し、その間にダイアログを読み取って「続ける」を押し、最後に使用するプラグインが読み込まれたことを確かめるものです。
本節はその方針と根拠を記述します（CLI はプリミティブに保ち、待機と判断を組み込まない。
[設計「CLI のプリミティブ性の維持」](design.md#cli-のプリミティブ性の維持)）。

- **「開発元不明のプラグイン」のダイアログの識別**: 題が「開発元不明のプラグイン」で、既定のボタンが「続ける」、「終了」と押せない状態の
  「有効化」を持つダイアログ（mac と Windows の 2026 で確認。Windows のボタンの ID は 1・2・7。[Findings「Dialogs from Other Processes」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Dialogs%20from%20Other%20Processes.md)）。
- **ダイアログを閉じると、有効化の記録が書き直されます。** 全てのプラグインが有効の場合の「続ける」は記録を保持しますが、無効の
  プラグインが残る場合の「続ける」（と「終了」）は記録を空に書き直したことが実測されています（[構成「拡張機能の非登録」](plugin/architecture.md#拡張機能の非登録)・
  [Findings「Plug-in Modules」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Plug-in%20Modules.md#開発元不明のプラグインのダイアログ有効化はフルパスで覚え出るのは無効があるときと約-24-時間おきwindowsmacos)）。
  この場合、次回の起動で `cli` と他のプラグインが無効になりえます。一覧の行（プラグインの名前と有効・無効）は `dialog list` で読み取れず、
  「有効化」は行を選択するまで押せないので、ダイアログからは全てが有効かを判別できません。
- **人の承認なしに「続ける」を押してよいのは、プラグインのフォルダの全てのプラグインが有効と分かっている場合のみです**（使用するものに
  限らない。手順が確認するのは呼び出すプラグインのみ）。ダイアログが表示されなかった起動（無効のプラグインがあれば毎回表示される）か、
  人がダイアログで全てが有効であることを確認した時点から、プラグインを追加しておらず、新しいフォルダにも配置していない場合がこれに
  あたり、ダイアログは約 24 時間おきの表示です（`vw2026 install` の更新は同一のフォルダに配置するので記録が保持される）。
  それ以外の場合は、人がダイアログで有効にして再起動します。
- **`cli` 自身が無効の場合は、ブリッジが起動しません**（ブリッジが起動しないままダイアログが表示される）。この場合も人が `cli` を
  有効にして再起動します。
- **ウィンドウの閉じるボタンでは閉じません**（Vectorworks の終了にあたる）。`dialog press` も閉じるボタンを押しません。
- mac では `vw2026` を起動するアプリ（端末・Claude のアプリなど）にアクセシビリティの許可が 1 度だけ必要です（無ければ `dialog` は
  失敗する。`vw2026 help dialog`）。
