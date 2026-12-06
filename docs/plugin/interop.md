# 他のプラグインのツール

他のプラグイン（**提供者**）が登録したプラグインライブラリルーチンを、このプラグインのツールと同じく
`vw2026 call` で呼び出す仕組みです。目的と決定の経緯は[設計「他のプラグインのツール」](../design.md#他のプラグインのツール)に
あります。本ページは、提供者が機能を公開する方法（**提供者の規約**）と、このプラグインがそれを呼び出す手順の真実です。

```bash
vw2026 install my-plugin@v1.2.0
# my-plugin の配布物に同梱された cli-tools.json が <Plug-Ins>/my-plugin/ に配置される
vw2026 tools
# {"protocol":7,"tools":[…,{"name":"my-plugin.import_ifc",…,"kind":"write"}],"providers":[{"name":"my-plugin","state":"listed"}]}
vw2026 session start
# {"session":"…"}
vw2026 call --session … my-plugin.import_ifc '{"ifc":"/Users/me/house.ifc"}'
# {"return":true,"out":{"count":152}}
```

## 状態

| 部分 | 状態 |
| --- | --- |
| SDK に依存しない部分（`src/core/Interop`。`cli-tools.json` の読み取りと検証・`@tools` への掲載・占有との照合・引数と結果の変換・登録されたシグネチャとの照合・成否の読み取り） | 実装済み。無 SDK のテスト（`tests/InteropTests.cpp`）で検証する |
| `vw2026 tools` への掲載（タイマーが `<Plug-Ins>` の読み取り口 `core::DirectoryCatalog` を渡す） | 実装済み。ファイルの読み取りのみで SDK を呼び出さない |
| 登録の読み取りとルーチンの呼び出し（`IExtensionVSFunctions` を列挙し、`CallPluginLibrary` を呼ぶ `ProviderLink`） | 実装済み（`src/tools/Providers.cpp`）。core の型の値（`core::kArgTypes`）と SDK の定数の一致はコンパイル時に確かめる。根拠は [SDK リファレンス #335](https://github.com/min-nano/vectorworks-developer-sdk-reference/issues/335)・[#338](https://github.com/min-nano/vectorworks-developer-sdk-reference/issues/338)・[#339](https://github.com/min-nano/vectorworks-developer-sdk-reference/issues/339)（mac の Vectorworks 2025・2026 と Windows の 2025 で同じ結果。Windows の 2026 は測定されていないが同じものとする。[SDK の調査 1](../sdk-research.md#1-他のプラグインの機能を名前で呼び出す手段判明)） |

## 決定事項

| 項目 | 決定 | 理由・補足 |
| --- | --- | --- |
| 呼び出す手段 | **`ISDK::CallPluginLibrary`**（プラグインライブラリルーチンを名前で呼び出す） | 引数と結果を型付きで受け渡せ、相手が居なければ `false` を返して異常終了しない。OS タイマーの周期処理の中からも呼び出せる（[Findings「Plug-in Interop」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Plug-in%20Interop.md)） |
| ルーチンの登録の範囲（`fScope`） | **`kVLIBScopeUniversal`** | `kVLIBScopeSDKOnly`・`kVLIBScopeNemetschekOnly` で登録したルーチンは `CallPluginLibrary` から呼べない（ヘッダの説明とは異なる。[Findings「Plug-in Interop」の「呼べるかは提供側の `scope` 次第」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Plug-in%20Interop.md#呼べるかは提供側の-scope-次第訂正ヘッダの説明と実際が食い違うvw-20252026--macosvw-2025--windows)）。`kVLIBScopeVSOnly` も呼べるが、名前の通り VectorScript 向けの範囲なので使用しない。Universal のルーチンは VectorScript・Python からも呼べる。このプラグインは、呼べない範囲で登録されたルーチンを呼ばずに失敗する（[呼び出しの手順](#呼び出しの手順)） |
| ルーチンの名前 | **`<接頭辞>_<名前>`（`[A-Za-z][A-Za-z0-9]*_[A-Za-z0-9_]+`）**。接頭辞は提供者が自身のプラグインの名前から決める。名前の空間は提供者が管理する | Universal のルーチンは、名前がそのまま Python の `vs` の属性になる。Python の識別子でない名前（ドット・ハイフン・空白）は全ての Python のスクリプトを失敗させ、内蔵の関数と同じ名前は `vs` のその関数を置き換える（[Findings「Plug-in Interop」の「名前と scope の決め方」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Plug-in%20Interop.md#名前と-scope-の決め方335338339vw-20252026--macosvw-2025--windows)）。`CallPluginLibrary` は名前のみで呼ぶので、名前は全てのプラグインで 1 つの空間を成す |
| 呼ぶ前の照合 | **呼ぶたびに、Vectorworks に登録されたシグネチャを読み、`cli-tools.json` の記述と一致する場合のみ呼ぶ**。同じ名前のルーチンが 2 つ以上登録されていれば呼ばない | Vectorworks は引数の表の型を照合せずにそのまま渡し、呼ばれた側が型の合わない値を読んでも止めない。同じ名前のルーチンは警告なしに先に登録された方が呼ばれる（[Findings「Plug-in Interop」の「型ごとの受け渡し」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Plug-in%20Interop.md#型ごとの受け渡し335338339vw-20252026--macosvw-2025--windows)・「名前と scope の決め方」）。記述と登録の食い違い・他のプラグインとの名前の衝突を、呼ぶ前に検出する |
| シグネチャの登録 | **提供者の配布物の直下に `cli-tools.json` を同梱する**（`<Plug-Ins>/<name>/cli-tools.json`） | `vw2026 install` は zip の内容をそのまま配置するので、install のコードを変更せずに済む。モジュールと同じ zip から同時に配置され、更新は Vectorworks の終了後にしか行わないので、記述と登録が常に同じ版になる。アンインストールでフォルダごと消える |
| 提供者 | **`vw2026 install` でインストールしたプラグインのみ**（インストールの記録と `cli-tools.json` の両方があるフォルダ）。提供者の名前はフォルダの名前（レジストリの名前） | フォルダの名前は同じ `<Plug-Ins>` の中で一意なので、ツールの名前も一意になる。手動で配置したプラグインは扱わない |
| ツールの名前 | **`<フォルダの名前>.<cli-tools.json の name>`**（[通信規則「予約ツール」](../protocol.md#予約ツール)） | レジストリの名前はハイフンを含みうるので、ツールの名前の綴りにハイフンを許す（`[a-z0-9_-]+(\.[a-z0-9_-]+)*`） |
| 読み取る時機 | **要求のたびに読む**（保持しない） | 状態を持たない。プラグインのフォルダが変わるのは Vectorworks の終了中のみなので、起動時に 1 度読むのと結果は同じ |
| 種類（`kind`） | **提供者が示す。示さなければ `write`**。`read`・`write`・`app` 以外を示したツールは掲載しない | [設計「他のプラグインのツール」](../design.md#他のプラグインのツール)。種類 `write`・`app` は占有の中でのみ呼び出せる |
| 引数 | **JSON の `args` のキーを `params` の名前で位置引数に並べる。** `default` の無い入力は必須 | 通信規則の `args` はオブジェクトなので、他のツールと書き方が揃う。`inputSchema` は `params` から作成する |
| 結果 | **戻り値は `return`、出力（`…Var…`・`…InOut…`）は `out` の下に引数の名前で載せる** | 2 つを分けて、引数の名前と衝突しないようにする |
| 型 | **SDK の定数名で記述する**（`kStringArgType` など） | 提供者は登録の表（`SFunctionDef`）と同じ綴りを書けばよく、取り違えにくい。登録されたシグネチャとの照合も定数の一致で行う |
| 単位 | **値を換算せずに渡す。** 長さ（距離・点の座標）は内部単位の mm、角度は度とすることを提供者の規約とする | Vectorworks は値を換算せず（ユーザー原点も反映しない）、単位は呼ぶ側と呼ばれる側の約束で決まる（Findings「Plug-in Interop」の「型ごとの受け渡し」）。mm と度は SDK の多くの API の値と同じ |
| 失敗 | **提供者は文字列の出力の 1 つを成否（`"role":"status"`）にでき、cli はそれを応答として読む** | `CallPluginLibrary` の戻り値はルーチンを呼べたかのみを示し、引数の誤りや図面が無いことを伝える手段が無い。成否を読めば、他のツールと同じ `code`・終了コード・`detail` で返せる |
| undo | **提供者の責任**（[提供者の義務](#提供者の義務)）。このプラグインは、呼び出しの前に開いていなかった undo の記録が呼び出しの後に開いていれば、前面の図面が変わっていない場合に限り破棄する（`EndAndRemoveUndoEvent`。提供者が例外を送出した場合も同様）。提供者の変更は取り消せなくなる | 何を取り消しの対象に登録すべきかは、図面を変更する提供者にしか分からない（[Findings「Undo」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Undo.md)）。閉じ忘れると記録が数十秒開いたままになり、その間の書き込みが混在する（[ブリッジ「ツールの一覧」](bridge.md#ツールの一覧)）。残して閉じずに破棄するのは、閉じ忘れた記録は SDK の内部が開いた途中のものでありうるので、取り消すと図面が壊れうるため（[Findings「Undo」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Undo.md)） |

## 提供者の規約

### ルーチンの登録

提供者は `IExtensionVSFunctions` でプラグインライブラリルーチンを登録します（作り方は
[Findings「Plug-in Interop」の「呼ばれる側を C++ で提供する」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Plug-in%20Interop.md)）。

- `fScope` は **`kVLIBScopeUniversal`** にします（[決定事項](#決定事項)）。
- `fName` は **`<接頭辞>_<名前>`**（ASCII の英字で始まる英数字の接頭辞・`_`・英数字と `_` の名前）にします。
  接頭辞は自身のプラグインの名前から決め、他のプラグインと重ならないようにします。VectorScript の内蔵の関数と
  同じ名前は使用しません（Python の `vs` のその関数を置き換える）。名前の照合は大文字と小文字を区別しないので、
  大文字と小文字のみが異なる名前も同じ名前です。
- 戻り値のあるルーチンは、`fParams` の最後の欄を戻り値にします（Findings の【罠】）。
- 登録は起動時に読み込まれるモジュール（提供者が殻と本体に分かれていれば殻）に置きます。
- このプラグインは呼ぶたびに登録されたシグネチャと `cli-tools.json` の記述を照合し、一致しなければ呼びません
  （[呼び出しの手順](#呼び出しの手順)）。記述を誤ると、そのツールは常に `internal`（`provider_mismatch`）で失敗します。
  登録の表と記述が一致することは、提供者のテストで確かめることを推奨します。

### `cli-tools.json`

```json
{"format":1,"tools":[
  {"name":"import_ifc","description":"IFC を前面の図面へ取り込む","kind":"write",
   "routine":"MyPlugin_ImportIfc",
   "params":[{"name":"ifc","type":"kStringArgType","description":"IFC の絶対パス"},
             {"name":"scale","type":"kLongArgType","default":100},
             {"name":"count","type":"kLongVarArgType"},
             {"name":"status","type":"kStringVarArgType","role":"status"}],
   "return":{"type":"kBooleanArgType"}}
]}
```

| キー | 必須 | 内容 |
| --- | --- | --- |
| `format` | ○ | 記述の形式の版。`1` |
| `tools[].name` | ○ | 提供者の中のツールの名前（`[a-z0-9_-]+(\.[a-z0-9_-]+)*`）。CLI からは `<フォルダの名前>.<name>` |
| `tools[].description` | ○ | 説明（文字列） |
| `tools[].kind` | | `read`・`write`・`app`。省略は `write` |
| `tools[].routine` | ○ | ルーチンの名前（`SFunctionDef::fName`。`<接頭辞>_<名前>`。[ルーチンの登録](#ルーチンの登録)） |
| `tools[].params` | | 位置引数の並び（最大 11）。省略は引数なし |
| `params[].name` | ○ | 引数の名前（`args` のキー・`out` のキー）。ツールの中で一意 |
| `params[].type` | ○ | [型](#型)の SDK の定数名 |
| `params[].default` | | 入力・入出力を省略した場合の値。無ければ必須 |
| `params[].description` | | 説明（`inputSchema` に含める） |
| `params[].role` | | `status`: 成否を返す出力（文字列の `…VarArgType` のみ。[成否](#成否)） |
| `tools[].return` | | 戻り値の型 `{"type":…}`（`…Var…`・`…InOut…` でない型）。`"role":"status"` を付ければ文字列の戻り値を成否にする。省略は戻り値なし |

- 読み手は未知のキーを無視します。互換でない変更は `format` を上げます（このプラグインは知らない `format` の記述を読まない）。
- ツールの `inputSchema` は、入力・入出力の引数から作成します（出力は含めない。`default` の無いものを `required` にする。
  未知の引数は受け付けない）。

### 型

| 表し方（JSON） | 入力 | 出力 | 入出力 |
| --- | --- | --- | --- |
| 整数（-32768〜32767） | `kIntegerArgType` | `kIntegerVarArgType` | `kIntegerInOutArgType` |
| 整数（-2147483648〜2147483647） | `kLongArgType` | `kLongVarArgType` | `kLongInOutArgType` |
| 数（有限） | `kRealArgType`・`kAngleArgType`・`kDistanceArgType` | `kRealVarArgType` | `kRealInOutArgType` |
| 真偽 | `kBooleanArgType` | `kBooleanVarArgType` | `kBooleanInOutArgType` |
| 文字列（NUL を含まない） | `kStringArgType`・`kCharDynarrayArgType` | `kStringVarArgType`・`kCharDynarrayVarArgType` | `kStringInOutArgType`・`kCharDynarrayInOutArgType` |
| `{"x","y"}` | `kPointArgType`・`kGlobalPointArgType`・`kPointRecArgType` | `kGlobalPointVarArgType`・`kPointRecVarArgType` | `kGlobalPointInOutArgType` |
| `{"x","y","z"}` | `k3DPointArgType`・`kVectorArgType`・`kPoint3DRecArgType` | `k3DPointVarArgType`・`kVectorVarArgType`・`kPoint3DRecVarArgType` | `kVectorInOutArgType` |
| 整数（-32768〜32767。色の番号） | `kColorArgType` | — | — |
| `{"red","green","blue"}`（各成分は -2147483648〜2147483647 の整数） | `kRGBColorRecArgType` | `kRGBColorRecVarArgType` | — |

- 戻り値には入力の列の型を使います。
- 角度・距離・点・ベクトルは、**JSON では内部の値を渡し、このプラグインの中で SDK の型（`WorldPt` など）を組み立てます。**
  値は換算しません。提供者は、長さ（距離・点の座標）を内部単位の mm、角度を度として受け取り、返します
  （[決定事項](#決定事項)の「単位」）。
- 色の番号（`kColorArgType`）は共用体の `intValue`、RGB（`kRGBColorRec…`）は `colorVar` の 3 成分を、値の意味を
  解釈せずにそのまま渡します（成分の範囲は提供者が説明に記述する）。
- ハンドル・ポインタ・関数参照・様式は JSON から安全に作れないので、記述できません。`kColorVarArgType` は、値の
  置き場所（`intValue` か `colorVar` か）が SDK の中で定まらないので記述できません（Findings「Plug-in Interop」の
  「型ごとの受け渡し」）。色の番号を返すには戻り値（`kColorArgType`）を、出力には `kIntegerVarArgType` を使います。
- 文字列の長さは制限しません（`kStringArgType` でも 255 バイトを超えて渡せる。Findings「Plug-in Interop」の
  「型ごとの受け渡し」）。文字列は UTF-8 で渡します。
- 整数は値で判定し、表記は問いません（`2`・`2.0`・`2e0`）。範囲外・小数部のある値は `invalid_args` です（[ツール「共通の規則」](tools.md#共通の規則)と同じ）。
- 結果の実数の表記は[ツール「共通の規則」](tools.md#共通の規則)に従い、有限でない値は `null` です。

### 成否

`CallPluginLibrary` が伝えるのは「ルーチンを呼べたか」のみです。ルーチン自身が失敗した（引数のファイルが無い・図面が無い
など）ことを伝えるには、文字列の出力（または戻り値）の 1 つに `"role":"status"` を付け、そこへ応答を書きます。

```json
{"ok":true}
{"ok":false,"code":"invalid_args","error":"IFC が見つかりません: /Users/me/house.ifc","detail":{"reason":"ifc_missing"}}
```

- 成功は `{"ok":true}` のみ（結果は他の戻り値と出力から作る）。成否の出力は結果に含めません。
- 失敗の `code` は `invalid_args`（引数の誤り）か `internal`（その他）、`error` は人向けの文字列、`detail` は省略可能な
  オブジェクトです。区別の方針は[ツール「共通の規則」](tools.md#共通の規則)と同じです。このプラグインは、`code`・`error`・`detail`
  をそのまま呼び出し元へ返します（`vw2026 call` の終了コードも同じく 22・21）。
- 成否の出力を持たないツールは、呼べれば常に成功です。

### 提供者の義務

- **ルーチンから例外を送出しません。** 例外はモジュールと Vectorworks のフレームを越えて巻き戻るので、全て捕捉して、
  成否の出力で `internal` を返します。
- **引数の型（`argType`）を確かめてから値を読みます。** Universal のルーチンは VectorScript・Python・他のプラグインからも
  呼ばれ、Vectorworks は型を照合しません。型が登録と異なれば値を読まずに失敗を返します（SDK の getter は型が
  異なると値を誤って返す。Findings「Plug-in Interop」の「型ごとの受け渡し」）。
- **出力の欄を読みません。** このプラグインは出力の欄を 0 で埋めて渡しますが、他の呼び出し元は初期化しない
  ことがあります（Vectorworks も SDK も出力の欄を初期化しない）。
- **種類 `write` のツールは、自身で undo の記録を開始し、戻る前に必ず終了します**（要求 1 件で undo 1 つ。このプラグインの
  書き込みツールと同じ。[ブリッジ「ツールの一覧」](bridge.md#ツールの一覧)）。種類 `read`・`app` のツールは undo の記録を
  開いたまま戻りません。
- **示す種類を誤りません。** 図面を変更するツールを `read` と示すと、占有なしに呼び出され、他の呼び出し元の作業と
  混在します。
- **ダイアログを表示しません。** CLI からの呼び出しは人が見ていない前提です。表示した場合は
  [通信規則「予約ツール」](../protocol.md#予約ツール)の「人が応答するまで戻らないダイアログを表示する」に該当します。
- 呼び出しは Vectorworks の OS タイマーの周期処理（メインスレッド）から行われます。メニューコマンドの中であることを
  前提にしません。
- **占有はこのプラグインを経由した呼び出しにのみ効きます。** ルーチンは他のプラグイン・VectorScript・Python からも
  呼べるので、占有の外で呼ばれうることを前提にします。

## 呼び出しの手順

このプラグインの受付処理（`core::Server::serve`）は、要求のツールが自身の一覧に無く、名前が `.` を含めば、提供者の記述を
読んで（`core::listProviders`）ツールを探し、次の順に処理します。順序はこのプラグインのツールと同じです。

1. 一覧に無い（掲載しないものを含む）場合は `unknown_tool` です。
2. 種類が `write`・`app` なら占有と照合します（[通信規則「占有」](../protocol.md#占有セッション)）。
3. 終了の依頼の最中なら `busy` です（[通信規則「Vectorworks が処理中」](../protocol.md#vectorworks-が処理中)）。
4. 引数を検証して位置引数に並べます。誤りは `invalid_args` です。出力の欄は 0（文字列は空）で埋めます。
5. 登録されたシグネチャを読み、記述と照合します（`ProviderLink::registered` で読み、`core::callProviderTool` が照合する）。
   - `GS_VWGetContainerInterfacesCount`・`GS_VWGetContainerInterface`（`GROUPID_ExtensionVSFunctions`）で
     `IExtensionVSFunctions` を列挙し、名前が一致する（大文字と小文字を区別しない）関数を全て集めます。引いた
     実体は読んだ後に必ず `Release()` します（`GS_VWQueryInterface` は引くたびに新しい実体を作る。
     Findings「Plug-in Interop」の「登録されたシグネチャを呼ぶ前に読む」）。
   - 1 つも無ければ `internal`（`detail` の `reason` は `provider_unavailable`）です。
   - 2 つ以上あれば `internal`（`provider_mismatch`）です（先に登録された方が呼ばれ、それが提供者のものかを判別できない）。
   - 登録の範囲（`GetFunctionScope`）が `kVLIBScopeUniversal`・`kVLIBScopeVSOnly` 以外なら `internal`（`provider_mismatch`）です
     （`CallPluginLibrary` は `false` を返すのみで、読み込まれていない場合と区別できないため、呼ぶ前に理由を示す）。
   - 戻り値の有無と、引数（と最後の欄の戻り値）の型の並びが記述の SDK の定数と一致しなければ `internal`（`provider_mismatch`）です。
6. ルーチンを呼び、成否の出力があれば読み、結果を返します（`ProviderLink::call`）。
   - 引数の表は `VWPluginLibraryArgTable` で作成し（全ての欄の `argType` を `kNullArgType` にする）、全ての欄に `argType` と
     共用体の値を直に書き込みます（setter の無い型があるため。Findings「Plug-in Interop」の「型ごとの受け渡し」）。第 3 引数は `0` です。
   - 呼んだ後、出力・入出力の欄と戻り値の欄の `argType` が記述の型であることを確かめてから値を読みます（型の合わない欄を
     読むと、異常終了せずに違う値になる。同）。
   - 呼び出せない（`CallPluginLibrary` が `false`）場合は `internal`（`provider_unavailable`）です。
   - 出力・戻り値の型が記述と異なる、成否の出力が規約に適合しない場合は `internal`（`provider_invalid_response`）です。

## ツールの一覧（`@tools`）

`@tools` の結果の `tools` には、このプラグインのツールに続けて、提供者の名前の昇順で、各提供者のツールを掲載します。
結果には、提供者ごとの記述の読み取りの結果 `providers` を含めます。記述の読み取りはファイルの読み取りのみで SDK を
呼び出さないので、終了の依頼の最中も掲載します。

```json
{"protocol":7,"tools":[…],"providers":[
  {"name":"my-plugin","state":"listed","skipped":[{"name":"my-plugin.tint","error":"引数 c の type が記述できる型ではありません"}]},
  {"name":"broken","state":"invalid","error":"cli-tools.json を JSON として読めません（…）"}]}
```

| `state` | 意味 |
| --- | --- |
| `listed` | 記述を読めた。掲載しなかったツールがあれば `skipped` に名前と理由を示す |
| `invalid` | 記述を読めない・形式が規約に適合しない（`error` に理由）。その提供者のツールは掲載しない |

次のツールは掲載しません（`skipped`）。

- 記述が規約に適合しない（名前の綴り・型・`default`・成否の指定・引数の数など）。
- 種類が `read`・`write`・`app` 以外。
- 同じ提供者の中で名前が重なる（2 つ目以降）。
- **同じルーチンの名前（大文字と小文字を区別しない）を記述したツールが他にもある**（提供者を跨いでも、いずれも掲載しない）。
  `CallPluginLibrary` は名前のみで呼び、同じ名前が 2 つ登録されていれば警告なしに先に登録された方を呼ぶので、どちらの
  記述が呼ばれるルーチンと一致するかを判別できないためです（`cli-tools.json` を持たないプラグインとの衝突は、呼ぶ前の照合で
  検出する）。

記述の読み取り口を持たない場合（`<Plug-Ins>` を導出できない場合と、提供者を扱わないテスト）は `providers` を含めません。
