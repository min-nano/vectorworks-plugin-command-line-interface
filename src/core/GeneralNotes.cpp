#include "core/GeneralNotes.h"

#include "core/Args.h"

#include <cstdint>
#include <optional>
#include <utility>
#include <vector>

namespace VwCli::core {

namespace {

// 内蔵の Python（request の base64 を kScriptHead と kScriptTail の間に挟む）。根拠は SDK
// リファレンスの Findings「General Notes」。
//
// - 本文は、個体のプロファイルグループの中の 2D 基準点（注記 1 件に 1 つ。並びが番号の順）に付く
//   レコード NNA_GeneralNotes の Text にある。フィールドの綴り（__IsUseReletivePath）は製品のもの。
// - 本文の改行は CR で保存されるため、JSON では LF に変換する。
// - 幅とインデント（制御点）は、作成した実行の中で書き込むと別の値になる。write で本文と他の項目を
//   書き込み、その実行が終わった後の geometry で書き込む。
// - 文字の大きさのフィールドは「用紙の上の mm × レイヤの縮尺」。
// - 本文が一致する既存の注記はレコードごと引き継ぐ（注釈データベースとの連動を失わないように）。
// - 検索条件の INSYMBOL は、シンボル定義の中の個体を配置の数だけ返す（未配置なら返さない）。その
//   ため条件からは除き、シンボル定義はフォルダを含めて直接たどる（walk）。
// - vs.* の失敗は例外にならないため、read で読み戻した値を expect と比較し、反映されなかった項目を
//   not_applied で返す。
// - 制御点の文字列は、図面の表示の書式に従う単位の記号を伴う（1.8e04mm など）ため、図面の単位の値に
//   戻す vs.ValidNumStr で解析する。
// - 参照で取り込まれたレイヤの名前は referenced で受け取る（参照の方法に依らない判定は、SDK の
//   もののみが確認されているため）。シンボル定義の中の一般注記は、定義の方で判定する。
// - 注記を格納するグループは現在のレイヤに作成してから移す。作成できなかった場合に他の図形を渡したり
//   本文を消したりしないように、型と中身を確認してから渡す。
// - 送出された例外は全て捕捉する（SystemExit を捕捉しないと Vectorworks が停止する）。
constexpr std::string_view kScriptHead = R"PY(import base64
import json
import sys

import vs

FMT = 'NNA_GeneralNotes'
PIO = 'General Notes'
NIL = vs.Handle(0)
TEXT_FIELDS = ('Text', '__dbName', '__dbUUID', '__NoteUUID', '__NoteDescrip')
BOOL_FIELDS = (('__UseFirst42', 'True'), ('__LinkToDatabase', 'False'),
               ('__IsUseReletivePath', 'False'))
PATH_FIELD = '__DBReletivePath'
FIELDS = TEXT_FIELDS + tuple(name for name, _ in BOOL_FIELDS) + (PATH_FIELD,)
PLAIN = {'title': 'Header Text', 'display': 'General Note Display', 'prefix': 'Prefix',
         'suffix': 'Suffix', 'alignment': 'HorizontalTextAlignment', 'columns': 'Num Columns'}
SIZES = {'title_size': 'Header Font Size', 'text_size': 'Body Font Size'}
POINTS = {'width': 'ControlPoint01X', 'indent': 'ControlPoint02X'}


class Failure(Exception):
    def __init__(self, code, message):
        Exception.__init__(self, message)
        self.code = code


def stored(text):
    return text.replace('\r\n', '\n').replace('\n', '\r')


def shown(text):
    return text.replace('\r\n', '\n').replace('\r', '\n')


def number(text):
    try:
        return float(text)
    except ValueError:
        return None


def length(text):
    ok, value = vs.ValidNumStr(text)
    return value if ok else None


def entries(h):
    group = vs.GetCustomObjectProfileGroup(h)
    out = []
    c = vs.FInGroup(group) if group != NIL else NIL
    while c != NIL:
        if vs.GetTypeN(c) == 17:
            out.append({f: vs.GetRField(c, FMT, f) for f in FIELDS})
        c = vs.NextObj(c)
    return out


def place(h):
    parent = vs.GetParent(h)
    first = vs.GetTypeN(parent) if parent != NIL else 0
    layer = None
    symbol = False
    while parent != NIL:
        kind = vs.GetTypeN(parent)
        if kind == 31:
            layer = parent
            break
        symbol = symbol or kind == 16
        parent = vs.GetParent(parent)
    if layer is not None:
        return layer, 'layer' if first == 31 else 'group'
    return None, 'symbol' if symbol else 'annotation'


def describe(h):
    layer, container = place(h)
    x, y = vs.GetSymLoc(h)
    out = {'uuid': vs.GetObjectUuid(h), 'layer': vs.GetLName(layer) if layer else None,
           'container': container, 'x': x, 'y': y}
    for key, field in PLAIN.items():
        out[key] = vs.GetRField(h, PIO, field)
    out['title'] = shown(out['title'])
    out['columns'] = number(out['columns'])
    if out['columns'] is not None:
        out['columns'] = int(out['columns'])
    for key, field in POINTS.items():
        out[key] = length(vs.GetRField(h, PIO, field))
    scale = vs.GetLScale(layer) if layer else 0
    for key, field in SIZES.items():
        value = number(vs.GetRField(h, PIO, field))
        out[key] = value / scale if scale and value is not None else None
    out['notes'] = [{'text': shown(e['Text']), 'description': shown(e['__NoteDescrip']),
                     'database': e['__LinkToDatabase'].lower() == 'true'} for e in entries(h)]
    return out


def walk(h, found):
    while h != NIL:
        kind = vs.GetTypeN(h)
        if kind == 92:
            walk(vs.FInFolder(h), found)
        elif kind == 16:
            walk(vs.FInSymDef(h), found)
        elif kind == 11:
            walk(vs.FInGroup(h), found)
        elif kind == 86 and vs.GetName(vs.GetParametricRecord(h)) == PIO:
            found.append(h)
        h = vs.NextObj(h)


def find(uuid):
    h = vs.GetObjectByUuid(uuid)
    if h == NIL or vs.GetTypeN(h) != 86 or vs.GetName(vs.GetParametricRecord(h)) != PIO:
        raise Failure('invalid_args', 'uuid に一致する一般注記がありません: ' + uuid)
    return h


def ensure_format():
    if vs.GetObject(FMT) != NIL:
        return
    for name in TEXT_FIELDS:
        vs.NewField(FMT, name, '', 4, 0)
    for name, default in BOOL_FIELDS:
        vs.NewField(FMT, name, default, 2, 0)
    vs.NewField(FMT, PATH_FIELD, '', 4, 0)


def members(group):
    kinds = []
    c = vs.FInGroup(group)
    while c != NIL:
        kinds.append(vs.GetTypeN(c))
        c = vs.NextObj(c)
    return kinds


def set_notes(h, notes):
    if not notes:
        vs.SetCustomObjectProfileGroup(h, NIL)
        return
    kept = {}
    for e in entries(h):
        kept.setdefault(shown(e['Text']), []).append(e)
    ensure_format()
    vs.BeginGroup()
    for _ in notes:
        vs.Locus((0, 0))
    vs.EndGroup()
    group = vs.LNewObj()
    if group == NIL or vs.GetTypeN(group) != 11 or members(group) != [17] * len(notes):
        raise Failure('not_created', '注記を格納するグループを作成できませんでした')
    c = vs.FInGroup(group)
    for text in notes:
        same = kept.get(shown(text))
        if same:
            record = same.pop(0)
        else:
            record = {'Text': stored(text), '__NoteDescrip': shown(text).split('\n')[0][:42]}
        vs.SetRecord(c, FMT)
        for name, value in record.items():
            vs.SetRField(c, FMT, name, value)
        c = vs.NextObj(c)
    vs.SetCustomObjectProfileGroup(h, group)


def layers(name):
    count = 0
    layer = vs.FLayer()
    while layer != NIL:
        count += vs.GetLName(layer) == name
        layer = vs.NextLayer(layer)
    return count


def own(layer, request):
    if layer in request.get('referenced', ()):
        raise Failure('layer_referenced', '他の図面から参照で取り込まれたレイヤは変更できません: ' + layer)


def own_symbol(h):
    parent = vs.GetParent(h)
    while parent != NIL:
        if vs.GetTypeN(parent) == 16 and vs.IsResourceReferenced(parent)[0]:
            raise Failure('symbol_referenced', '他の図面から参照で取り込まれたシンボル定義は変更できません: '
                          + vs.GetName(parent))
        parent = vs.GetParent(parent)


def create(request):
    name = request['layer']
    back = vs.GetLName(vs.ActLayer())
    count = layers(name)
    if count == 0:
        raise Failure('invalid_args', 'layer に一致するレイヤがありません: ' + name)
    if count > 1:
        raise Failure('layer_ambiguous', 'layer に一致するレイヤが %d 枚あります: %s' % (count, name))
    own(name, request)
    if layers(back) > 1:
        raise Failure('layer_ambiguous', '現在のレイヤと同じ名前のレイヤが他にもあり、'
                      '作成の後に元のレイヤに戻せません: ' + back)
    vs.Layer(name)
    try:
        h = vs.CreateCustomObjectN(PIO, (request['x'], request['y']), 0, False)
        if h == NIL:
            raise Failure('not_created', '一般注記を作成できませんでした')
        change(h, request)
    finally:
        vs.Layer(back)
    return h


def change(h, request):
    values = request['set']
    layer, _ = place(h)
    if layer is None and any(key in values for key in SIZES):
        raise Failure('invalid_args', 'シンボル定義・ビューポートの注釈の中の一般注記には'
                      ' title_size・text_size を指定できません')
    for key, field in PLAIN.items():
        if key in values:
            text = str(values[key])
            vs.SetRField(h, PIO, field, stored(text) if key == 'title' else text)
    for key, field in SIZES.items():
        if key in values:
            vs.SetRField(h, PIO, field, '%.12g' % (values[key] * vs.GetLScale(layer)))
    if 'notes' in values:
        set_notes(h, values['notes'])
    vs.ResetObject(h)


def geometry(request):
    h = find(request['uuid'])
    for key, field in POINTS.items():
        if key in request['set']:
            vs.SetRField(h, PIO, field, '%.12g' % request['set'][key])
    vs.ResetObject(h)


def matches(want, got):
    if isinstance(want, float) or isinstance(got, float):
        return got is not None and abs(want - got) <= 1e-6 * max(1.0, abs(want))
    return want == got


def read(request):
    if 'uuid' not in request:
        found = []
        vs.ForEachObject(found.append, "INVIEWPORT & (PON='General Notes')")
        walk(vs.FSymDef(), found)
        return {'general_notes': [describe(h) for h in found]}
    out = describe(find(request['uuid']))
    missed = []
    for key, want in request['expect'].items():
        if key == 'notes':
            same = [shown(text) for text in want] == [e['text'] for e in out['notes']]
        elif key == 'title':
            same = shown(want) == out[key]
        else:
            same = matches(want, out[key])
        if not same:
            missed.append(key)
    if missed:
        out['not_applied'] = missed
    return out


def run(request):
    op = request['op']
    if op == 'read':
        return read(request)
    if op == 'geometry':
        geometry(request)
        return {}
    if 'uuid' in request:
        h = find(request['uuid'])
        layer, _ = place(h)
        if layer is not None:
            own(vs.GetLName(layer), request)
        own_symbol(h)
        change(h, request)
    else:
        h = create(request)
    return {'uuid': vs.GetObjectUuid(h)}


try:
    result = {'ok': run(json.loads(base64.b64decode(')PY";

constexpr std::string_view kScriptTail = R"PY(').decode('utf-8')))}
except Failure as e:
    result = {'code': e.code, 'message': str(e)}
except BaseException as e:
    result = {'code': 'script_error', 'message': type(e).__name__ + ': ' + str(e)}
sys.stdout.write('\n)PY";

constexpr std::string_view kScriptEnd = R"PY(' + json.dumps(result) + '\n')
)PY";

// 結果の JSON の入れ子の深さの上限（最も深いのは ok → general_notes → 個体 → notes → 注記）。
constexpr int kMaxNotesDepth = 16;

// execute は request を実行し、結果の ok の値を返す。失敗すれば status に記録して空を返す。
std::optional<Json> execute(ScriptEngine &engine, std::string_view tool, const Json &request,
                            ToolStatus &status) {
	EngineRun run = engine.run(notesScript(request));
	std::optional<Json> result;
	// 印は行の先頭のもののみを認める（注記の本文が印と同じ文字列を含んでいても、JSON の改行は
	// エスケープされるため、行の先頭には現れない）。
	const std::string marker = "\n" + std::string(kNotesMarker);
	if (std::size_t at = run.out.rfind(marker); at != std::string::npos) {
		std::string_view line = std::string_view(run.out).substr(at + marker.size());
		result = Json::parse(line.substr(0, line.find('\n')), kMaxNotesDepth);
	}
	if (result) {
		if (const Json *ok = result->find("ok")) {
			return *ok;
		}
		const Json *code = result->find("code");
		const Json *message = result->find("message");
		if (code && code->isString() && message && message->isString()) {
			if (code->asString() == "invalid_args") {
				args::fail(status, ErrorCode::InvalidArgs,
				           std::string(tool) + " の引数が誤っています: " + message->asString());
			} else {
				args::failWithReason(status, code->asString(), message->asString());
			}
			return std::nullopt;
		}
	}
	args::fail(status, ErrorCode::Internal, "Python を実行できませんでした（結果がありません）",
	           Json::object({{"reason", Json::string(std::string(kScriptNotRun))},
	                         {"begin", Json::integer(run.begin)},
	                         {"run", Json::integer(run.run)},
	                         {"stdout", Json::string(run.out)},
	                         {"stderr", Json::string(run.err)}}));
	return std::nullopt;
}

// Request は set_general_notes の引数を検査したもの。
struct Request {
	DocumentSpec document;
	// 作用する対象: 変更する場合は {"uuid"}、作成する場合は {"layer","x","y"}。
	Json target = Json::object();
	// 書き込む項目。幅とインデントは geometry に分ける（内蔵の Python の説明を参照）。
	Json values = Json::object();
	Json geometry = Json::object();
};

void readTarget(args::Reader &reader, Request &request) {
	std::optional<std::string> uuid = reader.string("uuid");
	std::optional<std::string> layer = reader.string("layer");
	std::optional<double> x = reader.real("x");
	std::optional<double> y = reader.real("y");
	if (uuid.has_value() == layer.has_value()) {
		reader.reject("uuid（変更する）と layer（作成する）のいずれか一方のみを指定します");
		return;
	}
	if (uuid) {
		if (x || y) {
			reader.reject("x・y は作成する場合（layer）のみ指定できます");
		}
		request.target.set("uuid", Json::string(std::move(*uuid)));
		return;
	}
	if (!layer || !x || !y || !request.geometry.find("width") || !request.values.find("notes")) {
		reader.reject("作成する場合は x・y・width・notes が必須です");
		return;
	}
	request.target.set("layer", Json::string(std::move(*layer)));
	request.target.set("x", Json::real(*x));
	request.target.set("y", Json::real(*y));
}

void readValues(args::Reader &reader, Request &request) {
	auto text = [&](std::string_view key, std::optional<std::string> value) {
		if (value) {
			request.values.set(std::string(key), Json::string(std::move(*value)));
		}
	};
	auto real = [&](std::string_view key, Json &to) {
		if (std::optional<double> value = reader.real(key, true)) {
			to.set(std::string(key), Json::real(*value));
		}
	};
	text("title", reader.string("title"));
	text("display", reader.choice("display", kNoteDisplays));
	text("prefix", reader.string("prefix"));
	text("suffix", reader.string("suffix"));
	text("alignment", reader.choice("alignment", kNoteAlignments));
	if (std::optional<std::int64_t> columns = reader.integer("columns", 1, kMaxNoteColumns)) {
		request.values.set("columns", Json::integer(*columns));
	}
	real("title_size", request.values);
	real("text_size", request.values);
	real("width", request.geometry);
	real("indent", request.geometry);
	if (std::optional<std::vector<std::string>> notes = reader.strings("notes")) {
		Json list = Json::array();
		for (std::string &note : *notes) {
			// 空の本文は保存されるが、描画されず番号も付かない（Findings「General Notes」）。
			if (note.empty()) {
				reader.reject("notes に空の文字列があります");
			}
			list.push(Json::string(std::move(note)));
		}
		request.values.set("notes", std::move(list));
	}
}

Request readRequest(args::Reader &reader) {
	reader.onlyKnown({"document", "ref", "uuid", "layer", "x", "y", "title", "notes", "display",
	                  "prefix", "suffix", "alignment", "columns", "width", "indent", "title_size",
	                  "text_size"});
	Request request;
	request.document = readDocument(reader);
	readValues(reader, request);
	readTarget(reader, request);
	if (request.values.members().empty() && request.geometry.members().empty()) {
		reader.reject("変更する項目がありません");
	}
	return request;
}

// apply は前面にした図面で、本文と項目・幅とインデント・読み戻しの順に実行する。
Json apply(const Request &request, ScriptEngine &engine, const LayerNames &referencedLayers,
           ToolStatus &status) {
	constexpr std::string_view tool = kSetGeneralNotesSpec.name;
	Json write = Json::object({{"op", Json::string("write")}, {"set", request.values}});
	for (const Json::Member &member : request.target.members()) {
		write.set(member.first, member.second);
	}
	Json referenced = Json::array();
	for (std::string &name : referencedLayers()) {
		referenced.push(Json::string(std::move(name)));
	}
	if (!referenced.items().empty()) {
		write.set("referenced", std::move(referenced));
	}
	std::optional<Json> written = execute(engine, tool, write, status);
	if (!written) {
		return Json();
	}
	const Json uuid = *written->find("uuid");
	if (!request.geometry.members().empty()) {
		Json geometry = Json::object(
		    {{"op", Json::string("geometry")}, {"uuid", uuid}, {"set", request.geometry}});
		if (!execute(engine, tool, geometry, status)) {
			return Json();
		}
	}
	Json expect = request.values;
	for (const Json::Member &member : request.geometry.members()) {
		expect.set(member.first, member.second);
	}
	Json read = Json::object({{"op", Json::string("read")}, {"uuid", uuid}, {"expect", expect}});
	return execute(engine, tool, read, status).value_or(Json());
}

}

std::string notesScript(const Json &request) {
	std::string out;
	out.append(kScriptHead).append(base64(request.dump())).append(kScriptTail);
	out.append(kNotesMarker).append(kScriptEnd);
	return out;
}

Json generalNotes(const Json &args, Documents &docs, ScriptEngine &engine, ToolStatus &status) {
	args::Reader reader(args, kGeneralNotesSpec.name, status);
	reader.onlyKnown({});
	if (!reader.ok()) {
		return Json();
	}
	if (docs.list().empty()) {
		args::noDocument(status);
		return Json();
	}
	std::optional<Json> result = execute(engine, kGeneralNotesSpec.name,
	                                     Json::object({{"op", Json::string("read")}}), status);
	const Json *list = result ? result->find("general_notes") : nullptr;
	return list ? args::listResult("general_notes", *list) : Json();
}

Json setGeneralNotes(const Json &args, Documents &docs, ScriptEngine &engine,
                     const LayerNames &referencedLayers, ToolStatus &status) {
	args::Reader reader(args, kSetGeneralNotesSpec.name, status);
	const Request request = readRequest(reader);
	if (!reader.ok()) {
		return Json();
	}
	Json result;
	inFront(docs, request.document, kSetGeneralNotesSpec.name, "変更し", status, [&] {
		UndoGuard undo(engine, kSetGeneralNotesUndoName);
		result = apply(request, engine, referencedLayers, status);
		undo.close();
	});
	if (status.code != ErrorCode::None) {
		return Json();
	}
	Json out = Json::object({{"document", Json::string(request.document.path)}});
	for (const Json::Member &member : result.members()) {
		out.set(member.first, member.second);
	}
	return out;
}

}
