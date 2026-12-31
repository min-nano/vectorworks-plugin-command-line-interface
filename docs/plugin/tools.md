# ツール

プラグインが提供するツールの仕様です。版と状態を返す `ping`、図面を**読み取るのみ**のツール（`layers`・`classes`・
`layer_objects`・`object_counts`）、図面を開いて前面にするツール（`open`・`activate`）、図面を保存して閉じるツール（`documents`・`save`・`close`）、シートレイヤを PDF に書き出す `export_pdf`、一般注記を読み書きする `general_notes`・`set_general_notes`、任意の Python を実行する
`run_script`、Vectorworks を終了させる `quit` があります。他のプラグインのツール（`<提供者>.<名前>`）は[他のプラグインのツール](interop.md)にあります。
更新はツールではなく CLI の `vw2026 install` で行います
（[インストール](install-and-update.md#インストールと更新vw2026-install)）。

**SDK 呼び出しは、SDK リファレンスで挙動が確認されているもののみを使用します**（無いものはリファレンスで
調査してから追加する。[SDK の調査](../sdk-research.md)）。

## 一覧

| ツール | 種類 | 引数 | 結果 |
| --- | --- | --- | --- |
| `@tools` | （予約。`vw2026 tools` が呼び出す） | なし | [通信規則「予約ツール」](../protocol.md#予約ツール) |
| `ping` | read | なし | 下記 |
| `layers` | read | `include_sheets`（既定 true） | `{"layers":[{"name","kind":"design"\|"sheet","referenced","scale","objects","current"}],"count"}`（[読み取りツール](#読み取りツールlayersclasseslayer_objectsobject_counts)） |
| `classes` | read | なし | `{"classes":[名前…],"count"}`（同上） |
| `layer_objects` | read | `layer`（必須）・`limit`（既定 50）・`offset`（既定 0）・`type`（種別の番号。省略＝全ての種別） | `{"layer","unit":"mm","objects":[{"index","type","type_name","pio_name","name","class","bounds":{"left","right","top","bottom"}}],"returned","total"}`（同上） |
| `object_counts` | read | `layer`（省略＝図面全体） | `{"layer"?,"types":[{"type","type_name","count"}],"total"}`（種別番号の昇順。同上） |
| `general_notes` | read | なし | `{"general_notes":[…],"count"}`（[一般注記](#一般注記general_notesset_general_notes)） |
| `documents` | read | なし | [図面を操作するツール](#図面を操作するツールdocumentssaveclose) |
| `open` | app | `path`（省略＝空の無題の図面） | `{"name","path","untitled","ref","active"}`（[図面を開く・前面にするツール](#図面を開く前面にするツールopenactivate)） |
| `activate` | app | `document`（必須）・`ref` | `{"document"}`（同上） |
| `save` | app | `document`（必須）・`ref`・`to`（必須） | [図面を操作するツール](#図面を操作するツールdocumentssaveclose) |
| `close` | app | `document`（必須）・`ref` | 同上 |
| `export_pdf` | app | `document`（必須）・`ref`・`sheets`（必須。シートレイヤの名前の配列）・`to`（必須） | `{"document","path","pages"}`（[export_pdf](#export_pdf)） |
| `run_script` | write | `document`（必須）・`ref`・`source`（必須） | `{"document","stdout","stderr"}`（[スクリプトの実行](#スクリプトの実行run_script)） |
| `set_general_notes` | write | `document`（必須）・`ref`・`uuid` か `layer`（いずれか一方が必須）・変更する項目 | 変更後の一般注記（[一般注記](#一般注記general_notesset_general_notes)） |
| `quit` | app | なし | `{"quitting":true}`。図面が開いていれば `internal` で失敗し、`detail` に一覧（下記） |

## 共通の規則

引数は、省略可能なものに既定値を設けます（表の「既定」）。未知の引数と、既知の引数の
未知の値（型の相違・定められた綴り以外の値）は `invalid_args` で返します（[通信規則「互換性」](../protocol.md#互換性)）。
引数の値の `null` は省略と見なさず、型の相違として拒否します（省略する場合はキーごと省略します）。

**数値は、整数と実数を表記で区別しません**（JSON に区別が無く、`2.0` を `2` と出力する言語も多いため）。
実数の引数はどの表記の数値も受理します。整数の引数は、値が整数であれば表記によらず受理し（`2`・`2.0`・`2e0`）、
小数部のある値（`2.5`）と、範囲外の値は `invalid_args` で拒否します。数値でない値（文字列の `"2"` など）は
型の相違として拒否します。**整数の引数は、ツールごとに範囲を定めていなくても 0 以上 2147483647（`int32` の最大）以下です**
（`offset:1e30` のように整数でも収まらない値を拒否するため）。

- **整数か否かと範囲は、記述された 10 進の値で厳密に判定します**（浮動小数点数に変換してから判定しません）。
  浮動小数点数に変換すると、`2.0000000000000001` は 2 に丸められて受理してしまい、`1e400` は無限大になるためです。
  いずれも拒否します。
- 値で判定するので、次のものは受理します: `-0`・`-0.0`（値は 0。負の値として拒否しません）・`0e99999999`・
  `0e-99999999`・`0.0000000001e10`・1 の後に 0 を 1 万個並べて `e-10000` としたもの（値は 1）・
  `2e0000000000000000000000`（指数の先頭の 0 は JSON の文法が許容します。値は 2）。
- 指数がどれほど大きくても、桁溢れや長時間の処理を生じずに拒否します（`1e999999999999999999` は範囲外、
  `1e-999999999999999999` は小数部があるとして `invalid_args`）。

**結果の実数（`scale`・`bounds` の値）の桁数は、元の値に復元できる最短のものとし、表記は Go の `encoding/json`
に準拠します**（プラグインの綴りを定まった基準に統一し、その基準をフィクスチャで C++ と Go の両側から検証するため）。

- **0 と、`1e-6 ≤ |x| < 1e21` は固定小数点で記述します**（`0`・`100000`・`1500000`・`0.0001`・`0.000001`・`2366.025`）。整数の値は
  小数点を付けません（`50.0` は `50`）。前述の通り、呼び出し元は表記で整数と実数を区別しません。
- それ以外は指数で記述し、指数は符号を付けて先頭の 0 を付けません（`1e+21`・`1e-7`・`1.5e-7`）。
- `-0` も Go と同様に `-0` と記述します（読み手にとっては 0 と同じ値です。Go と綴りを統一するため、符号を省きません）。
- **有限でない値（無限大・NaN）は JSON で表現できないので、そのフィールドを `null` にします**（`bounds` は 4 つの
  いずれかが有限でなければ `bounds` ごと `null`）。
- **実数と綴りの組はフィクスチャのファイル（`tests/fixtures/reals.json`）に格納し**、C++ と Go の両方のテストが読み込みます
  （Go と同じ綴りであることを、片側のテストに記述した期待値のみで決定しないため）。これはツールの結果の規則で通信規則では
  ないので、通信規則のフィクスチャ（`protocol/fixtures`。[通信規則のフィクスチャ](../fixtures.md)）とは区別して配置します。

**引数の検証は次の順に行い、最初に該当したもので返します**（どの `reason` を返すかを定めておくため）。
1. 引数の形式（未知の引数・型・値の範囲・必須の欠落・`save`・`export_pdf` の `to` の形式。[保存先の検証](save-target.md#to-の形式)）→ `invalid_args`。
2. 図面が無い → `internal`（`no_document`）。**「図面が無い」は、ツールが使用するものの有無で判定します。** 前面の図面を読み取る
   ツール（`layers`・`classes`・`layer_objects`・`object_counts`）は `GetCurrentLayer()` が `nullptr` か否か（`ping` の
   `document_open` と同じ基準）、図面を指定するツール（`activate`・`save`・`close`・`export_pdf`）は `GetOpenFilesList` の件数が 0 か否か（指定する図面を
   検索する一覧と同じもの。`run_script` も同じ）で判定します。2 つが一致することを確認したのは、起動の直後と全て閉じた後のみです（mac / Windows）（[Findings「Timers and Notifications」の 4 の 8](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Timers%20and%20Notifications.md)）。件数が 1 以上でも前面の
   図面が無い状態があれば、読み取りツールは `no_document` で拒否し、`save`・`close`・`export_pdf` は指定した図面に作用します（いずれもツールが
   使用するものに適合している）。`documents` は失敗にせず空の一覧を返し、`ping` は失敗せずに `document_open` を偽にします。
3. 引数が指定するもの（`document`・`layer`・`export_pdf` の `sheets`）が実在しない → `invalid_args`。指定するものが 1 つに定まらない
   （`document` に一致する図面が 2 枚以上 → `internal`（`document_ambiguous`）、`layer`・`sheets` の要素に一致するレイヤが 2 枚以上 →
   `internal`（`layer_ambiguous`））。`export_pdf` は `document` を検証した後、`sheets` を検証する前に図面を前面にし、前面にできなければ
   その時点で `internal`（`reason` なし）で失敗します（シートレイヤの名前は前面の図面からのみ読み取れるため。[`export_pdf`](#export_pdf)）。
4. ツールごとの状態（`save`・`export_pdf` は[保存先の検証「状態の検証」](save-target.md#状態の検証)の順）→ `internal`。

**ツールが返す失敗の `invalid_args` と `internal` は、次のように区別します**（[通信規則「応答」](../protocol.md#応答idresjson)）。

- **`invalid_args`** は、引数そのものが誤っている場合: 未知の引数・型や値の誤り・必須の欠落、引数が指定するもの
  （`document` の図面・`layer` のレイヤ・`sheets` のシートレイヤ・`open` の `path` のファイル）が実在しない
  （`open` の `path` がフォルダである場合も）、
  `save`・`export_pdf` の `to` の形式（拡張子・使用できない文字など）。
- **`internal`** は、引数は正しく、指定するものも実在するが、それ以外の状態のために実行できない場合: 図面が無い
  （`no_document`）・指定するものが 1 つに定まらない（`activate`・`save`・`close`・`export_pdf`・`run_script` の `document_ambiguous`、`layer_objects`・
  `object_counts`・`export_pdf` の `layer_ambiguous`）・
  図面が開いている（`quit` の `documents_open`）・保存先が既に使用されている（`save` の `to_is_open`・
  `file_exists`。`to` は新規に作成するファイルを指定するので、既に存在することは状態に該当する）・保存先の親のフォルダが無い
  （`parent_missing`）・保存先を検証できない（`to_check_failed`）・開くファイルを検証できない（`open` の `path_check_failed`）・図面に undo イベントが開いている（`export_pdf` の
  `undo_event_open`）・図面が閉じなかった（`close` の `not_closed`）・図面が既に開いている（`open` の `already_open`）・開いていられる図面の数に達している（`open` の `too_many_documents`）・図面が開かなかった（`open` の `not_opened`）・SDK の失敗（`save` の `save_failed`・`export_pdf` の `export_failed`）・スクリプトの失敗（`run_script` の `script_error`・`script_not_run`）・ツール内部の例外。

呼び出し元が理由で分岐する場合は、`code` ではなく `detail` の `reason` を参照します（`reason` を返す失敗のみ）。

## `ping`

```json
{"version":"abc1234","branch":"main","protocol":7,"pid":4242,"session":false,"started":true,"notification_registered":true,"document_open":true,"current_layer":"1F"}
```

| フィールド | 値 |
| --- | --- |
| `version` | `VW_BUILD_VERSION`（短い sha。更新が反映されたかを確認する手掛かり） |
| `branch` | `VW_BUILD_BRANCH`（PR のプレリリースをインストールしているかが判別できる） |
| `protocol` | 通信規則の版（[通信規則「版」](../protocol.md#版)） |
| `pid` | 受付処理を行っている Vectorworks のプロセス ID（2 つ起動している場合にどちらが受け付けているかが判別できる） |
| `session` | セッション ID を発行しているか（[通信規則「占有」](../protocol.md#占有セッション)）。`ping` は占有によらず全ての呼び出し元に応答する |
| `started` | Vectorworks が起動を完了したか（最初の `kNotifyBeforePendingUpdate` を受け取ったか。`quit` の `starting` と同じ判定。[`quit`](#quit)）。起動画面・Cineware の起動の待機中は偽で応答し、「開発元不明のプラグイン」のダイアログの表示中は `busy` で拒否されます（Vectorworks 自身のモーダルのダイアログ）。呼び出し元が起動の完了を待機する手順は `vw2026 help launch`・[推奨設定「起動の手順」](../recommended-settings.md#起動の手順開発元不明のプラグイン) |
| `notification_registered` | 起動の完了の目印となる通知を登録できたか（`quit` の `detail` の `notification_registered` と同じ）。偽の間は `started` が真にならないので、偽が続けば呼び出し元は待機を中止して人に通知します（プラグインは周期処理ごとに登録を再試行する） |
| `document_open` | 図面が開いているか（`GetCurrentLayer()` が `nullptr` でないか。[共通の規則](#共通の規則)の検証の順の 2） |
| `current_layer` | 現在のレイヤの名前。図面が開いていなければ `null` |

図面が無い場合は次のように応答します（`GetCurrentLayer()` は異常終了せずに `nullptr` を返します）。

```json
{"version":"abc1234","branch":"main","protocol":7,"pid":4242,"session":false,"started":true,"notification_registered":true,"document_open":false,"current_layer":null}
```

例の `protocol` は記述した時点の版です（[通信規則「版」](../protocol.md#版)）。

## 読み取りツール（`layers`・`classes`・`layer_objects`・`object_counts`）

図面を読み取るのみのツールです。使用する SDK 呼び出しと挙動は SDK リファレンスで
確認済みです（[SDK の調査 4](../sdk-research.md#4-ツールが使用する-sdk-呼び出し)）。いずれも前面の図面
（アクティブな図面）を読み取ります。

**共通の取り決め:**

- **図面が開かれていなければ（[共通の規則](#共通の規則)の検証の順の 2）`internal` で失敗し、`detail` に `{"reason":"no_document"}` を付与します。**
  SDK は図面が無くても異常終了せずに空の列を返します（[Findings「Layers and Stories」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Layers%20and%20Stories.md)の「OS タイマーの刻みの中・図面 0 枚」・
  [Findings「Attributes and Classes」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Attributes%20and%20Classes.md)の「タイマーの刻みから呼べる。図面 0 枚でも落ちない」）が、
  空の結果（`object_counts` の `total:0` など）を「内容の無い図面」と区別できなくなるので、失敗にします。
- **`layer` はレイヤの名前で、`layers` の `name` と完全に一致するものを検索します**（リソースの参照で取り込まれた
  レイヤは `NNA#<n>_<元の名前>` の形式のまま渡す）。一致しなければ `invalid_args` で拒否します。一致するレイヤが 2 枚以上
  あれば、いずれも読み取らずに `internal` で失敗し、`detail` に `{"reason":"layer_ambiguous"}` を付与します（Vectorworks は
  同名のレイヤを参照で取り込むことも拒否する（[Findings「Layers and Stories」の「参照で入ってきたレイヤ」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Layers%20and%20Stories.md#参照で入ってきたレイヤ参照の方法で-2-通りの姿になる見分けは-isobjectfromreferencedfilelayer)）ので
  通常は発生しないが、未確認の経路で同名のレイヤが 2 枚になっても、暗黙にどちらかを読み取ることはしない。`document_ambiguous` と同じ扱い）。
  図面が無い場合は、`layer` を検証する前に `no_document` で失敗します。
- **並び順は SDK の列の順で、背面→前面です**（`layers` も `layer_objects` も同じ向き）。画面上の並びに
  合わせて並べ替えることはしません（呼び出し元が並べ替える）。

### `layers`

図面のレイヤ（型が `kLayerNode`（31）のもの）を返します（[Findings「Layers and Stories」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Layers%20and%20Stories.md)の
「レイヤを列挙する」）。

| フィールド | 値 |
| --- | --- |
| `name` | レイヤの名前（`GetObjectName`）。リソースの参照で取り込まれたレイヤは `NNA#<n>_<元の名前>`、レイヤの参照で取り込まれたレイヤは元の名前のまま（下記） |
| `kind` | `design`（`ovLayerType` が 1 か 3）・`sheet`（2）。それ以外の値（Findings で未確認の種類）は `null` |
| `referenced` | 参照で取り込まれたレイヤか（`IsObjectFromReferencedFile(layer)`。参照の方法によらず真。下記） |
| `scale` | 縮尺の分母（`GetLayerScaleN`。1/50 なら `50`、1:1 なら `1`）。SDK は `double_gs` で返すので実数として記述します（[Findings「レイヤの縮尺」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Layers%20and%20Stories.md#レイヤの縮尺setlayerscalen-は黙って効かないことがある)。確認した縮尺はいずれも整数で、整数でない縮尺は未確認）。**シートレイヤは SDK の返す通り常に `1`**。有限でなければ `null`（[共通の規則](#共通の規則)） |
| `objects` | レイヤの直下の図形の数（下記「計数の方法」） |
| `current` | 現在のレイヤか（`GetCurrentLayer()` とハンドルが一致するか） |

- **並びは作成順で、デザインレイヤとシートレイヤが混在します。** オーガナイザはデザインレイヤのみを
  この逆の順（`#` の 1 が最前面）に表示し、シートレイヤはこの順のまま表示します
  （[Findings「Layers and Stories」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Layers%20and%20Stories.md)の「順序」）。
- `include_sheets` が偽なら、`kind` が `sheet` のものを除外します（`kind` が `null` のものは除外しない）。
- **`kind` が `null` のレイヤも除外せずに返し**、`objects` も計数します。`object_counts` の図面全体の和と矛盾しない
  ようにするためです。
- **参照で取り込まれたレイヤも返します**（`referenced` が真）。別の図面を参照すると、参照元のデザインレイヤが同じ列に
  型 31 のまま格納され、**参照の方法によって 2 通りの形態になります**（mac と Windows で同じ。[Findings「Layers and Stories」の
  「参照で入ってきたレイヤ」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Layers%20and%20Stories.md#参照で入ってきたレイヤ参照の方法で-2-通りの姿になる見分けは-isobjectfromreferencedfilelayer)。
  [SDK リファレンス #310](https://github.com/min-nano/vectorworks-developer-sdk-reference/issues/310)）。

  | | リソースの参照（`CreateReference`・オーガナイザの既定） | レイヤの参照（オーガナイザで「レイヤを参照」にして、参照レイヤを選択する） |
  | --- | --- | --- |
  | `name` | `NNA#<n>_<元の名前>` | 元の名前のまま |
  | `kind` | `design`（`ovLayerType` が 3） | `design`（`ovLayerType` が 1） |
  | `referenced` | 真 | 真 |
  | `objects` | 参照しただけなら 0。デザインレイヤビューポートが参照すると参照元の図形の数（下記） | 参照元の図形の数（直下に存在する） |
  | 列の位置 | 自身のレイヤの後 | 列の先頭（自身のレイヤより前） |
  | `scale` | 参照元の縮尺 | 参照元の縮尺 |

  - **参照由来か否かは `IsObjectFromReferencedFile(layer)` で判定します。** `ovLayerType` の 3 はリソースの参照でのみ設定され、
    レイヤの参照で取り込まれたレイヤは 1 で、自身のレイヤと区別できないためです。
  - **レイヤの参照で取り込まれた図形も計数します**（`objects`・`layer_objects`・`object_counts`）。情報パレットも「全てを選択」で
    これを「N 図形 - ロック状態」と計数し（下記「計数の方法」と同じ数）、図形は参照元の型・クラス・外形のまま参照できるためです。
    参照の内容を除外したい呼び出し元は、`referenced` が真のレイヤを除外します（参照で取り込まれたレイヤの直下の図形は、いずれも参照元の
    ものです。図形単位の目印は返しません）。`object_counts` の図面全体も、これらを含んだ和です。
  - **リソースの参照で取り込まれたレイヤの `objects` は、デザインレイヤビューポートの有無で変わります**
    （[Findings「Layers and Stories」の「参照で入ってきたレイヤ」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Layers%20and%20Stories.md#参照で入ってきたレイヤ参照の方法で-2-通りの姿になる見分けは-isobjectfromreferencedfilelayer)。
    [SDK リファレンス #374](https://github.com/min-nano/vectorworks-developer-sdk-reference/issues/374)）。
    画面の「ビューポートを作成」でその参照を参照元にしたデザインレイヤビューポートを作ると、直下に参照元の図形が
    格納され、`objects`・`layer_objects`・`object_counts` はそれを計数します。ビューポートを削除しても図形は残り、
    ビューポートが無い状態で参照を更新すると、図形は置き石（型 90。計数しない）に置き換わって 0 になります。
    したがって 0 と参照元の数のいずれにも固定されません。情報パレットの「全てを選択」は、このレイヤをアクティブに
    しても図形を選択せず、数を表示しません。
  - 参照を解除する際に「参照レイヤ: ファイルに残す」を選択すると、レイヤと図形は自身のものになり、`referenced` は偽に
    変わります。

### `classes`

`ForEachClass(false, …)` で、前面の図面のクラスの名前を返します（[Findings「Attributes and Classes」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Attributes%20and%20Classes.md)の
「クラスの一覧は `ForEachClass` で列挙する」）。

- **参照している図面のクラス（`NNA#<n>_…`）は含めません**（`doGuestClasses` は偽）。オーガナイザと同じ構成です。
- **並びはクラスの ID の順（作成順）です。** オーガナイザは名前の順に表示しますが、その並べ方に倣わず、
  呼び出し元が並べ替えます。
- 階層の名前（`-` 区切り）は 1 つのクラスの名前のまま返します（親のクラスは実在しない）。

### `layer_objects`・`object_counts`

**計数の方法:** レイヤの**直下**の図形を計数します。グループ・シンボル・PIO・壁などは内容を計数せずに 1 つとします。
終端（型 0）と undo の置き石（型 90。並べ替え・消去・取り消しで増加し、保存しても消えないものがある）は図形として計数しません。これが情報パレットの「全てを選択」の「N 図形」と一致します
（オーガナイザに数の列は無い。[Findings「Layer Objects」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Layer%20Objects.md)の「まとめ」・2・3）。
グループの内部へ降りる指定は設けません。

- **`object_counts` の図面全体は、`layers`（`include_sheets` が真）が返す全てのレイヤの直下の数の和です。**
  シートレイヤ（ビューポートなど）を含み、シンボルの定義（どのレイヤにも属さない）は含みません。
- **`layer_objects` に `type` を渡すと、その種別の図形のみに絞り込んでから計数します。** `offset` は絞り込んだ後の
  並びで読み飛ばす数、`returned` は返した数、`total` は絞り込んだ後の数です（`offset` と `limit` でページを送れるように）。
- **`index`** は、絞り込んだ後の並び（背面→前面。型 0 と 90 を除く）の中の 0 起点の位置です（`offset` に、返した
  配列の中の位置を加えたもの）。消去・取り消し・並べ替えで変化するので、図形の識別子には使用できません。レイヤ全体の
  前後関係が必要なら、`type` を省略して取得します。
- **`limit` は 1〜1000、`offset` は 0 以上、`type` は 0 以上の整数です。** 範囲外の値と、小数部のある値（`2.5`）は
  `invalid_args` で拒否します（数値の受理の仕方は[共通の規則](#共通の規則)）。`offset` が `total` 以上なら `objects` は空で
  成功します。表に無い番号の `type` も拒否せず、該当する図形が無ければ `total` は 0 です。`limit` に上限を設けるのは、
  1 回の受付処理と応答を過大にしないためです。
- **`type`** は `GetObjectTypeN` の番号です（引数の `type` も番号）。**`type_name`** は、番号から名前を取得する手段が
  SDK に無いので（[Findings「Layer Objects」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Layer%20Objects.md)の 5）、
  プラグインが独自の表（下記）で引きます。表に無い番号は `null` です。
- **`type_name` の表。** 綴りはこの表が真実です。レイヤの直下か図形の内部に出現することを Findings で確認した種別のみを
  掲載します（[Findings「Layer Objects」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Layer%20Objects.md)の 5。番号と定数は `Objs.TDType.h`）。
  検証用の図面で出現したシンボル定義（16）は、どのレイヤにも属さず `layer_objects` に出現しないので掲載しません。綴りは定数の
  名前から先頭の `k` と末尾の `Node` を除いて作成しましたが、決定するのは規則ではなくこの表です。**掲載した綴りは
  変更しません。** 表に行を追加する（`null` だった番号に名前を付ける）ことは互換性のある変更として行えるので、呼び出し元は `null` を
  扱います。

  | `type` | 定数 | `type_name` |
  | --- | --- | --- |
  | 2 | `kLineNode` | `line` |
  | 3 | `kBoxNode` | `box` |
  | 4 | `kOvalNode` | `oval` |
  | 5 | `kPolygonNode` | `polygon` |
  | 6 | `kArcNode` | `arc` |
  | 10 | `kTextNode` | `text` |
  | 11 | `kGroupNode` | `group` |
  | 15 | `kSymbolNode` | `symbol` |
  | 17 | `kLocusNode` | `locus` |
  | 21 | `kPolylineNode` | `polyline` |
  | 24 | `kExtrudeNode` | `extrude` |
  | 68 | `kWallNode` | `wall` |
  | 84 | `kCSGTreeNode` | `csg_tree` |
  | 86 | `kParametricNode` | `parametric` |
  | 122 | `kViewportNode` | `viewport` |

- **`pio_name`** は PIO（`type` が 86）の名前（`VWParametricObj::GetParametricName()`。`Door` など）で、PIO で
  なければ `null` です。
- **`name`** は `GetObjectName` の値のままで、名前の無い図形は空文字列（`""`）です（Vectorworks でも空の名前と
  区別が無い）。**`class`** はクラスの名前（`GetObjectClass` → `ClassIDToName`）です。
- **`bounds`** は `GetObjectBounds` の外形で、**単位は常に mm**です。結果の **`unit`** は常に `"mm"` で、
  単位の取り違えを防止するために設けます。値は図面の単位にもレイヤの縮尺にもよらない世界座標の実数です。`GetObjectBounds` が偽を
  返した図形と、4 つの値のいずれかが有限でない図形は `null` です（[共通の規則](#共通の規則)）。偽を返すことを確認したのは
  undo の置き石のみで（[Findings「Layer Objects」の 2](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Layer%20Objects.md#2-列に混ざる図形でないもの)）、置き石は計数する図形から除外してあるので、
  列に残る図形で偽を返すものは未確認です。返した場合に備えて `null` にします。
  - **`left ≤ right`・`bottom ≤ top` です。** `left`・`right` は X の小さい側と大きい側、`bottom`・`top` は Y の
    小さい側と大きい側で、プラグインが SDK の外形から最小値と最大値を取得して格納します（画面の座標のように Y が下向きに
    増加するとは解釈しない）。
  - 回転した図形は外接矩形、3D の図形は平面上の外接矩形です。
  - 文字の大きさは、作成時のレイヤの縮尺で決まります（1:50 のレイヤで作成した文字は 50 倍。
    [Findings「Layer Objects」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Layer%20Objects.md)の 6）。
  - シートレイヤの図形（ビューポートなど）は用紙上の mm です。

## `quit`

CLI はプログラムやスクリプトから使用するので、**保存の確認を表示させない**ことを `quit` の前提とします。
保存済みの図面の未保存の変更は SDK から読み取れず（[Findings「未保存の変更ありは読めない」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#未保存の変更ありは読めない)。
`outSaved` も `fIsInMemoryOnly` も、図面がディスクのファイルに関連付けられているかを表すのみ）、無題の図面は変更が無くても
終了時に保存の確認が表示されます。そこで **`quit` は、図面を 1 枚も開いていない場合のみ受理します**。
開いている図面を閉じておくのは呼び出し元の役割です。

- **Vectorworks が起動を完了するまでは、終了を要求せずに `internal` で失敗します**（`detail` は
  `{"reason":"starting","notification_registered":<真偽>}`。図面の一覧を参照するより先に返す）。`error` は「Vectorworks が起動を
  終えていないので終了しませんでした」を含む固定の文言です。
  - **`notification_registered`** は、起動完了の目印となる通知（下記）を登録できたか否かです。偽なら目印は永久に立たないので、
    起動を待機して再度呼び出しても成功しません（`error` にも「起動を終えたことを知る通知を登録できていません」が付く）。プラグインは
    登録できるまで周期処理ごとに再試行するので、偽が続くのは登録が成功しない場合のみです。呼び出し元は、真なら起動を待機して再度呼び出し、
    偽が続けば再呼び出しを中止して人に通知します。
  - 起動を完了する前に終了を要求すると、mac では、Cinema4D（Cineware）の起動の待機中なら起動画面のまま停止して強制終了でしか
    停止できず、「開発元不明のプラグイン」のダイアログの表示中なら要求が暗黙に破棄されます。いずれも呼び出し元からは失敗が見えません
    （[SDK リファレンス #312](https://github.com/min-nano/vectorworks-developer-sdk-reference/issues/312)。[Findings「Timers and Notifications」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Timers%20and%20Notifications.md) の 4 の 9）。
  - プラグインは最初の周期処理（起動画面の段階）から応答するので、`launch` の後に `status` が稼働中と応答し、`ping` が応答しても、
    まだ起動を完了していないことがあります。
  - **起動を完了したか否かは、最初の `kNotifyBeforePendingUpdate` で判別します**（Vectorworks のアイドルから届く通知。起動画面・
    Cineware の起動待ち・「開発元不明のプラグイン」のダイアログの表示中には届かず、ホーム画面が表示された後に初めて届く。その後の
    周期処理から終了を要求すると通常通り終了する。[SDK リファレンス #317](https://github.com/min-nano/vectorworks-developer-sdk-reference/issues/317)。同 4 の 9「起動を終えた目印」）。ダイアログの表示中は、
    利用者が「続ける」を押すまで `starting` で拒否され続けます。再度呼び出すか否か・いつまで待機するかは呼び出し元が決定します
    （[設計「CLI のプリミティブ性の維持」](../design.md#cli-のプリミティブ性の維持)）。
  - Windows の起動途中の挙動は計測していません（[#316](https://github.com/min-nano/vectorworks-developer-sdk-reference/issues/316)。仮想環境で DirectX を有効にできない）。
    mac と同じ実装にしてあり、起動を完了した後に通知が届いて `quit` が受理されることは Windows の実機で確認しました
    （起動の途中に `starting` で拒否されることは Windows では未確認）。
- **図面が 1 枚でも開いていれば（`GetOpenFilesList` の件数で判定します）、終了を要求せずに `internal` で失敗します。**
  `error` は「図面が開いているので終了しませんでした。先に図面を閉じてください」を含む固定の文言で、
  `code` は通信規則の共通の種別のまま（ツールごとの種別は追加しない。[通信規則「応答」](../protocol.md#応答idresjson)）です。
- **失敗の応答の `detail`** に、開いている図面の一覧を記載します（[通信規則「応答」](../protocol.md#応答idresjson)の
  `detail`。呼び出し元が閉じるべき図面を把握するため）。

  ```json
  {"ok":false,"code":"internal","error":"図面が開いているので終了しませんでした。先に図面を閉じてください","detail":{"reason":"documents_open","documents":[{"name":"plan.vwx","path":"/Users/me/plan.vwx","untitled":false,"ref":2},{"name":"名称未設定 1","path":"/Applications/Vectorworks 2026/名称未設定 1","untitled":true,"ref":9}]}}
  ```

  | フィールド | 値 |
  | --- | --- |
  | `reason` | `documents_open`（`quit` の失敗の理由を表す固定の綴り。呼び出し元はこれで分岐する。起動を完了していない場合は前述の `starting`、閉じた図面が内部に残って後処理できなかった場合は後述の `closed_documents_remain` で、いずれも `documents` を持たない） |
  | `documents[].name` | 図面の名前 |
  | `documents[].path` | 図面のパス（`documents` と同じ。`untitled` が真の図面は「アプリケーションのフォルダ＋名前」（「名称未設定 N」・「<元の名前> コピー 1」など）でファイルとしては存在しない） |
  | `documents[].untitled` | ディスクのファイルに関連付けられていない図面か（`documents` の `untitled` と同じ） |
  | `documents[].ref` | 図面の識別子（`documents` の `ref` と同じ。`close` に `path` と組で渡す） |
- **一覧が空でも、`close` で閉じた図面が Vectorworks の内部に残っていれば、終了を要求する前に後処理を行います**
  （[閉じた図面の後処理](#閉じた図面の後処理)）。上限の回数までに後処理が完了しなければ、終了を要求せずに `internal` で失敗し、
  `detail` に `{"reason":"closed_documents_remain"}` を付与します。後処理の後に再度一覧を参照し、図面が開いていれば
  （後処理の間に開かれたもの）、終了を要求せずに `documents_open` で拒否します。
- **図面が 0 枚（残存する図面も無い）なら、保存の確認は表示されません。** 応答を書き込んでから、受付処理の外で
  `CloseAllFilesAndQuitVectorworks(true, false)` を要求します（[構成「受付処理の流れ」](architecture.md#受付処理の流れ)）。
  第 1 引数は常に真です（`quit` は図面を保存するか破棄するかを決定しません。決定するのは呼び出し元で、`save`（新しいパスへ）・
  `close`（変更を破棄する）で事前に処理します）。第 2 引数は常に偽です（下記「再起動の手段は設けません」）。
  検証してから要求するまでの間に利用者が
  図面を開くと、保存の確認が表示されうる競合が残りますが、`quit` は占有の中でのみ呼び出せ、呼び出し元が図面を閉じた直後に
  呼び出す使用方法なので、通常は発生しません。
- **図面を保存して閉じるのは呼び出し元です。** 保存するか破棄するかも呼び出し元が決定します（`quit` に保存・破棄の指定は設けず、
  CLI にも追加しない。[設計](../design.md#cli-のプリミティブ性の維持)）。残したい図面（変更）は `save` で新しいパスへ保存してから、
  全ての図面を[下記の `close`](#図面を操作するツールdocumentssaveclose)で閉じます。`close` は保存の確認を表示せず、未保存の変更を破棄します。
- **パスを読み取れなかった図面（`path` が空）と、`path` が他の図面と重複する図面も、`close` で閉じられます。** `detail` の
  `documents[]` の `path` と `ref` を組で `close` に渡します（[`documents` の `ref`](#図面を操作するツールdocumentssaveclose)）。
- **占有の中でのみ呼び出せます**（[通信規則「占有」](../protocol.md#占有セッション)。占有していなければ
  `no_session`、他が占有していれば `occupied` で拒否される）。Vectorworks が終了すれば占有も消滅します。
- **終了の要求の処理中は拒否されます**（`busy`。[通信規則「Vectorworks が処理中」](../protocol.md#vectorworks-が処理中)）。
  前述の競合で保存の確認が開いている間に届いた 2 つ目の `quit` も `busy` で拒否されるので、終了の要求は重複しません。
  終了の要求の処理中は `ping` と読み取りツールも `busy` で拒否され、`vw2026 tools`・`vw2026 session start`・`vw2026 session end` のみが応答します（表に無いツールは `unknown_tool`）
  （[構成「Vectorworks が処理中」](architecture.md#vectorworks-が処理中)）。
- **Vectorworks 自身のモーダルのダイアログ（環境設定など）の最中も `busy` で拒否されます**（終了の依頼が
  失われないように。応答する範囲は終了の要求の処理中と同じ。ダイアログは `vw2026 dialog` で閉じる）。
- **再起動の手段は設けません**。再起動するのは呼び出し元で、`session start` で占有を
  取得してから `quit`（`--session` を付ける）・停止の待機・`launch`・起動の待機、を組み合わせます（更新を
  挟む形態を含めて[インストール「処理の流れ」](install-and-update.md#処理の流れ)）。
- 終了を確認するのは呼び出し元の役割です（`vw2026 status` が停止中と応答するまで繰り返す。保存の確認が開いている間の扱いは
  [通信規則「生存の判定」](../protocol.md#生存の判定)）。

## 図面を操作するツール（`documents`・`save`・`close`）

シートレイヤを PDF に書き出す [`export_pdf`](#export_pdf) も、`document` をここと同じ規則で指定します。

`quit` の前に図面を整理する（残したい図面を新しいパスへ保存する・図面を閉じる）ためのツールです。使用する SDK 呼び出しは SDK
リファレンスで確認済みです（[Findings「指定した図面を保存する・閉じる」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#指定した図面を保存する閉じる前面に依存せず)。
Vectorworks 2026 / mac。Windows も挙動は同じで、異なるのはパスの比較方法。[同「Windows」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#windows振る舞いは-mac-と同じ違うのはパスの比べ方と開ける図面は-8-枚まで)・[SDK リファレンス #283](https://github.com/min-nano/vectorworks-developer-sdk-reference/issues/283)）。**`close` は保存の確認を表示せずに閉じ、未保存の変更を破棄します**（利用者の判断。下記）。保存は呼び出し元の責任で、
残したい図面は、`save` で新しいパスへ保存してから `close` します（`save` は上書き保存をしない）。不要な図面は、保存せずに `close` します。
利用者の環境設定によっては、保存の度に保存先の隣の `VW Backup/` に図面と同じ大きさのコピーも作成されます
（大きな図面を繰り返し保存する使用方法では、ディスクの容量を多く消費します）。

**前面の図面（コンテキスト）に依存せず、対象の図面を引数で指定します。** プラグインが自身で開いた図面か否かを
記憶することもしません（どの図面にも使用できる）。

| ツール | 種類 | 引数 | 結果 |
| --- | --- | --- | --- |
| `documents` | read | なし | `{"documents":[{"name","path","untitled","ref","active"}],"count"}` |
| `save` | app | `document`（必須）・`ref`・`to`（必須） | `{"document","path"}`（下記） |
| `close` | app | `document`（必須）・`ref` | `{"closed":true}`（閉じた図面が内部に残って後処理できなければ `"closed_documents_remain":true` も） |

```json
{"documents":[{"name":"plan.vwx","path":"/Users/me/plan.vwx","untitled":false,"ref":2,"active":true},{"name":"名称未設定 1","path":"/Applications/Vectorworks 2026/名称未設定 1","untitled":true,"ref":9,"active":false}],"count":2}
{"document":"/Applications/Vectorworks 2026/名称未設定 1","path":"/Users/me/tmp/a.vwx"}
{"closed":true}
```

上から `documents`・無題の図面を `to` へ保存した `save`・`close` の結果です。

- **図面が 1 枚も開いていなければ、`save`・`close` は `internal` で失敗し、`detail` に `{"reason":"no_document"}` を
  付与します**（[共通の規則](#共通の規則)の検証の順の 2。`document` を検証する前に返す）。
  `documents` は失敗にせず、空の一覧を返します。
- **`documents`** は `GetOpenFilesList` の項目を、その順のまま並べます（並べ替えない）。**`count`** はその数です。
  順の意味（開いた順・前面からの順など）は未確認なので、呼び出し元は順に依存せず `active` と `path` で識別します。
- **`name`** は `path` の最後の区切り文字より後ろの部分です（SDK に名前を問い合わせずにパスから生成する）。
- **`active`** は、前面の図面（読み取りツールが読み取る図面）か否かを表します。`GetOpenFilesList` の `fIsActive` をそのまま
  記載します（構造体は [Findings「存在する API」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#存在する-apiヘッダ根拠)、実測の `active` は [同「`GetOpenFilesList` と `fileRef`」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#getopenfileslist-と-fileref)）。真が丁度 1 つか否かは
  未確認です。
- **`untitled`** は、図面がディスクのファイルに関連付けられていないか否か（`GetOpenFilesList` の `fIsInMemoryOnly`）です。
  一度も保存していない図面の他、**古い版・読み取り専用・他の Vectorworks が使用中のファイルを開いた図面**も
  真です（Vectorworks はこれらを元のファイルに関連付かないコピーとして開く。`OpenDocumentPath` で開いても確認なしに
  コピーになる。[Findings「利用者の図面を上書き保存する」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#利用者の図面を上書き保存するダイアログが出る場面と保存先の文字列288)）。
  **Windows で確認したのは読み取り専用と使用中のファイルで、いずれも mac と同じく `untitled` が真です**
  （[Findings「Windows——ほかの Vectorworks が開くファイル」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#windowsほかの-vectorworks-が開くファイルと測れなかった残り291)。#291）。
  **Windows の古い版のファイルと、2 つ目の Vectorworks が開いているファイルは計測できていません**（調査した環境では古い版の
  ファイルを作成できず、2 つ目の Vectorworks を起動できなかった）。プラグインはこれらの場面でも Vectorworks の応答
  （`fIsInMemoryOnly`）に従います。`untitled` にならなくても、`save` は新しいパスへのみ保存し（下記）、`close` も
  保存せずに閉じるので、利用者の古い版のファイルが置き換わることはありません。
  **`untitled` が真の図面の `path` は「アプリケーションのフォルダ＋名前」**で、ファイルとしては存在しません（名前は
  「名称未設定 N」・「<元の名前> コピー 1」・「<元の名前> v2026.vwx」など。N はセッション全体の連番で、開いている間は
  重複しない）。**`untitled` が真の図面は、`path` が他の図面と重複することがあります**（下記。その図面は `ref` を併せて
  指定する）。呼び出し元が `path` をキーにして一覧を扱うと項目を取りこぼします。一覧の項目を識別するキーは `ref` です。
- **`ref`** は図面の識別子（`GetOpenFilesList` の `fFileRef`。0 以上の整数）です。図面ごとに異なり、`path` が重複する図面同士も
  異なります。**同じ起動の中では、閉じた図面の `ref` が後に開いた図面に付くことはありません**が、**起動をまたぐと別の図面に同じ値が
  付きえます**（[Findings「`GetOpenFilesList` と `fileRef`」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#getopenfileslist-と-fileref)）。連番ではなく、値に意味はありません。
- **`document`** は対象の図面のパスで、`documents` の `path` を渡します。ディスクのファイルに関連付けられた図面同士は、
  パスで一意に定まります（同じファイル名で別のフォルダに保存した 2 枚も識別できる）。`documents` が返した文字列と
  **完全に一致**する図面を検索し（呼び出し元は `documents` の結果をそのまま渡す）、一致しなければ `invalid_args` で拒否します。パスを読み取れなかった図面（`documents` の `path` が空）は指定できず、空の `document` は
  `invalid_args` で拒否します（空の文字列でその図面を閉じない。`ref` を併せて渡せば指定できる。下記）。
  - **`untitled` が真の図面のパスは、一意とは限りません**（Findings も、無題の図面を指定するなら
    `fileRef` の方が確実であるとしている。[Findings「指定した図面を保存する・閉じる」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#指定した図面を保存する閉じる前面に依存せず)）。
    Vectorworks がアプリケーションのフォルダと名前から生成するので、別々のフォルダにある同名の古い版のファイルを開いた
    2 枚は、同じ `<アプリ>/<名前> v2026.vwx` になります（「名称未設定 N」の N は重複しない。読み取り専用のファイルを開いた
    コピー（「コピー N」）も重複しない。[Findings「同じ名前の 2 枚」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#同じ名前の-2-枚パスが重なるのは古い版だけfileref-なら名指せる326)）。利用者がアプリケーションの
    フォルダに同名のファイルを保存して開いていれば、`untitled` が偽の図面とも重複しえます。**`untitled` によらず、
    一致する図面が 2 枚以上あれば、いずれも保存・閉じることをせずに `internal` で失敗し、`detail` に `{"reason":"document_ambiguous"}`
    を付与します**（指定するものは実在するので `invalid_args` にしない。[共通の規則](#共通の規則)の 3 で、指定するものの
    実在の直後に検証する）。暗黙にいずれか 1 枚に作用させると、呼び出し元の意図しない図面を閉じうるためです。
    呼び出し元は `ref` を併せて渡します（下記）。
  - **`ref`**（省略できる）を渡すと、`ref` が一致し、かつ `path` が `document` と完全に一致する図面に作用します。`path` が重複する
    図面・`path` が空の図面（`document` に空の文字列を渡す）も指定できます。`ref` の図面が無ければ（閉じた図面・別の起動の値）
    `invalid_args`、`ref` の図面の `path` が `document` と一致しなければ `invalid_args` で拒否します。`path` と組で照合するのは、
    起動をまたいで持ち回った `ref` が別の図面を指して、意図しない図面を閉じることを防ぐためです（`ref` は起動をまたぐと
    使い直されうる。上記）。`documents`・`open`・`quit` の `detail` の項目の `path` と `ref` をそのまま渡します。
  - **`path` は正規化しません。** SDK が返した文字列をそのまま返します。Windows では、保存時に渡された
    文字列がそのまま残り、区切りのみが `\` に統一されます（ドライブ文字の大小・名前の大小・8.3 の短い名前は修正されない）。
    同じファイルでも、保存時の渡し方次第で別の文字列になります。
- **`save`** は、指定した図面を `to` の新しいパスへ保存します。種類は `app` です（図面の内容は変更せず、ファイルに書き込む。
  [ブリッジ「ツールの一覧」](bridge.md#ツールの一覧)）。`to` は必須で（省略すると `invalid_args`）、既存のファイルは拒否します（下記。[保存先の検証](save-target.md)）。
  `untitled` によらず、どの図面にも使用でき、同じ図面に何度でも使用できます（その度に新しいファイルが作成される）。
  - **上書き保存（図面自身のパスへの保存）は提供しません。** 上書き保存は、自身のファイルが移動・削除された、開いた後で
    読み取り専用になったなどの場面で警告のダイアログを表示し、人が押すまで戻りません
    （[Findings「利用者の図面を上書き保存する」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#利用者の図面を上書き保存するダイアログが出る場面と保存先の文字列288)。#288）。
    事前に検証して拒否するには、OS ごとに書き込めるか否かを判定する手順が必要で（読み取り専用の属性・ロック・ACL・リンク・
    ネットワークの失敗）、それでも検証しきれない場面が残るので、提供しないことで回避します。図面自身のパスは開いている図面の
    パスなので、`to` に渡すと `to_is_open` で拒否されます（下記）。必要になれば、`to` を省略した場合の上書き保存を追加できます
    （現在の呼び出し方は変わらない）。
  - **保存すると、図面のパスは `to` へ移ります**（「名前を付けて保存」と同じ）。元のファイルは書き換わりません。
    その後は、利用者の ⌘S もダイアログを表示せずに `to` のファイルへ保存します。利用者が開いた図面を指定した場合も
    同様で、利用者の ⌘S の保存先が呼び出し元の保存先に変わります。古い版・読み取り専用・使用中のファイルを開いたコピーは
    外見が利用者のファイルそのものなので、利用者が気付きにくくなります。**呼び出し元が指定した図面なので、これを許容します**
    （利用者の判断。CLAUDE.md の 5。`close` が変更を破棄するのと同じ扱い）。呼び出し元は、利用者が開いている図面を `save` したら、
    その図面を閉じるまでを一連の操作にします。
  - **同じ図面を続けて保存する場合は、毎回新しい `to` を渡します**（直前の保存先は開いている図面のパスなので、渡すと
    `to_is_open`）。古いファイルは残り、プラグインも CLI も削除しません（CLAUDE.md の 9）。
  - **`untitled` が真の図面も、他の図面と同じく `to` を必要とします**（`path` はファイルとして存在しないので、そのまま
    保存先に使用できません。上記「`untitled`」）。
  - **保存先のフォルダにファイルを追加できない場合は、Vectorworks がダイアログを表示せずに拒否します**（`save_failed`。書き込みの拒否・
    読み取り専用のボリュームや共有。mac も Windows も。[Findings「新しいパスへの保存で、親のフォルダに書き込めないとき」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#新しいパスへの保存で親のフォルダに書き込めないとき304)。#304）。プラグインは事前に検証しません。
  - **ファイルは追加できるが、保存先のフォルダに Vectorworks のバックアップのフォルダ（`VW Backup`）を作成できない場合は、保存は成功するのに
    OK のみの警告（「バックアップフォルダを作成することができませんでした」）が表示され、押すまで戻りません**（保存の度に表示される。
    サブフォルダの作成のみが拒否されている、同名のファイルが存在する、など）。**プラグインは事前に検証せず、この警告を許容します**
    （利用者の判断）。バックアップを作成するか否か・どこへ作成するかは利用者が環境設定（自動保存）で変更できるので、プラグインが
    判断すると設定と矛盾するためです。通常の保存先では発生しません（自動保存が入で、保存先を固定のフォルダにする[推奨設定](../recommended-settings.md)では表示されない（Windows で確認）。自動保存を切にした場合は、前もって `VW Backup` を作成して防ぐ。同ページ）。表示された場合は人が OK を押し、保存は成功として返ります
    （`GSError` は 0）。
    - **上書き保存を廃止した理由（警告のダイアログで停止する）との相違:** 上書き保存の警告は、利用者が図面のファイルを
      移動した・読み取り専用にしたなど、通常起こりうる場面で表示され、保存も成功しないことがありました。この警告は保存は成功し、
      バックアップのフォルダを作成できない特殊な保存先でのみ表示され、表示されるか否かは利用者の環境設定で変わります。
    - **警告が表示されている間は、ダイアログを表示するツールと同じく人が応答するまで戻りません**（[通信規則「予約ツール」](../protocol.md#予約ツール)の「長く掛かるツール」）。Windows では、呼び出したタイマー自身が再入して
      受付処理が入れ子になり、他の要求は全て `busy` で拒否されます。mac ではタイマーが再入せず、何も応答しません
      （[構成「Vectorworks が処理中」](architecture.md#vectorworks-が処理中)）。`save` を呼び出した `vw2026 call` は、既定の待機の上限
      （30 秒）を超えると「実行されたかもしれない」（終了コード 4）で終了し、応答を読み取れません。そうした保存先に保存しうる
      場合は長い `--timeout` を付けるか、警告が閉じる（他の要求が `busy`・無応答でなくなる）のを待機してから `documents` で
      保存されたか否かを確認します（警告が開いている間は `documents` も拒否されるか応答しないので、「保存されなかった」と解釈しない）。
  - **結果の `document`** は、引数の `document` をそのまま返したもの（保存する前の図面のパス）です。
  - **結果の `path` は、保存の後に `GetOpenFilesList` から読み直した文字列です**（`to` をそのまま返さない。渡した文字列がそのまま
    一覧に残る。[Findings「Windows」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#windows振る舞いは-mac-と同じ違うのはパスの比べ方と開ける図面は-8-枚まで)・
    [同「すでに開かれています」の比べ方（mac）](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#このファイルはすでに開かれていますの比べ方macwindows-と同じ文字列の完全一致)）。
  - **`to` は、保存を呼び出す前に形式と状態を検証します**（規則と理由は[保存先の検証](save-target.md)が真実）。
    - **形式**（`invalid_args`）: 絶対パスで、拡張子が `.vwx` であること。`.`・`..`・空の段・制御文字、OS ごとの
      使用できない文字と長さの上限を超えるものも拒否します（規則は[保存先の検証「`to` の形式」](save-target.md#to-の形式)）。
      プラグインは正規化して渡すことはせず、拒否します。
    - **状態**（`internal`）: 次の順に検証し、最初に該当したものの `reason` を `detail` に付与します。
      1. `to_is_open`: `to` が開いている図面のパスと一致する（NFC に正規化し、大文字と小文字を区別せずに比較する）。
      2. `file_exists`: `to` が既にディスクに存在する（上書きしたければ、呼び出し元が先にファイルを削除する）。
      3. `parent_missing`: `to` の親のフォルダが無い（フォルダでない）。
      - 2・3 で OS の呼び出しが「無い」以外の理由で失敗したら `to_check_failed`
        （`{"reason":"to_check_failed","check":"to"|"parent","os_error":<OS のエラーの番号>}`）。
    - **ネットワークの場所の保存先では、サーバーに到達できないと、OS が失敗を返すまで Vectorworks が停止します。**
      そうした保存先には長い `--timeout` を付けます（[保存先の検証「ネットワークの場所」](save-target.md#ネットワークの場所)）。
  - **`SaveActiveDocumentPath` が 0 以外を返したら、`internal` で失敗し、`detail` に
    `{"reason":"save_failed","gs_error":<値>}` を付与します。** `GSError` は SDK のエラーの番号（`Uint32`）で、値ごとの
    意味は SDK に記述されていません（実測で出現したのは 50331649＝`0x03000001` のみで、保存先が既に存在する場合も長すぎる場合も
    同じ値）。そのため理由を値で区別せず、値をそのまま記載します。
  - **保存そのものは取り消されません。** 但し、**図面に PIO を初めて追加した後の最初の保存**は、取り消しの履歴に
    空の段を 1 つ積みます（Vectorworks の挙動で、別名保存も上書き保存も、mac も Windows も同じ。利用者がその後取り消しを押すと、1 回目は
    何も戻らず、2 回目から戻る。履歴は消えない）。それ以外の `save` は積みません。Vectorworks の挙動で、プラグインからは
    回避できません（[Findings「Undo」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Undo.md)の
    「保存はいつも段を積むわけではない」。#288）。
  - **指定した図面を前面にしてから保存し（`SwitchToOpenFile` → `SaveActiveDocumentPath`）、保存を呼び出した後は成否に
    よらず（`save_failed` でも、例外でも）、前面の図面とカレントレイヤを保存の前の状態に戻します**
    （[Findings「指定した図面を保存する・閉じる」の手順](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#手順getopenfileslist-で引きswitchtoopenfile-で前へ出し前面を戻す)）。
    前面にできたか否かは切り替えた後の一覧で確認し、できなければ保存を呼び出さずに前面を戻し、`internal`（`reason` なし）で
    失敗します（前面が変わらないまま保存を呼び出すと、利用者が前面に開いている別の図面を `to` へ保存してしまうため）。
    保存が 0 を返したのに直後の一覧に前面の項目が無い場合も `internal`（`reason` なし）で失敗します（保存は完了しているので、
    呼び出し元は `documents` で確認する）。保存を呼び出す前に返す失敗（`invalid_args`・`no_document`・`to_is_open`・`file_exists`・
    `parent_missing`・`to_check_failed`）では、前面は変わりません。
- **`close`** は対象の図面を閉じます。**保存はせず、未保存の変更は確認なしに破棄します。** 種類は `app` です。
  対象の図面を前面にしてから `CloseDocument()` を呼び出します（前面の図面に作用する。
  [Findings「`CloseDocument()` は `false` を返しながら閉じている」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#closedocument-は-false-を返しながら閉じている未保存の変更も黙って捨てる)）。
  - **保存の確認は表示しません**（利用者の判断）。メニューの「閉じる」（`DoMenuName("Close", 0)`）は確認を表示し、人が
    応答するまで戻らないうえ、何も変更していない図面でも表示される場面があるので使用しません。`close` を呼び出すことを、呼び出し元が
    変更を破棄すると指定したものと見なします（CLAUDE.md の 5）。**利用者が開いている図面を指定すると、その図面の未保存の
    変更も暗黙に失われます。** 保存済みの図面に未保存の変更があるか否かは SDK から事前に読み取れないので、プラグインは
    検証しません。呼び出し元は `documents` の `path` をそのまま渡し、残したい変更は事前に利用者に保存してもらいます。
  - **mac でも Windows でも、どの図面でも確認は表示されません**（無題・保存済み・`OpenDocumentPath` で開いたのみ・古い版や
    読み取り専用・使用中のファイルを開いたコピー・大きな図面。[Findings「Windows と、「閉じる」で確認が出る図面」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#windows-と閉じるで確認が出る図面305mac-も)。#305）。
  - **戻り値（成功しても `false`）では成否が判別できません。** 呼び出しの後に `GetOpenFilesList` を読み取り、対象の図面が
    残っていれば（`document` と完全に一致するパスが残っていれば）`internal` で失敗し、`detail` に `{"reason":"not_closed"}` を付与します。
    前面にできなければ、`save` と同じく閉じずに前面を戻し、`internal`（`reason` なし）で失敗します（利用者の別の図面を
    変更を破棄して閉じないため）。
  - **`close` も `save` も、呼び出しの中で完了してから戻ります**（大きな図面でも。戻った直後の `GetOpenFilesList` は
    最終の状態で、保存したファイルも書き込みが完了している。[Findings「大きな図面でも、呼び出しの中で終わる」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#大きな図面でも呼び出しの中で終わる290macwindows-は下の節実務の図面は測っていない)・
    [SDK リファレンス #290](https://github.com/min-nano/vectorworks-developer-sdk-reference/issues/290)）。そのため、戻った直後の一覧で成否を判定します。
    - **処理中は何も応答しません**（`busy` も返せない）。ダイアログが表示されない限りタイマーは再入しないので、mac でも
      Windows でも受付処理の入れ子は発生せず、要求はスプールに残ります。
    - **描画した後の大きな図面は、閉じるのに秒単位の時間を要します**（描画の前は 1 秒未満。所要時間は [Findings「Windows と、「閉じる」で確認が出る図面」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#windows-と閉じるで確認が出る図面305mac-も)）。
      実務の図面（参照・レンダリングしたビューポートなど）は計測していないので、長時間を要する前提で使用します。
    - **呼び出し元の待機の上限を超えても、プラグインは処理を継続して図面を閉じ・保存します。** 呼び出し元は待機しきれずに終了する
      （失敗とは限らない）ので、`documents` で確認します。
    - **Windows では呼び出しが数秒を超えると、Vectorworks が「応答なし」と表示されます。** 図面は破損していないので、失敗と
      解釈しません。
  - **最後の図面を閉じたら（閉じた後の一覧が空なら）、内部に残った図面を後処理します**
    （[閉じた図面の後処理](#閉じた図面の後処理)）。後処理が完了しなくても、指定した図面は閉じたので失敗にせず、結果に
    `"closed_documents_remain":true` を追加して通知します（`{"closed":true,"closed_documents_remain":true}`。後処理が完了した場合・
    後処理が不要だった場合は記載しない）。呼び出し元は、利用者がメニューで終了する前に `quit` で終了するか、人に通知します
    （`quit` は終了を要求する前に再度後処理を行い、完了しなければ拒否する）。
  - 閉じた後に前面になるのは、最後に開いた図面です（mac も Windows も）。`close` の前の前面の図面が残っていれば、
    その図面へ戻します（カレントレイヤも戻る。前面を閉じた場合は戻せない。[Findings「Windows と、「閉じる」で確認が出る図面」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#windows-と閉じるで確認が出る図面305mac-も)）。

## 閉じた図面の後処理

`CloseDocument()` は、先に開いた図面を後に開いた図面が開いている間に閉じると、閉じた図面を Vectorworks の内部に
残します（以下「残存図面」。[Findings「閉じた図面が残り、終了で保存の確認が出る」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#閉じた図面が残り終了で保存の確認が出る321323macwindows)。
[SDK リファレンス #321](https://github.com/min-nano/vectorworks-developer-sdk-reference/issues/321)）。残存図面は `GetOpenFilesList` に出現せず（`documents` も空）、一覧が空になった
後の終了（`quit` も、利用者のメニューの「終了」も）で、最上位に残った図面が「変更あり」（無題なら変更が無くても）なら
保存の確認が表示され、人が応答するまで停止します。`close` と `quit` は、これを次のように後処理します。

- **判別方法と後処理の方法。** 一覧が空なのに `GetActiveDocument` が真なら残存しています。`GetActiveDocument` が偽になるまで
  `CloseDocument()` で 1 枚ずつ削除します（確認は表示されません。残存図面は `close` が変更を破棄すると指定されて閉じたものなので、
  変更を破棄します）。回数の上限は 64 回です。
- **`close` は、最後の図面を閉じた場合（閉じた後の一覧が空の場合）に後処理を行います**（利用者がメニューで終了しても
  確認が表示されないように）。後処理が完了しなければ、成功のまま結果で通知します（[`close`](#図面を操作するツールdocumentssaveclose)）。
- **`quit` は、終了を要求する前に後処理を行います。** `close` 側の後処理が及ばない経路への備えです（他のプラグインやスクリプトの
  `CloseDocument()` が最後の図面を閉じた・`close` の後処理が上限で停止した、など）。これを除くと、`quit` が
  `{"quitting":true}` を返した後に不可視の図面の保存の確認が表示され、人が応答するまで Vectorworks が停止します。残存
  図面が無ければ `GetActiveDocument` を 1 回呼び出すのみです。後処理が完了しなければ拒否します（[`quit`](#quit)）。
- **図面が開いている間は後処理を行いません**（`CloseDocument()` は開いている図面を閉じてしまう）。他の図面が開いている間に
  `close` した図面は、最後の図面が閉じるまで内部に残ります。最後の図面を `close` 以外（利用者の UI・他のプラグイン）で
  閉じた場合は、プラグインは後処理を行いません（自発的に動作しない。CLAUDE.md の 5）。残存していても、`quit` で終了すれば `quit` が
  後処理を行います。最後の図面を利用者が UI で閉じると、残存図面も消滅します（Windows（Vectorworks 2025）。mac は推定。同じ節）。
- **閉じる順の工夫（後に開いたものから閉じる）では回避しません。** 残存するか否かを決める図面の並びは SDK から読み取れないためです。
- **残存図面がある状態で `SaveActiveDocumentPath` を呼び出すと Vectorworks が異常終了します**（同じ節）。`save` は一覧が空なら
  `no_document` で拒否し、保存を呼び出さないので該当しません。
- **Windows も同様に後処理を行います**（Vectorworks 2025 の Windows でも図面が残存し、この後処理で確認が表示されなくなる。同じ節。
  Vectorworks 2026 の Windows は計測していない。[#323](https://github.com/min-nano/vectorworks-developer-sdk-reference/issues/323)）。

## 図面を開く・前面にするツール（`open`・`activate`）

閉じている図面を開く `open` と、開いている図面を前面にする `activate` です。前面の図面は、読み取りツール（`layers` など）が
読み取る図面で、利用者が画面で見ている図面です。図面を指定するツール（`save`・`close`・`export_pdf`・`run_script`）は
前面に依存しないので、それらのために `activate` を呼び出す必要はありません。使用する SDK 呼び出しは SDK リファレンスで確認済みです
（[Findings「Documents」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md)。
[SDK の調査 3](../sdk-research.md)）。いずれも種類は `app` で（図面の内容は変更しない）、undo の記録を開きません
（[Findings「文書を開く・切り替える操作は undo イベントを開かない」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#文書を開く切り替える操作は-undo-イベントを開かない開いているイベントも壊さない)）。

```sh
vw2026 call --session "$S" open '{"path":"/Users/me/plan.vwx"}'
# {"name":"plan.vwx","path":"/Users/me/plan.vwx","untitled":false,"ref":2,"active":true}
# テンプレート（.sta）からは無題の図面が開く
vw2026 call --session "$S" open '{"path":"/Users/me/template.sta"}'
# {"name":"名称未設定 2","path":"/Applications/Vectorworks 2026/名称未設定 2","untitled":true,"ref":9,"active":true}
vw2026 call --session "$S" activate '{"document":"/Users/me/plan.vwx"}'
# {"document":"/Users/me/plan.vwx"}
```

### `open`

`path` の図面を開き、前面にします（`OpenDocumentPath(path, false)`。前面は戻しません）。`path` を省略すると、空の無題の図面を
開きます（`OpenDocumentPath(nullptr, false)`。テンプレートの資源（図面ラベルのスタイルなど）を持たない。
[Findings「調査の作法」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Investigation%20Techniques.md)）。

- **結果は開いた図面の項目です**（`documents` の項目と同じ `name`・`path`・`untitled`・`ref`・`active`）。開いた後の `GetOpenFilesList` に
  新たに現れた図面で、`path` を `save`・`close`・`run_script` などの `document` に渡します。`path` は引数の `path` と同じとは
  限りません（下記）。
- **`.sta` を渡すと、そのファイルではなく、それを元にした無題の図面が開きます**（`untitled` が真。内容はテンプレートを引き継ぐ。
  [Findings「`.sta` を渡すとテンプレートとして扱われる」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#sta-を渡すとテンプレートとして扱われる無題の新規文書が開く)）。
  図面を作成する場合は、テンプレートから開いて作図し、`save` で新しいパスへ保存します。
- **古い版・読み取り専用・他の Vectorworks が使用中のファイルは、確認なしに元のファイルに結び付かないコピーとして開きます**
  （`untitled` が真。`path` は「アプリケーションのフォルダ＋名前」。[`documents` の `untitled`](#図面を操作するツールdocumentssaveclose)）。
  元のファイルは変更されません。
- **`path` の検証**（開く前に、次の順に検証します）:
  1. 形式（`invalid_args`）: `save` の `to` と同じ規則（[保存先の検証「`to` の形式」](save-target.md#to-の形式)）で、拡張子は `.vwx` か `.sta`
     （大文字と小文字を区別しない）。
  2. 実在（`invalid_args`）: ファイルが無い・フォルダである（リンクは参照先で判定する。参照先の無いリンクは「無い」）。OS の
     呼び出しが「無い」以外の理由で失敗したら `internal`（`{"reason":"path_check_failed","os_error":<OS のエラーの番号>}`）。
  3. `already_open`（`internal`）: `path` が開いている図面のパスと一致する（`save` の `to_is_open` と同じ比較。NFC に正規化し、
     大文字と小文字を区別しない）か、同じファイルを指す（リンク・Windows の短い名前など。mac はデバイスと i ノードの番号、
     Windows はボリュームのシリアル番号と 128 ビットのファイルの ID で判定する。ID を返さない共有の
     ファイルは文字列の比較のみ）。`detail` は `{"reason":"already_open","document":<一致した図面のパス>}` で、`document` を
     `activate` に渡せば前面にできます。開いている図面のファイルを同じ文字列で渡すと Vectorworks は開かずに拒否しますが、
     大文字と小文字などが異なる文字列で渡すと、確認なしにコピーとして開くため、比較して拒否します
     （[Findings「既に開いているファイルは、もう一度は開けない」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#既に開いているファイルはもう一度は開けない)）。
     文字列が一致しない場合は、開いている図面のファイルも OS に問い合わせるので、到達できないネットワークの共有にある図面が
     開いていると、その問い合わせが OS の時間切れまで戻らず、その間 Vectorworks は応答しません（`open` の待機の上限を
     過ぎうる。その図面を閉じれば解消する）。コピーとして開いた図面（`untitled` が真）は元のファイルとパスが異なるので、
     一致しません（同じファイルを再度 `open` すると、別のコピーが開く）。
  4. `too_many_documents`（`internal`。Windows のみ）: 図面が 8 枚開いている（`{"reason":"too_many_documents","limit":8}`）。
     Windows の Vectorworks は 9 枚目を開くと、`OpenDocumentPath(..., false)` でも OK のみの警告を表示して停止するためです
     （[Findings「開いていられる図面は 8 枚まで」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#開いていられる図面は-8-枚まで9-枚目はダイアログで止まりopendocumentpathnullptr-は-true-を返す)）。
     `path` を省略した場合も検証します。mac の上限は計測されていないので、mac では検証しません。
- **開いたか否かは、戻り値ではなく、開いた後の一覧で判定します。** 開く前に無かった図面が一覧に無ければ `internal` で失敗し、
  `detail` に `{"reason":"not_opened","open_returned":<OpenDocumentPath の戻り値>}` を付与します（開けないのに `true` を返す
  場面がある。同上）。Vectorworks が読み取れないファイル（壊れたファイル・Windows のファイルのシンボリックリンクなど）は、
  ダイアログを表示せずに `false` を返します（[Findings「リンクを指す図面・削除を拒む ACE の上書き保存（Windows）」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#リンクを指す図面削除を拒む-ace-の上書き保存windows298)）。
  mac のファイルのシンボリックリンクは、リンクの先のパスで開きます（[同「（mac）」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#リンクを指す図面の上書き保存mac298)）。
- **開いた後、最初の描画が完了するまで、Vectorworks は次の要求に応答しません**（`open` 自身は開いた直後に応答する）。大きな図面では
  数十秒以上を要し、上限はありません（[Findings「大きな図面でも、呼び出しの中で終わる」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#大きな図面でも呼び出しの中で終わる290macwindows-は下の節実務の図面は測っていない)・
  [通信規則「予約ツール」](../protocol.md#予約ツール)）。`open` の次の呼び出しには長い `--timeout` を付け、待機の上限を過ぎても
  失敗と解釈しません（終了コード 3 は実行されていない。再度呼び出す）。
- **開く途中に Vectorworks 自身がダイアログを表示することがあります**（テンプレートが使用するフォントが無い場合のフォントの置き換えなど）。
  表示されている間は人が応答するまで戻りません（[`save` の `VW Backup` の警告](#図面を操作するツールdocumentssaveclose)と同じ）。
  設定で抑止できるものは[推奨設定](../recommended-settings.md)にあります。
- **開いた図面は、残す場合は `save` で新しいパスへ保存してから `close` します。** `OpenDocumentPath` で開いた図面は、何もしなくても
  「変更あり」になります（`close` は確認を表示せずに閉じる。[Findings「「閉じる」」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Documents.md#閉じるdomenunameclose-0保存した直後なら確認なしに閉じる確認の有無は保存済みかでは決まらない)）。

### `activate`

`document`（`documents` の `path`）の図面を前面にします（`SwitchToOpenFile`。前面は戻しません）。カレントレイヤは、その図面の
カレントレイヤになります。

- 検証の順と失敗は `save`・`close` の `document`・`ref` と同じです（図面が無ければ `no_document`、一致する図面が無ければ `invalid_args`、
  2 枚以上ならば `document_ambiguous`。`ref` を渡せば重複しない）。
- 既に前面ならば、切り替えずに成功します。
- `SwitchToOpenFile` の戻り値のみを信頼せず、切り替えた後の一覧で前面になったことを確認し、前面にならなければ `internal`
  （`reason` なし）で失敗します。
- **利用者が前面に開いている図面も切り替わります**（呼び出し元が指定した操作なので許容する。CLAUDE.md の 5）。

## `export_pdf`

シートレイヤを PDF に書き出すツールです。利用者が GUI のパブリッシュで作成する PDF を CLI からも作成し、仕上がりを
確認できるようにします。使用する SDK 呼び出しは SDK リファレンスで確認済みです
（[Findings「PDF Export」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/PDF%20Export.md)。mac の Vectorworks 2026 と、
Windows の Vectorworks 2025・2026。[SDK リファレンス #332](https://github.com/min-nano/vectorworks-developer-sdk-reference/issues/332)・
[#334](https://github.com/min-nano/vectorworks-developer-sdk-reference/issues/334)）。mac と Windows の両方に登録します。2025 のプラグインにも
同一のソースで含まれます（[版](editions.md)。mac の 2025 の挙動は実機での確認で検証する）。

| ツール | 種類 | 引数 | 結果 |
| --- | --- | --- | --- |
| `export_pdf` | app | `document`（必須）・`sheets`（必須）・`to`（必須） | `{"document","path","pages"}` |

```json
{"document":"/Users/me/plan.vwx","path":"/Users/me/tmp/plan.pdf","pages":2}
```

- **同一の計算機・同一の設定であれば、GUI のパブリッシュ・「PDF の取り出し」と画素単位で同一の PDF になります**
  （[Findings「PDF Export」の結論](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/PDF%20Export.md#結論)）。
  パブリッシュのセットは SDK から作成できないため使用せず、書き出すシートは呼び出し元が `sheets` で決定します。
- 種類は `app` です（ファイルに書き込み、前面の図面を一時的に切り替える。[ブリッジ「ツールの一覧」](bridge.md#ツールの一覧)）。書き出しに
  伴う下記のシートの内容の更新は取り消しの対象にならないため、[通信規則「予約ツール」](../protocol.md#予約ツール)の `kind` の定義により、
  図面の内容の変更に含めません。やり直しの履歴の消去と、保存が必要な状態になることも同様です。
- **`document`**・**`ref`** は `save`・`close` と同じです（`documents` の `path` と完全に一致する図面。存在しなければ `invalid_args`、
  2 枚以上ならば `document_ambiguous`。`ref` を渡せば重複しない。[図面を操作するツール](#図面を操作するツールdocumentssaveclose)）。
- **`sheets`** はシートレイヤの名前の配列であり、**この順に 1 枚 1 頁で並びます**。`layers` の `kind` が `sheet` の `name` を渡します。
  1 つ以上の要素が必要です（空の配列は `invalid_args`）。同じ名前を 2 度渡すと 2 頁になります（重複は拒否しない）。
  - **書き出す前に全ての名前を検証し、指定した図面のシートレイヤの名前と完全に一致しないもの（デザインレイヤの名前・
    空の名前・大文字と小文字のみが異なる名前を含む）が 1 つでもあれば、何も書き出さずに `invalid_args` で拒否します。**
    存在しない名前を渡すと `ExportPDFPages` が失敗し、頁の欠落した PDF が残るためです（空の名前は現在のレイヤを書き出す。
    [Findings「失敗の見え方」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/PDF%20Export.md#失敗の見え方)）。
  - 名前が一致するレイヤ（デザインレイヤを含む）が 2 枚以上あれば、何も書き出さずに `internal`（`layer_ambiguous`）で拒否します
    （`ExportPDFPages` は名前でシートを指定するため、いずれが書き出されるかを定められない。読み取りツールの `layer` と同じ扱い）。
- **`to`** は書き出す先の新しいパスであり、`save` と同じ規則で形式と状態を検証します（[保存先の検証](save-target.md)）。
  相違点は次の通りです。
  - 拡張子は `.pdf` です（大文字と小文字を区別しない）。
  - 状態は `file_exists` → `parent_missing` の順に検証し（検証できなければ `to_check_failed`）、`to_is_open` は返しません
    （開いている図面は `.vwx` であるため、`.pdf` の `to` と一致しない）。
  - **既存のファイルは拒否します**（`file_exists`）。Vectorworks は同じパスの PDF を確認なしに上書きするため、
    プラグインが利用者のファイルを置き換えないようにします（CLAUDE.md の 9）。書き直す場合は、呼び出し元が先にファイルを削除するか、
    新しい `to` を渡します。検証は書き出す直前に 1 度のみ行うため、検証から書き出しまでの間に他のプログラムが `to` に作成した
    ファイルは置き換えられます。
  - **出力先のフォルダが存在しなければ `parent_missing` で拒否します。** この場合、Vectorworks はいずれの呼び出しも成功を返したまま
    ファイルを作成しないためです。
- **結果の `path`** は `to` をそのまま返します（PDF は図面ではないため、一覧から読み直さない）。**`pages`** は書き出した頁の数であり、
  `sheets` の要素の数です（範囲を「全体を 1 頁」とするため、シート 1 枚が 1 頁になる。PDF を読み直して数えてはいない）。
- **書き出す間のみ、利用者の PDF の書き出しの設定を 2 つ変更し、書き終えたら（失敗した場合も）元に戻します**
  （[Findings「設定」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/PDF%20Export.md#設定sexportpdfoptions)）。
  - 「PDF を開く」（`fOpenInViewer`）を無効にします。保存される設定であり、既定値が起動ごとに変化するためです（有効であれば、書き出す度に
    PDF の閲覧ソフトが前面に表示される）。
  - 範囲を「全体を 1 頁」（`eWholeAreaAsOnePage`。既定値）とします。シートを用紙の大きさの頁にするためです（「現在のビュー」では
    画面の大きさの頁になる）。
  - 他の設定（解像度・PDF/A・書体の埋め込み・ビューポートの更新など）は利用者の設定のままです。設定を変更する引数は設けません。
  - 元に戻せなかった場合（`SetOptions` が 0 以外を返した場合）は、書き出しの成否に関わらず `internal`（`reason` なし）で失敗し、
    `error` に戻せなかったことを記述します。PDF は書き出されている場合があります。設定は GUI の「PDF の取り出し」のダイアログで確認します。
- **ダイアログは表示しません。現在のレイヤも変化しません。** Windows の Vectorworks 2025 では書き出したシートが現在のレイヤになるため、
  書き出す前の現在のレイヤを覚えて、書き終えたら（失敗した場合も）戻します（[Findings「Windows（VW 2025）での違い」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/PDF%20Export.md#windowsvw-2025での違い)。
  GPU の無い仮想環境では、書き出しでシートレイヤになったまま前面の図面を切り替えると Vectorworks が異常終了したため、前面を戻す前に戻す）。
  戻す操作は書き出しの undo イベントの中で行います（2025 の実機で、書き出しの直後の取り消しが書き出しの前の操作を戻し、現在のレイヤが
  動かないことを確認した）。但し、書き出しの際に作り直すプラグインオブジェクト（下記）が
  「オブジェクトの設定」のダイアログを表示しないことは、SDK リファレンスの調査の条件（`DefineCustomObject` で設定を定めた種類）でのみ
  確認しています（定めずに作成した種類は、`ResetObject` でダイアログを表示した。
  [Findings「図面の中身の更新」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/PDF%20Export.md#図面の中身の更新)）。
- **利用者の設定に従い、書き出すシートの内容を書き出しの中で更新します**（GUI の「PDF の取り出し」・パブリッシュと同じ。
  [Findings「図面の中身の更新」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/PDF%20Export.md#図面の中身の更新)。
  [SDK リファレンス #352](https://github.com/min-nano/vectorworks-developer-sdk-reference/issues/352)）。
  - 「ビューポートを更新」「ワークシートを再計算」「プラグインオブジェクトをリセット」（いずれも既定で有効）が有効であれば、古いビューポートを
    描き直し、ワークシートを再計算し、書き出すシートの上の「書き出し前にリセットする」プラグインオブジェクト（図面ラベル・図枠・データタグ）を
    作り直します。無効にすると図面は変化しませんが、PDF には最後に更新した時点の内容が出力されます。GUI と同じ PDF にするため、
    これらの設定は変更しません。
  - **この更新は取り消しの対象になりません**（取り消しの段階にならず、取り消しても戻らない。GUI も同様）。下記の undo イベントの破棄に
    よって取り消せなくなる変更はありません。
  - **書き出しの後、図面は保存が必要な状態（mac はウインドウの編集済みの印。Windows の 2026 には印が無い）になります。** ビューポートが古くない場合も同様です（どの呼び出しで
    この状態になるかは SDK リファレンスでも切り分けていない）。保存が必要であれば、呼び出し元が `save` で保存します。`close` は保存の確認を
    表示せずに閉じます。
- **取り消しの履歴に段階を残しません。** `ExportPDFPages` は、現在のレイヤと異なるシートを書き出す度に「画面移動」の段階を取り消しの
  履歴に積むため（取り消すと、現在のレイヤが書き出したシートを逆順にたどる）、書き出しを自身の undo イベントで囲み、
  `EndAndRemoveUndoEvent` で破棄します（[Findings「取り消しの履歴」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/PDF%20Export.md#取り消しの履歴)）。
  - 書き出しより前の取り消しの履歴は残ります。**やり直しの履歴は消去されます**（書き出しそのものによるもので、囲み方に依らない。
    残す手段は SDK リファレンスでも見つかっていない）。
  - **書き出す時点で図面に undo イベントが開いていれば、何も書き出さずに `internal` で失敗し、`detail` に
    `{"reason":"undo_event_open"}` を付与します。** そのイベントは他の処理のものであり、破棄すると他の処理の記録が失われるためです
    （囲まずに書き出すと段階が残る）。検証の順序は `to` の状態の後です。前面は戻ります。呼び出し元は、時間を置いて呼び出し直します。
- **指定した図面を前面にしてから、シートレイヤの名前と `to` の状態を検証して書き出し、成否に関わらず（例外を送出した場合も）前面を
  元に戻します**（前面でない図面のシートは書き出せない。シートレイヤの名前も前面の図面からのみ読み取れる）。手順は `save` と同じであり、
  前面にできなければ何もせずに `internal`（`reason` なし）で失敗します。`save` と異なり、`to` の状態は前面を切り替えた後に検証します
  （[共通の規則](#共通の規則)の検証の順序の 3（`sheets`）を 4（`to` の状態）より先にするため）。いずれで拒否しても前面は戻ります。
- **書き出しの失敗は `internal` であり、`detail` に `{"reason":"export_failed","step":<段階>}` を付与します。**
  `vcom_error` は SDK の戻り値（`VCOMError`）であり、値ごとの意味は SDK に記述されていないため、そのまま記載します。
  - `open`: `OpenPDFDocument` が 0 以外を返した（書き込めないフォルダなど）。`vcom_error` を付与する。ファイルは作成されません。
    GPU の無い Windows の仮想環境の Vectorworks 2025 では、書き込めないフォルダでも 0 が返ったので、その場合は `file` で失敗します
    （[Findings「Windows（VW 2025）での違い」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/PDF%20Export.md#windowsvw-2025での違い)）。
  - `page`: `ExportPDFPages` が 0 以外を返した。`sheet`（失敗したシートの名前）と `vcom_error` を付与する。残りのシートは
    書き出さずに PDF を閉じます。閉じることにも失敗した場合は、`ClosePDFDocument` の戻り値を `close_vcom_error` に付与します。**`to` に書き込みの途中の PDF が残る場合があり、プラグインは削除しません**（CLAUDE.md の 9）。
    名前は事前に検証しているため、通常は発生しません。
  - `close`: `ClosePDFDocument` が 0 以外を返した。`vcom_error` を付与する。
  - `file`: 全ての呼び出しが成功を返したにも関わらず、`to` にファイルが存在しない（ファイルでないものが存在する場合も）。戻り値のみでは
    成否を判定できないため、書き終えた後に確認します。問い合わせが「存在しない」以外の理由で失敗した場合は `os_error` を付与します。
- **ツールが戻った時点で、PDF の書き込みは完了しています**（`ClosePDFDocument` から戻った時点で完了する）。
- **時間を要します。** 起動後の最初の書き出しは小さなシートでも時間を要し、シートの枚数に応じて長くなります
  （[Findings「出力」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/PDF%20Export.md#出力)）。
  多くのシートを書き出す場合は、`vw2026 call` に長い `--timeout` を指定します（既定は 30 秒）。上限を超えても、プラグインは
  書き出しを継続します（`save` と同じ）。
- **埋め込む書体は、Vectorworks が動作する計算機にインストールされている書体で決まります。** 書体によっては、描画される文字は正しいものの、PDF の
  検索・コピーで文字化けが発生します（PDF の文字の対応表が欠落している。GUI の「PDF の取り出し」・パブリッシュも同様。
  [Findings「出力」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/PDF%20Export.md#出力)）。プラグインからは変更できません。

## 一般注記（`general_notes`・`set_general_notes`）

Vectorworks の「一般注記」（番号付きの注記のリストを描画するプラグインオブジェクト）を読み取り、作成・変更するツールです。
注記の本文の保存場所と書き込みの方法は [Findings「General Notes」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/General%20Notes.md) にあります。

```bash
# 前面の図面の一般注記を読み取る（占有は不要）
vw2026 call general_notes
# {"general_notes":[{"uuid":"…","layer":"S-01","container":"layer","x":0,"y":0,"title":"一般注記","notes":[{"text":"…","description":"…","database":false}],…}],"count":1}

# 本文の全体を置き換える（この順に番号が付く）
vw2026 call set_general_notes '{"document":"/Users/me/plan.vwx","uuid":"…","notes":["コンクリートは Fc24 とする。","鉄筋は SD295 とする。"]}'

# シートレイヤ S-01 に作成する
vw2026 call set_general_notes '{"document":"/Users/me/plan.vwx","layer":"S-01","x":20,"y":280,"width":180,"title":"構造一般注記","title_size":5,"text_size":3,"notes":["…"]}'
```

### 結果の項目

`general_notes` は前面の図面の一般注記を全て返します（グループ・シンボル定義・ビューポートの注釈の中のものを含む）。
シンボル定義の中のものは、図面に配置されている数に依らず（未配置でも）1 回のみ返します。
`set_general_notes` は `document` と、変更後に読み戻した同じ項目を返します。

| フィールド | 値 |
| --- | --- |
| `uuid` | 識別子。本文を変更しても、保存して開き直しても変化しない |
| `layer` | 置かれているレイヤの名前。シンボル定義・ビューポートの注釈の中のものは `null` |
| `container` | `layer`（レイヤの直下）・`group`（グループなどの中）・`symbol`（シンボル定義の中）・`annotation`（ビューポートの注釈の中） |
| `x`・`y` | 挿入点（図面の単位）。シンボル定義の中のものは定義の中の座標 |
| `title` | タイトル |
| `notes` | 注記の配列（番号の順）。`text`（本文。改行は `\n`）・`description`（`display` が `DescrFromDB` を含む場合に表示される説明）・`database`（注釈データベースに連動しているか） |
| `display` | 番号の表示形式（下記の引数と同じ値） |
| `prefix`・`suffix` | 番号の前後に付ける文字列 |
| `alignment` | 本文の位置揃え。作成した直後は `Auto` |
| `columns`・`width`・`indent` | 段の数・1 段の幅・番号から本文までの幅（幅は図面の単位） |
| `title_size`・`text_size` | 文字の、用紙の上での大きさ（mm）。`layer` が `null` のものは `null` |
| `not_applied` | `set_general_notes` のみ。読み戻した値が指定と一致しなかった引数の名前の配列（全て一致すれば含めない） |

### `set_general_notes` の引数

- **`uuid` を渡すと既存の一般注記を変更し、`layer` を渡すと新たに作成します。** 両方・いずれも無い場合は `invalid_args` です。
  作成する場合は `x`・`y`・`width`・`notes` が必須です。幅を必須とするのは、Vectorworks の既定の幅では文字がほとんど入らないためです。
  作成の後、現在のレイヤは元に戻します。`layer` は既存のレイヤの名前と完全に一致する必要があります（レイヤは作成しない）。
- **省略した項目は変更しません。** 指定できるのは `title`・`notes`・`display`・`prefix`・`suffix`・`alignment`・`columns`（1〜4）・
  `width`・`indent`・`title_size`・`text_size` で、その他の設定（書体など）は `run_script` で変更します。
- **幅と文字の大きさは基準が異なります。** `x`・`y`・`width`・`indent` は図面の単位の実寸、`title_size`・`text_size` は用紙の上の
  mm です。縮尺 1:100・単位 mm のレイヤで、用紙の上の幅を 180 mm とする場合は `width` に 18000 を渡します。文字に対して狭過ぎる
  幅と、番号の幅に満たないインデントは Vectorworks が広げ、`not_applied` に `width`・`indent` が含まれます。
- 作成する場合は `title_size`・`text_size` の両方を渡すことを推奨します。省略した方は Vectorworks の既定の大きさ（シートレイヤでは
  用紙の上で約 200 mm になることがある）のままになります。
- **`notes` は本文の全体を置き換えます。** 追加・削除・並べ替えは、`general_notes` で読み取った本文を編集して渡します。空の配列は
  全て削除します。空の文字列は、描画されず番号も付かないため拒否します。
- 本文が既存の注記と一致するものは、説明と注釈データベースとの連動を引き継ぎます。本文を変更した注記は連動しない注記になり、
  注釈データベースのファイルは変更しません。
- `display` は `Numbers`・`NumbersWithoutDot`・`NumbersPreSuf`・`NumbersPreSufWithoutDot`・`Letters`・`LettersWithoutDot`・
  `LettersPreSuf`・`LettersPreSufWithoutDot`・`DescrFromDB`・`DescrFromDBWithoutDot`、`alignment` は `Left`・`Center`・`Right`・
  `Justify` です。`prefix`・`suffix` は `display` が `PreSuf` を含む場合のみ表示されます。
- `title_size`・`text_size` は、シンボル定義・ビューポートの注釈の中の一般注記には指定できません（`invalid_args`）。

### 実行の方法と失敗

- 図面には、プラグインに内蔵した固定の Python（`src/core/GeneralNotes.cpp`）を `run_script` と同じエンジンで実行して作用します。
  本文などの書き込み・幅とインデントの書き込み・読み戻しを、この順に別々の実行で行います（幅とインデントは、作成と同じ実行で
  書き込むと別の値になるため）。
- 全ての変更は 1 つの undo の記録（`vw2026: set_general_notes`）に含まれ、取り消し 1 回で戻ります。
- 前面の切り替えと `document`・`ref` の扱いは `run_script` と同じです。
- `uuid`・`layer` に一致するものが無ければ `invalid_args`、`layer` に一致するレイヤが 2 枚以上あるか、作成時に現在のレイヤと同じ名前のレイヤが他にもあれば（元のレイヤに戻せないため）`internal`（`layer_ambiguous`）、作成する先・変更する対象が参照で取り込まれたレイヤ（`layers` の `referenced`）にあれば `internal`（`layer_referenced`）、変更する対象が参照で取り込まれたシンボル定義の中にあれば `internal`（`symbol_referenced`）、一般注記か、注記を格納するグループを作成できなければ `internal`（`not_created`）、内蔵の Python が例外で
  停止すれば `internal`（`script_error`）、実行できなければ `internal`（`script_not_run`）で失敗します。途中で失敗した場合、
  それまでの変更は残ります（取り消し 1 回で戻る）。

## スクリプトの実行（`run_script`）

呼び出し元が記述した任意の Python を、指定した図面で実行するツールです。図面を変更する操作をツールごとに設ける代わりに、
呼び出し元（エージェントなど）がスクリプトを記述して実行し、失敗の種類・行番号・理由を読み取って修正する、という往復を
CLI のみで行えるようにします（[#171](https://github.com/min-nano/vectorworks-plugin-command-line-interface/issues/171)）。
使用する SDK 呼び出しと Python の振る舞いは SDK リファレンスで確認済みです（[Findings「Script Execution」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Script%20Execution.md)。
Vectorworks 2026 / mac・Windows。[SDK リファレンス #350](https://github.com/min-nano/vectorworks-developer-sdk-reference/issues/350)）。

| ツール | 種類 | 引数 | 結果 |
| --- | --- | --- | --- |
| `run_script` | write | `document`（必須。`documents` の `path`）・`ref`（`documents` の `ref`。`save`・`close` と同じ）・`source`（必須。Python のソース） | `{"document","stdout","stderr"}`（`vs.*` が失敗すれば `vs_errors`、Error Output が更新されれば `error_output` も） |

```json
{"document":"/Users/me/plan.vwx","stdout":"1\n","stderr":""}
{"document":"/Users/me/plan.vwx","stdout":"","stderr":"","vs_errors":[{"line":3,"function":"HMove","count":1}],"error_output":"…Handle variable is NIL.…"}
```

上は `import vs\nvs.Rect(0, 0, 100, 100)\nprint(vs.NumObj(vs.ActLayer()))` の結果、下は `vs.*` に NIL のハンドルを渡した
スクリプトの結果です（`error_output` の内容は Vectorworks が書き込んだもので、書式は Vectorworks に依存します）。
作図のスクリプトの書き方（失敗の確認・読み戻し・実例）は[作図のスクリプト](drawing-scripts.md)にあります。

`vw2026` からは、セッションによって占有した状態で次のように呼び出します（[README「図面を開く・保存する・閉じると Vectorworks の終了」](../../README.md#図面を開く保存する閉じると-vectorworks-の終了)）。

```bash
# documents が返した path の図面で実行する（vs.* が作用するのはその図面）
vw2026 call run_script '{"document":"/Users/me/plan.vwx","source":"import vs\nvs.Rect(0, 0, 100, 100)\nprint(vs.NumObj(vs.ActLayer()))"}'
# {"document":"/Users/me/plan.vwx","stdout":"1\n","stderr":""}

# ファイルのスクリプトは、引数の JSON を標準入力から渡す（"-"）
jq -n --arg document /Users/me/plan.vwx --rawfile source script.py '{document: $document, source: $source}' | vw2026 call run_script -
# {"document":"/Users/me/plan.vwx","stdout":"…","stderr":""}

# スクリプトが失敗すると、終了コード 21 で、種類・行番号・理由を返す
vw2026 call run_script '{"document":"/Users/me/plan.vwx","source":"import vs\nprint(x)"}'
# {"reason":"script_error","kind":"error","type":"NameError","message":"name 'x' is not defined","line":2,"traceback":"…","stdout":"","stderr":""}
```

- **受け付けるのは Python のみです。VectorScript は受け付けません**（利用者の判断。Python の `vs.*` で VectorScript と同じ
  機能を使用できる）。VectorScript は失敗の一部（構文エラー・存在しない手続き・配列の範囲外）でモーダルの「スクリプトエラー」の
  ダイアログを表示し、抑止する手段が無いためです（[Findings「結論」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Script%20Execution.md#結論)）。プラグインはダイアログを独自の判断では
  押しません（CLAUDE.md の 5）。
- **種類は `write` です**（占有の中でのみ呼び出せる）。スクリプトが何を変更するかを判別できないため、変更するものとして
  扱います（[設計「他のプラグインのツール」](../design.md#他のプラグインのツール)と同じ扱い）。
- **指定した図面を前面にしてから実行し、成否によらず（例外でも）前面を実行の前の図面へ戻します**（`save`・`close` と同じ手順。
  [図面を操作するツール](#図面を操作するツールdocumentssaveclose)）。`vs.*` が作用するのは SDK の前面の図面で、裏の図面には
  作用しないためです（[Findings「対象の図面」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Script%20Execution.md#対象の図面)。`vs.GetObject` も前面の図面の中のみを検索する）。前面に
  できなければ実行せずに `internal`（`reason` なし）で失敗します。検証の順序は[共通の規則](#共通の規則)の通りです
  （引数の形式 → `no_document` → `document` が実在しない・`document_ambiguous`）。
- **実行した変更は、取り消し 1 回で全て戻ります**（要求 1 件で undo 1 つ。[ブリッジ「ツールの一覧」](bridge.md#ツールの一覧)）。前面に
  した図面に undo の記録を開き（`SetUndoMethod(kUndoSwapObjects)` と `NameUndoEvent`。名前は `vw2026: run_script`（2025 では `vw2025: run_script`。
  [版](editions.md#名前と配置場所)）で、ステータスバーに「取り消し: vw2026: run_script」と表示される）、実行した後に記録が開いていれば `EndUndoEvent` で閉じてから前面を戻します。途中で
  例外になったスクリプトも、それまでに作成したものが 1 回で戻ります（[Findings「undo」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Script%20Execution.md#undo)）。スクリプトが取り消しを実行すると記録は既に閉じているため、開いている場合のみ
  閉じます（[Findings「Undo」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Undo.md)の
  「取り消しを実行すると、開きかけのイベントごと終わる」）。
  - **図面を変更しないスクリプト（`print` のみなど）は、取り消しの段を積みません。** 何も記録されなかった記録は Vectorworks が
    段として残さないためで、その後の取り消しは、利用者の直前の操作を戻します（メニューの何も変更しない操作と同じ。mac・Windows。
    [Findings「undo」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Script%20Execution.md#undo)。利用者の判断で、この振る舞いとする）。空の段を残す手段は設けません（[Findings「Undo」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Undo.md)の
    「空のイベントを残すと…図面が壊れる」）。呼び出し元は、変更しなかった `run_script` の後に取り消しを押すよう利用者に案内しません。
  - 既存の図形を変更するスクリプト（`vs.HMove`・`vs.SetName`・`vs.SetClass`・`vs.DelObject`・`vs.SetLW` など）も、取り消し 1 回で
    変更が戻ります（[Findings「undo」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Script%20Execution.md#undo)）。
- **出力。** `stdout`・`stderr` は、スクリプトが `sys.stdout`・`sys.stderr` に書き込んだ内容（`print` など）です。それぞれ
  1 MiB（UTF-8 の文字の境界）で切り詰め、切り詰めたら `stdout_truncated`・`stderr_truncated` を `true` で追加します
  （`error_output`・`traceback` も同じ）。`sys.stdin` は空で、`input()` は待機せずに `EOFError` になります。
  `vs.*` に型の合わない引数（ハンドルの代わりに整数など）を渡すと、Vectorworks は例外を送出せずに、その時点の呼び出しの履歴を
  `stderr` へ書き込みます。履歴の内、包みの枠（`File "<string>"` の `<module>`・`_vw_run`・`_vw_call` の行）は除き、利用者のソースの枠
  （`<script>`）から返します。末尾の `File "<string>", line 1, in <module>` は包みのものではない（Vectorworks の内部の枠と見込まれる）ため、
  そのまま返します（[#179](https://github.com/min-nano/vectorworks-plugin-command-line-interface/issues/179)）。

### 実行の方法

利用者のソースを**包み**（Python）に埋め込んで、`IPythonScriptEngine::ScriptContext_Begin` → `ScriptContext_RunEx` で実行し、
包みが出力する 1 行の JSON から結果を組み立てます（[Findings「呼び方: 包んで走らせる」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Script%20Execution.md#呼び方-包んで走らせる)）。包みは
`src/core/ScriptTools.cpp` にあり、無 SDK のテストで検証します。

- **ソースは base64 で埋め込みます。** `ScriptContext_AddVariable` は値の改行をエスケープしないので、ソースを渡せないためです
  （[Findings「`ScriptContext_AddVariable` は任意の文字列を渡せない」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Script%20Execution.md#scriptcontext_addvariable-は任意の文字列を渡せない)）。
- 包みはソースを `compile(source, '<script>', 'exec')` してから、新しいグローバル（`__name__` は `'__main__'`）で `exec` します。
  `SyntaxError`・`SystemExit`・それ以外の例外（`BaseException`）を捕捉し、`sys.stdout`・`sys.stderr` を差し替えて出力を集め、
  最後に結果を元の stdout へ書き出します。**`SystemExit` を必ず捕捉するのは、包まずに `sys.exit()` を呼び出すと Vectorworks が
  CPU 100% のまま停止するためです**（[Findings「【危険】包みの無い `sys.exit()`」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Script%20Execution.md#危険包みの無い-sysexit)）。
- **出力と traceback は `ScriptContext_Begin` に渡したロガーに届きます**（`RunEx` に渡したロガーには届かない。
  [Findings「ロガーと出力」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Script%20Execution.md#ロガーと出力)）。Python の失敗は、ダイアログを表示せず、戻り値も 0 のままです。
- 包みの結果の行が無い場合（Python を実行できなかった場合）は、`internal` で失敗し、`detail` に
  `{"reason":"script_not_run","begin":<ScriptContext_Begin の戻り値>,"run":<ScriptContext_RunEx の戻り値>,"stdout","stderr"}`
  （ロガーが受け取った出力そのもの）を付与します。
- **Python のグローバル変数は呼び出しの間で保持されません**（`__name__` は毎回 `'__main__'`）。インタプリタは同じものが使用され
  続けるので、`sys` に設定した属性は残ります（[Findings「呼び出しをまたぐ状態」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Script%20Execution.md#呼び出しをまたぐ状態)）。
  呼び出しの間で値を受け渡す場合は、呼び出し元が `source` に含めます。

### スクリプトの失敗

**構文エラー・捕捉されない例外・0 以外の終了コードの `sys.exit` は、`internal` で失敗し、`detail` に
`{"reason":"script_error","kind":…}` を付与します。** スクリプトが変更したものは失敗しても残ります（取り消し 1 回で戻る）。

| `kind` | 場面 | `detail` のその他のフィールド |
| --- | --- | --- |
| `syntax` | `compile` が失敗した（構文エラー。ソースの NUL は `ValueError`、複雑すぎて解析できないソースは `MemoryError`・`RecursionError` で、`line`・`offset` は `null`） | `type`（`SyntaxError` など）・`message`・`line`・`offset`（桁。1 から数える）・`stdout`・`stderr` |
| `error` | 実行中に例外が送出され、スクリプトが捕捉しなかった | `type`（例外の型の名前）・`message`（`str(例外)`）・`line`・`traceback`・`stdout`・`stderr` |
| `exit` | `sys.exit` が 0 以外の終了コードで呼び出された | `message`（`sys.exit` に文字列を渡した場合のその文字列。他は空）・`exit_code`・`stdout`・`stderr` |

```json
{"reason":"script_error","kind":"syntax","type":"SyntaxError","message":"expected ':'","line":2,"offset":5,"stdout":"","stderr":""}
{"reason":"script_error","kind":"error","type":"NameError","message":"name 'x' is not defined","line":3,"traceback":"Traceback (most recent call last):\n  File \"<script>\", line 3, in <module>\n    print(x)\nNameError: name 'x' is not defined\n","stdout":"","stderr":""}
```

- **`line` は利用者のソースの行（1 から数える）です。** `error` では、traceback の内の利用者のソースの最後の枠の行
  （関数の中で送出された例外も、利用者のソースの行）で、利用者のソースの枠が無ければ `null` です。`traceback` は利用者の
  ソースの枠から始め、包みの枠を含めません。
- **実行の中で発生した `SyntaxError`（`exec` や `import` の先）は `kind` が `error` です**（行がその別のソースのものであるため）。
- `sys.exit()`・`sys.exit(0)`・`sys.exit(None)` は成功です。終了コードは Python の規則（`None` は 0・整数はその値・それ以外は
  その文字列を `message` とし 1）で決定します。
- 文言（`error`）は `スクリプトが例外で停止しました（3 行目: NameError: name 'x' is not defined）` のように、行・型・本文を含めます。

### `vs.*` の失敗と `error_output`

**`vs.*` に誤った引数や NIL のハンドルを渡しても、Python の例外にならず、スクリプトは続行します**
（[Findings「`vs.*` の失敗は例外にならない」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Script%20Execution.md#vs-の失敗は例外にならない)）。理由は Vectorworks のユーザーフォルダの
Error Output（mac は `Error Output`、Windows は `ErrorOut.txt`。`IApplicationFolders::GetUserFolder` の直下）にのみ、行番号なしで
書き込まれます。

- **実行の前後で Error Output を読み取り、存在・更新時刻・内容のいずれかが変わっていれば、その内容を `error_output` で返します**
  （成功の結果にも、失敗の `detail` にも）。Error Output は成功では書き換わらず、以前の失敗の内容が残るためです
  （[Findings「VectorScript」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Script%20Execution.md#vectorscript)）。Error Output は実行の中の最初の失敗で空になり、
  失敗の文面は実行の終わりにまとめて書き込まれるので、`error_output` にはその実行の失敗が発生した順に全て並びます。
- 改行は LF にそろえます（Windows の `ErrorOut.txt` は CRLF）。

`error_output` には行番号が無いので、包みは **`vs` の各関数の前後で `vs.FndError()` を読み取り、失敗した呼び出しを `vs_errors` で
返します**（成功の結果にも、失敗の `detail` にも。失敗が無ければ含めない）。

```json
"vs_errors":[{"line":3,"function":"HMove","count":1},{"line":8,"function":"SetClass","count":3}]
```

- `line` は利用者のソースの行（関数の中・コールバックの中で失敗した場合はその行。利用者のソースから呼び出されていなければ `null`）、
  `function` は `vs` の関数の名前、`count` は同じ行と関数で失敗した回数です。最初に失敗した順に並びます。行と関数の組は
  100 件までで、超えたら `vs_errors_truncated` を `true` で追加します。
- **呼び出し元は、`vs_errors` か `error_output` が含まれていれば、作図は完了していないと判断します**（結果は成功で、終了コードは 0）。
  `error_output` の文面は 1 回の失敗で複数並ぶことがあるので、`vs_errors` と 1 件ずつは対応しません。
- **Vectorworks が失敗と見なさないものは、どちらにも含まれません**（存在しない欄への `vs.SetRField`・存在しないハッチの
  `vs.SetVectorFill` など。[作図のスクリプト「報告されない誤り」](drawing-scripts.md#報告されない誤り)）。
- 記録を通らずに失敗したもの（実行の前に `vs` を読み込んでいたモジュールの中の呼び出しなど）は、`line`・`function` が共に `null` です。
- 失敗を記録できない状態で実行した場合（`vs.FndError` が無いなど）は、`vs_errors_unavailable` を `true` で返します。この場合は
  `vs_errors` が無くても、失敗が無かったとは判断できません。
- スクリプトの実行の間、`vs` は各関数を包んだ代理です（`import vs`・`from vs import *` のいずれも。クラスと定数はそのまま）。
  スクリプト自身の `vs.FndError()` は、直前に読み取った後に失敗があれば真を返します。

### 制約

- **無限ループは中断できません。** SDK 呼び出しはメインスレッドからのみで（CLAUDE.md の 4）、受付処理は実行が戻るまで停止する
  ためです。呼び出し元の待機の上限を過ぎても、プラグインは実行を継続します（[通信規則「予約ツール」](../protocol.md#予約ツール)の
  「長く掛かるツール」）。Vectorworks を強制終了する他無く、未保存の変更は失われます。
- **スクリプト自身が表示するダイアログ（`vs.AlrtDialog` など）は、人が応答するまで戻りません。** プラグインは押しません
  （[#133](https://github.com/min-nano/vectorworks-plugin-command-line-interface/issues/133)）。
- **スクリプトが開始したスレッドが、実行の後に出力する・`vs.*` を呼び出す場合は扱いません。** SDK 呼び出しはメインスレッドからのみで
  （CLAUDE.md の 4）、実行の後の出力がどこに届くかは SDK リファレンスで確認していないためです（[#185](https://github.com/min-nano/vectorworks-plugin-command-line-interface/issues/185)）。
  スレッドは実行が戻る前に `join` します。
- **スクリプトが前面の図面を切り替える・閉じる・開く場合は扱いません。** undo の記録を閉じるのは実行の後の前面の図面で、
  前面を戻すのは実行の前の図面が残っている場合のみです。
- 実行の所要時間は、[Findings「Windows」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Script%20Execution.md#windows)を参照してください。
