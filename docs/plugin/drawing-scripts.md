# 作図のスクリプト

`run_script`（[ツール「スクリプトの実行」](tools.md#スクリプトの実行run_script)）で図面を作成・変更するスクリプトの書き方です。
Vectorworks 2026・2025 の実機（mac・Windows）で確認した内容を記述します。SDK の振る舞いの根拠は SDK リファレンスの
[Findings「Script Execution」](https://github.com/min-nano/vectorworks-developer-sdk-reference/blob/main/Findings/Script%20Execution.md) にあります。

## 手順

1. 作図のスクリプトを実行する。1 回の実行が取り消し 1 回に対応するので、取り消したい単位で分ける。
2. 終了コードが 0 で、結果に `vs_errors`・`error_output` が無いことを確認する。あれば、`vs_errors` の行の呼び出しを修正する。
3. **次の `run_script` で**、作成したものを読み戻して確認する（件数・外形・クラス・フィールドの値）。
   プラグインオブジェクトの形は、作成・変更した実行の中では更新されません（[プラグインオブジェクト](#プラグインオブジェクト)）。

```bash
# 作図する。vs.* の失敗は終了コードに現れないので、結果の vs_errors を確認する
jq -n --arg document "$doc" --rawfile source draw.py '{document: $document, source: $source}' | vw2026 call run_script - > result.json
# 例外・構文エラーなら終了コード 21 で、ここで停止する
[ $? -eq 0 ] || { jq . result.json; exit 1; }
# vs.* の失敗が無ければ true
jq '[has("vs_errors", "error_output", "vs_errors_unavailable")] | any | not' result.json
```

## 報告されない誤り

次の誤りは、Vectorworks が失敗と見なさないので `vs_errors` にも `error_output` にも現れません。値を読み戻して確認します。

| 誤り | 起きること | 確認方法 |
| --- | --- | --- |
| `vs.SetRField` に存在しないレコード・フィールドの名前を渡す | 何も書き込まれない | `vs.GetRField` で読み戻す（空文字列になる） |
| `vs.SetRField` で数値のフィールドに数値でない文字列を渡す | 値が 0 になる | 同上 |
| `vs.SetClass` に未作成のクラスの名前（数値も）を渡す | その名前のクラスが作成される | 事前に `classes` ツールで名前を確認する |
| `vs.Layer` に未作成のレイヤの名前を渡す | その名前のデザインレイヤが作成される | 事前に `layers` ツールで名前を確認する |
| `vs.SetVectorFill` に存在しないハッチの名前を渡す | 何も設定されない | 戻り値が `True` であることを確認する |
| `vs.*` に余分な引数を渡す | 余分な引数が無視される | 引数の数を確認する |

## 失敗した呼び出しの残す図形

`vs.Rect((0, 0))` のように引数の足りない `vs.Rect` は、失敗と報告されるものの、大きさが 1e+100 の矩形を図面に残します。
`vs_errors` が返った実行は、図面を読み戻して残った図形を確認し、`vs.DelObject` で削除してからやり直します。取り消しは、その実行が
図面を変更したことを確認した場合にのみ使用します（何も変更しなかった実行は取り消しの段を積まないので、取り消すとその前の操作が戻る）。

## プラグインオブジェクト

- **`vs.SetRField` と `vs.ResetObject` で変更した形は、その実行が終わった後に反映されます。** 同じ実行の中では、`vs.GetBBox` は
  変更前の外形（作成した直後は幅 0）を、連動するフィールドは変更前の値を返します。`vs.ResetObject` の繰り返し・`vs.ReDraw`・
  `vs.ReDrawAll` でも変わりません。書き込んだフィールドそのものの値は、その場で読み戻せます。
- **窓（`Window`）は、作成した実行の中で `Width` だけを設定すると、失敗と報告されずに元の幅に戻ります**（同じ実行の中の
  `vs.GetRField` は設定した値を返す）。`OverallWidth` を設定します。既に図面にある窓は `Width` だけでも変更できます。
- 外形に依存する作図（隣に並べる・寸法を付けるなど）は、次の `run_script` に分けます。`vs.SetSlabHeight` も同様です。

## 呼び出しの間の受け渡し

Python の変数は次の実行に残りません。作成した図形に `vs.SetName` で名前を付けて `vs.GetObject` で取得するか、UUID を `print` して
次のスクリプトに含めます。

## 時間の掛かるスクリプト

- **多数の図形は、1 回の実行でまとめて作図します。** 矩形 5,000 個の作図は、1 回の実行で 2 秒以内です。1 個ずつ実行を分けると、
  図形の多い図面ほど 1 回の所要時間が長くなります（Windows の 2026 で、5,000 個の図面では約 1.2 秒、30,000 個の図面では約 2.4 秒）。
- 30 秒（`vw2026 call` の既定の待機の上限）を超える見込みがあれば、`--timeout` を長くします。
- 上限を超えると終了コード 4 で、**スクリプトは最後まで実行を続けます**が、`stdout`・`vs_errors` は受け取れません。やり直さずに、
  `call ping` が応答するのを待ってから、作図の結果を読み戻して判断します。

## 使用できない関数

`vs.SetWallHeights`・`vs.WallHeight` は廃止されており、`vs_errors` に記録されて何も行いません。壁の高さは
`vs.SetWallOverallHeights` で設定します。

## スクリプトの中の取り消し

スクリプトの中の取り消し（`vs.DoMenuTextByName('Undo', 0)`）は、直前の作図を戻すまでの回数が一定ではありません（実機では、
同じ版でも 1 回で戻る場合・2 回を要する場合・戻らない場合がありました）。作図した内容の取り消しには使用せず、作成したものを `vs.DelObject` で削除します。

## 実例

いずれも実機で実行し、次の実行で値を読み戻して確認したものです。図面の単位は mm です。

### 壁とシンボル

```python
import vs
layer = vs.CreateLayer('1F-平面図', 1)
vs.SetLScale(layer, 50)
vs.Layer('1F-平面図')

# 壁に挿入するシンボルの定義
vs.BeginSym('窓-800')
vs.Rect((-400, -75), (400, 75))
vs.EndSym()
vs.Layer('1F-平面図')

# 壁 4 枚（厚さ 150・高さ 2400）を角で連結する
vs.DoubLines(150)
pts = [(0, 0), (3640, 0), (3640, 2730), (0, 2730)]
walls = []
for i in range(4):
    vs.Wall(pts[i], pts[(i + 1) % 4])
    w = vs.LNewObj()
    vs.SetName(w, '壁%d' % (i + 1))
    vs.SetWallOverallHeights(w, 0, 0, '', 0, 0, 0, '', 2400)
    walls.append(w)
for i in range(4):
    p = pts[(i + 1) % 4]
    # 連結できれば True
    print('連結', vs.JoinWalls(walls[i], walls[(i + 1) % 4], p, p, 2, False, False))

# 壁1 の始点から 1820 の位置、高さ 900 にシンボルを挿入する
vs.AddSymToWall(walls[0], 1820, 900, False, False, '窓-800')
```

### スラブと押し出し

```python
import vs
vs.Layer('1F-平面図')

# 閉じた多角形からスラブを作成し、高さを -150 にする
vs.ClosePoly()
vs.BeginPoly()
for p in ((0, 5000), (4000, 5000), (4000, 8000), (0, 8000)):
    vs.AddPoint(p)
vs.EndPoly()
slab = vs.CreateSlab(vs.LNewObj())
vs.SetName(slab, 'スラブ1')
vs.SetSlabHeight(slab, -150)

# 押し出し（1000 x 1000 x 500）
vs.Rect((6000, 5000), (7000, 6000))
vs.SetName(vs.HExtrude(vs.LNewObj(), 0, 500), '押し出し1')
```

### 柱・梁・窓（プラグインオブジェクト）

```python
import vs
vs.Layer('1F-平面図')

def make(kind, name, x, fields):
    h = vs.CreateCustomObjectN(kind, (x, 25000), 0, False)
    if not h:
        raise RuntimeError(kind + ' を作成できません')
    vs.SetName(h, name)
    for field, value in fields.items():
        vs.SetRField(h, kind, field, value)
    vs.ResetObject(h)

make('Column2', '柱1', 0, {'OA Height': '2700'})
make('FramingMember', '梁1', 3000, {'width': '120', 'height': '240'})
make('Window', '窓1', 9000, {'OverallWidth': '1650'})
```

`Column`・`Structural Member`・`Stair`・`柱` は、作成できる名前ではありません（`vs.CreateCustomObjectN` が NIL を返す）。

### シートレイヤとビューポート

```python
import vs
sheet = vs.CreateLayer('A-01', 2)
vp = vs.CreateVP(sheet)
vs.SetName(vp, '平面図VP')
# 縮尺 1/50
vs.SetObjectVariableReal(vp, 1003, 50)
# 0 は表示、-1 は非表示
vs.SetVPLayerVisibility(vp, vs.GetLayerByName('1F-平面図'), 0)
for i in range(1, vs.ClassNum() + 1):
    vs.SetVPClassVisibility(vp, vs.ClassList(i), 0)
vs.UpdateVP(vp)
# 省略すると、ビューポートの外形が更新されない
vs.ResetObject(vp)
```

用紙からはみ出した図形は、[`export_pdf`](tools.md#export_pdf) で警告なしに切れます。

### 寸法

```python
import vs
vs.Layer('1F-平面図')
vs.LinearDim((0, 0), (3640, 0), -1000, 0, 771, 769, 0)
vs.SetName(vs.LNewObj(), '寸法1')
```
