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
| SDK に依存しない部分（`src/core/Interop`。`cli-tools.json` の読み取りと検証・`@tools` への掲載・占有との照合・引数と結果の変換・成否の読み取り） | 実装済み。無 SDK のテスト（`tests/InteropTests.cpp`）で検証する |
| `vw2026 tools` への掲載（タイマーが `<Plug-Ins>` の読み取り口 `core::DirectoryCatalog` を渡す） | 実装済み。ファイルの読み取りのみで SDK を呼び出さない |
| ルーチンの呼び出し（`CallPluginLibrary` を呼ぶ `ProviderLink`） | **未実装。** 型ごとの受け渡し・名前の重複・登録されたシグネチャの読み取りを SDK リファレンスで確認してから実装する（[SDK リファレンス #335](https://github.com/min-nano/vectorworks-developer-sdk-reference/issues/335)。[SDK の調査 1](../sdk-research.md#1-他のプラグインの機能を名前で呼び出す手段判明)）。それまで、掲載したツールを呼ぶと、占有と照合した後に `internal`（`detail` の `reason` は `provider_unavailable`）で失敗する |

## 決定事項

| 項目 | 決定 | 理由・補足 |
| --- | --- | --- |
| 呼び出す手段 | **`ISDK::CallPluginLibrary`**（プラグインライブラリルーチンを名前で呼び出す） | 引数と結果を型付きで受け渡せ、相手が居なければ `false` を返して異常終了しない。OS タイマーの周期処理の中からも呼び出せる（[Findings「Plug-in Interop」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Plug-in%20Interop.md)） |
| ルーチンの名前 | **任意**（接頭辞の規約を設けない）。名前の空間は提供者が管理する | `CallPluginLibrary` は名前のみで呼ぶので、名前は全てのプラグインで 1 つの空間を成す。提供者には、自身のプラグインの名前を含めることを推奨する |
| シグネチャの登録 | **提供者の配布物の直下に `cli-tools.json` を同梱する**（`<Plug-Ins>/<name>/cli-tools.json`） | `vw2026 install` は zip の内容をそのまま配置するので、install のコードを変更せずに済む。モジュールと同じ zip から同時に配置され、更新は Vectorworks の終了後にしか行わないので、記述と登録が常に同じ版になる。アンインストールでフォルダごと消える |
| 提供者 | **`vw2026 install` でインストールしたプラグインのみ**（インストールの記録と `cli-tools.json` の両方があるフォルダ）。提供者の名前はフォルダの名前（レジストリの名前） | フォルダの名前は同じ `<Plug-Ins>` の中で一意なので、ツールの名前も一意になる。手動で配置したプラグインは扱わない |
| ツールの名前 | **`<フォルダの名前>.<cli-tools.json の name>`**（[通信規則「予約ツール」](../protocol.md#予約ツール)） | レジストリの名前はハイフンを含みうるので、ツールの名前の綴りにハイフンを許す（`[a-z0-9_-]+(\.[a-z0-9_-]+)*`） |
| 読み取る時機 | **要求のたびに読む**（保持しない） | 状態を持たない。プラグインのフォルダが変わるのは Vectorworks の終了中のみなので、起動時に 1 度読むのと結果は同じ |
| 種類（`kind`） | **提供者が示す。示さなければ `write`**。`read`・`write`・`app` 以外を示したツールは掲載しない | [設計「他のプラグインのツール」](../design.md#他のプラグインのツール)。種類 `write`・`app` は占有の中でのみ呼び出せる |
| 引数 | **JSON の `args` のキーを `params` の名前で位置引数に並べる。** `default` の無い入力は必須 | 通信規則の `args` はオブジェクトなので、他のツールと書き方が揃う。`inputSchema` は `params` から作成する |
| 結果 | **戻り値は `return`、出力（`…Var…`・`…InOut…`）は `out` の下に引数の名前で載せる** | 2 つを分けて、引数の名前と衝突しないようにする |
| 型 | **SDK の定数名で記述する**（`kStringArgType` など） | 提供者は登録の表（`SFunctionDef`）と同じ綴りを書けばよく、取り違えにくい |
| 失敗 | **提供者は文字列の出力の 1 つを成否（`"role":"status"`）にでき、cli はそれを応答として読む** | `CallPluginLibrary` の戻り値はルーチンを呼べたかのみを示し、引数の誤りや図面が無いことを伝える手段が無い。成否を読めば、他のツールと同じ `code`・終了コード・`detail` で返せる |
| undo | **提供者の責任**（[提供者の義務](#提供者の義務)）。このプラグインは、呼び出しの前に開いていなかった undo の記録が呼び出しの後に開いていれば閉じる | 何を取り消しの対象に登録すべきかは、図面を変更する提供者にしか分からない（[Findings「Undo」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Undo.md)）。閉じ忘れると記録が数十秒開いたままになり、その間の書き込みが混在する（[ブリッジ「ツールの一覧」](bridge.md#ツールの一覧)） |

## 提供者の規約

### ルーチンの登録

提供者は `IExtensionVSFunctions` でプラグインライブラリルーチンを登録します（作り方は
[Findings「Plug-in Interop」の「呼ばれる側を C++ で提供する」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Plug-in%20Interop.md)）。

- `fScope` は **`kVLIBScopeSDKOnly`** にします（VectorScript・Python から呼ばせない）。
- 戻り値のあるルーチンは、`fParams` の最後の欄を戻り値にします（Findings の【罠】）。
- 登録は起動時に読み込まれるモジュール（提供者が殻と本体に分かれていれば殻）に置きます。
- 登録の表と `cli-tools.json` の記述が一致することを、提供者のテストで確かめることを推奨します。このプラグインは
  入力の型の誤りを呼ぶ前に検出できず、呼ばれた側が型の合わない値を読むと Vectorworks ごと異常終了しうります
  （登録されたシグネチャを読み取る手段は SDK リファレンス #335 で調査中）。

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
| `tools[].routine` | ○ | ルーチンの名前（`SFunctionDef::fName`） |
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
| 未決定 | `kColorArgType`・`kRGBColorRecArgType` | `kColorVarArgType`・`kRGBColorRecVarArgType` | — |

- 戻り値には入力の列の型を使います。
- 角度・距離・点・ベクトルは、**JSON では内部の値を渡し、このプラグインの中で SDK の型（`WorldPt` など）を組み立てます。**
  単位（角度は度か弧度か、距離と点は内部の mm か）は SDK リファレンス #335 の結果で定め、ここに記述します。
- 色は表し方（色の番号か RGB か）が未決定です。色の型を含むツールは、理由を示して掲載しません。
- ハンドル・ポインタ・関数参照・様式は JSON から安全に作れないので、記述できません。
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
- **種類 `write` のツールは、自身で undo の記録を開始し、戻る前に必ず終了します**（要求 1 件で undo 1 つ。このプラグインの
  書き込みツールと同じ。[ブリッジ「ツールの一覧」](bridge.md#ツールの一覧)）。種類 `read`・`app` のツールは undo の記録を
  開いたまま戻りません。
- **示す種類を誤りません。** 図面を変更するツールを `read` と示すと、占有なしに呼び出され、他の呼び出し元の作業と
  混在します。
- **ダイアログを表示しません。** CLI からの呼び出しは人が見ていない前提です。表示した場合は
  [通信規則「予約ツール」](../protocol.md#予約ツール)の「人が応答するまで戻らないダイアログを表示する」に該当します。
- 呼び出しは Vectorworks の OS タイマーの周期処理（メインスレッド）から行われます。メニューコマンドの中であることを
  前提にしません。
- **占有はこのプラグインを経由した呼び出しにのみ効きます。** ルーチンは他のプラグインからも呼べるので、占有の外で
  呼ばれうることを前提にします。

## 呼び出しの手順

このプラグインの受付処理（`core::Server::serve`）は、要求のツールが自身の一覧に無く、名前が `.` を含めば、提供者の記述を
読んで（`core::listProviders`）ツールを探し、次の順に処理します。順序はこのプラグインのツールと同じです。

1. 一覧に無い（掲載しないものを含む）場合は `unknown_tool` です。
2. 種類が `write`・`app` なら占有と照合します（[通信規則「占有」](../protocol.md#占有セッション)）。
3. 終了の依頼の最中なら `busy` です（[通信規則「Vectorworks が処理中」](../protocol.md#vectorworks-が処理中)）。
4. 引数を検証して位置引数に並べます。誤りは `invalid_args` です。
5. ルーチンを呼び、成否の出力があれば読み、結果を返します。
   - 呼び出せない（提供者が読み込まれていない）場合は `internal`（`detail` の `reason` は `provider_unavailable`）です。
   - 出力・戻り値の型が記述と異なる、成否の出力が規約に適合しない場合は `internal`（`provider_invalid_response`）です。

## ツールの一覧（`@tools`）

`@tools` の結果の `tools` には、このプラグインのツールに続けて、提供者の名前の昇順で、各提供者のツールを掲載します。
結果には、提供者ごとの記述の読み取りの結果 `providers` を含めます。記述の読み取りはファイルの読み取りのみで SDK を
呼び出さないので、終了の依頼の最中も掲載します。

```json
{"protocol":7,"tools":[…],"providers":[
  {"name":"my-plugin","state":"listed","skipped":[{"name":"my-plugin.tint","error":"引数 c の型 kColorArgType はまだ扱えません"}]},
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
- **同じルーチンの名前を記述したツールが他にもある**（提供者を跨いでも、いずれも掲載しない）。`CallPluginLibrary` は名前のみで
  呼ぶので、どちらの記述が登録と一致するかを判別できないためです。同じ名前のルーチンを 2 つのモジュールが登録した場合の
  Vectorworks の振る舞いは SDK リファレンス #335 で調査中です。

記述の読み取り口を持たない場合（`<Plug-Ins>` を導出できない場合と、提供者を扱わないテスト）は `providers` を含めません。
