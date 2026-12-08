#include "core/Serve.h"

#include "core/Interop.h"
#include "core/Protocol.h"

#include <algorithm>
#include <cstdio>
#include <exception>
#include <optional>
#include <random>
#include <string>
#include <utility>
#include <vector>

namespace VwCli::core {

namespace {

Json success(Json result) {
	return Json::object({{"ok", Json::boolean(true)}, {"result", std::move(result)}});
}

// failure は失敗の応答。detail はツールが返した失敗の詳細で、null なら付けない（通信規則
// 「応答」）。
Json failure(std::string_view code, std::string message, Json detail = Json()) {
	Json response = Json::object({{"ok", Json::boolean(false)},
	                              {"code", Json::string(std::string(code))},
	                              {"error", Json::string(std::move(message))}});
	if (!detail.isNull()) {
		response.set("detail", std::move(detail));
	}
	return response;
}

// staleSession は、付与されたセッション ID が現在の占有のものでない場合の応答。
Json staleSession() {
	return failure(protocol::kCodeNoSession,
	               "要求のセッション ID は現在の占有のものではありません（占有が終了したか、"
	               "Vectorworks が再起動されました）");
}

// occupied は、他の呼び出し元が占有している場合の応答。
Json occupied() { return failure(protocol::kCodeOccupied, "他の呼び出し元が占有しています"); }

// toolDefect は、ツールの定義か返した値が通信規則に適合しない場合の文言
// （ツールの不具合。internal で応答する）。
std::string toolDefect(std::string_view name, std::string_view what) {
	return "ツール " + std::string(name) + " の " + std::string(what);
}

struct Request {
	std::string tool;
	Json args;
	// 空なら占有のセッション ID を付与していない（null と空の文字列も省略と同様）。
	std::string session;
};

// readRequest は要求を読み取る（通信規則「要求」）。読み取れなければ空で、reason に理由を書き込む。
// キーは大文字と小文字を区別して照合し、未知のキーは無視する。
std::optional<Request> readRequest(const std::string &text, std::string &reason) {
	if (text.size() > protocol::kMaxRequestBytes) {
		reason =
		    "要求が大きすぎます（上限 " + std::to_string(protocol::kMaxRequestBytes) + " バイト）";
		return std::nullopt;
	}
	std::string error;
	std::optional<Json> json = Json::parse(text, protocol::kMaxNestingDepth, &error);
	if (!json) {
		reason = "要求を JSON として解釈できません（" + error + "）";
		return std::nullopt;
	}
	if (!json->isObject()) {
		reason = "要求がオブジェクトではありません";
		return std::nullopt;
	}
	Request request;
	const Json *tool = json->find("tool");
	if (!tool || !tool->isString() || tool->asString().empty()) {
		reason = "tool が空でない文字列ではありません";
		return std::nullopt;
	}
	request.tool = tool->asString();
	const Json *args = json->find("args");
	if (!args || args->isNull()) {
		request.args = Json::object();
	} else if (args->isObject()) {
		request.args = *args;
	} else {
		reason = "args がオブジェクトではありません";
		return std::nullopt;
	}
	if (const Json *session = json->find("session"); session && !session->isNull()) {
		if (!session->isString()) {
			reason = "session が文字列ではありません";
			return std::nullopt;
		}
		request.session = session->asString();
	}
	return request;
}

// newSession は占有のセッション ID を生成する。綴りは id と同じで、先頭の時刻に推測されにくい
// 乱数を続ける。
std::string newSession(std::int64_t nowNanos) {
	std::random_device random;
	std::uint64_t bits = (static_cast<std::uint64_t>(random()) << 32) | random();
	char text[64];
	std::snprintf(text, sizeof text, "%019lld-%016llx",
	              static_cast<long long>(std::max<std::int64_t>(nowNanos, 0)),
	              static_cast<unsigned long long>(bits));
	return text;
}

const Tool *findTool(std::span<const Tool> tools, const std::string &name) {
	auto found = std::ranges::find(tools, std::string_view(name), &Tool::name);
	return found == tools.end() ? nullptr : &*found;
}

// toolsList は予約ツール @tools の結果（通信規則「予約ツール」）。providers
// が有れば、提供者の記述を 読んで <提供者>.<名前> で掲載し、記述を読んだ結果を providers に含める
// （docs/plugin/interop.md「ツールの一覧」）。
std::optional<Json> toolsList(std::span<const Tool> tools, Providers providers,
                              std::string &reason) {
	Json list = Json::array();
	for (const Tool &tool : tools) {
		std::optional<Json> schema = Json::parse(tool.inputSchema, protocol::kMaxNestingDepth);
		if (!schema) {
			reason = toolDefect(tool.name, "inputSchema を JSON として解釈できません");
			return std::nullopt;
		}
		list.push(Json::object({{"name", Json::string(std::string(tool.name))},
		                        {"description", Json::string(tool.description)},
		                        {"inputSchema", std::move(*schema)},
		                        {"kind", Json::string(std::string(kindName(tool.kind)))}}));
	}
	Json result = Json::object({{"protocol", Json::integer(protocol::kVersion)}});
	if (!providers.catalog) {
		result.set("tools", std::move(list));
		return result;
	}
	// 提供者の記述はファイルの読み取りのみで、SDK を呼び出さない（終了の依頼の最中も掲載する）。
	std::vector<ProviderListing> listings = listProviders(*providers.catalog);
	for (const ProviderListing &listing : listings) {
		for (const ProviderTool &tool : listing.tools) {
			list.push(providerToolJson(tool));
		}
	}
	result.set("tools", std::move(list));
	result.set("providers", providerStatesJson(listings));
	return result;
}

// refuseOutsideSession は、占有の中でのみ呼び出せる要求（@session_end・種類 Write と App）を、
// 現在の占有 current と照合する（通信規則「占有」の表）。拒否する場合は応答を返す。
std::optional<Json> refuseOutsideSession(const std::string &current, const Request &request) {
	if (current.empty()) {
		if (!request.session.empty()) {
			return staleSession();
		}
		return failure(protocol::kCodeNoSession, request.tool + " は占有の中でのみ呼び出せます");
	}
	if (request.session != current) {
		return occupied();
	}
	return std::nullopt;
}

// ToolReply はツールを実行した結果。応答と、終了の依頼（ツールが成功して設定した場合のみ真）。
struct ToolReply {
	Json response;
	bool quit = false;
};

// runTool はツールを実行して応答を返す（通信規則「応答」）。1 つのツールの失敗でブリッジを停止
// させないよう、例外はここで捕捉する。
// run はツールの内容を呼び出す（Json run(ToolStatus &)。本プラグインのツールと提供者のツールで
// 共通に使用する）。name は不具合の文言に含めるツールの名前。
template <typename Run> ToolReply runTool(std::string_view name, Run &&run) {
	ToolStatus status;
	Json result;
	try {
		result = std::forward<Run>(run)(status);
	} catch (const std::exception &exception) {
		return {failure(protocol::kCodeInternal,
		                std::string("ツールの中で例外が発生しました: ") + exception.what())};
	} catch (...) {
		return {failure(protocol::kCodeInternal, "ツールの中で例外が発生しました")};
	}
	// 終了の依頼は、ツールが成功した場合のみ発行する（失敗した quit は終了を依頼しない）。
	// 種類では決定しない。
	if (status.code != ErrorCode::None) {
		// detail は JSON のオブジェクト（通信規則「応答」）。オブジェクトでない値は
		// ツールの不具合として internal で応答し、detail を付けない。
		if (!status.detail.isNull() && !status.detail.isObject()) {
			return {failure(protocol::kCodeInternal,
			                toolDefect(name, "detail がオブジェクトではありません"))};
		}
		std::string_view code = status.code == ErrorCode::InvalidArgs ? protocol::kCodeInvalidArgs
		                                                              : protocol::kCodeInternal;
		return {failure(code, std::move(status.message), std::move(status.detail))};
	}
	// result は必ずオブジェクト（通信規則「応答」）。値を返さないツールは {} にする。
	// オブジェクトでない値はツールの不具合として internal で応答し、失敗であるため終了を依頼しない
	// （失敗の終了コードを受け取った呼び出し元が、終了しつつある Vectorworks に対して動作しない
	// ように）。
	if (result.isNull()) {
		result = Json::object();
	} else if (!result.isObject()) {
		return {
		    failure(protocol::kCodeInternal, toolDefect(name, "結果がオブジェクトではありません"))};
	}
	return {success(std::move(result)), status.quit};
}

}

std::string_view kindName(ToolKind kind) {
	switch (kind) {
	case ToolKind::Read:
		return protocol::kKindRead;
	case ToolKind::Write:
		return protocol::kKindWrite;
	case ToolKind::App:
		return protocol::kKindApp;
	}
	return protocol::kKindWrite;
}

Server::Server(std::string spoolDir)
    : bridge_(std::move(spoolDir)),
      internalFailure_(
          failure(protocol::kCodeInternal, "要求の処理の中で例外が発生しました").dump()),
      nestedRefusal_(
          failure(protocol::kCodeBusy, "他の要求を処理している最中なので実行しませんでした")
              .dump()) {}

ServeResult Server::serve(std::span<const Tool> tools, std::int64_t nowNanos, Activity activity,
                          Startup startup, Providers providers) {
	ServeResult result;
	if (serving_) {
		refuseAll();
		return result;
	}
	// 保持しているロックのファイルが削除されたら（rm でスプールを削除されたなど）、
	// 呼び出し元からは停止中に見える。手放して、スプールを作成し直して取得する
	// （Vectorworks を再起動しなくても受付処理に戻るように）。移動されたのみならば
	// 保持し続ける（install・uninstall は、移動したロックで実行中の Vectorworks を
	// 検出する。Finder でゴミ箱へ入れることも移動である）。
	if (bridge_.locked() && bridge_.lockRemoved()) {
		bridge_.unlock();
	}
	if (!bridge_.locked()) {
		if (!bridge_.prepare(result.message)) {
			result.phase = Phase::Error;
			return result;
		}
		switch (bridge_.lock(result.message)) {
		case files::Lock::Result::Taken:
			bridge_.sweep();
			break;
		case files::Lock::Result::Busy:
			result.phase = Phase::Waiting;
			return result;
		case files::Lock::Result::Failed:
			result.phase = Phase::Error;
			return result;
		}
	}
	// ツールの中で Vectorworks がイベントを処理すると、この回の途中で再度 serve が呼び出されうる。
	// 戻る際（例外で抜ける場合も）に解除する。
	ScopedFlag serving(serving_);
	for (const std::string &id : bridge_.poll()) {
		// 要求ごとに例外を捕捉する（取り出した要求に応答せずに、
		// 残りの要求を次の回へ残さないように）。held が要求を削除した後に
		// 例外を送出したら（待機標識の確認・no_wait の応答の途中）、
		// 実行していないことを internal で応答する（応答しなければ、
		// 呼び出し元は「実行されたかもしれない」で終了する）。削除する前
		// ならば、要求は残っているため、次の回に処理する。
		bool taken = false;
		std::optional<std::string> text;
		try {
			text = held(id, taken);
		} catch (...) {
			if (taken) {
				replyQuietly(id, internalFailure_);
			}
			continue;
		}
		if (!text) {
			continue;
		}
		// 要求は既に削除したため、ここで例外が送出されると誰も応答しない（呼び出し元は
		// 「実行されたかもしれない」で終了する）。ツールの外（セッション ID の乱数・メモリの不足
		// など）で送出された例外も internal で応答する。catch の中では確保しない（事前に書き出した
		// 応答を指すのみ）。応答を書き込む reply はパスを構築するため確保する。そこでも
		// 確保できなければ、書き込めなかったものとし（replyQuietly）、この要求には応答しない。
		Outcome outcome;
		const std::string *body = nullptr;
		try {
			outcome = answer(*text, tools, nowNanos, activity, startup, providers);
			body = &outcome.body;
		} catch (...) {
			// answer は状態を変更しない（Serve.h）。outcome も代入されていない。
			body = &internalFailure_;
		}
		// 占有のセッション ID と終了の依頼は、応答を書き込めた場合のみ反映する（Serve.h。通信規則
		// 「占有」）。書き込みの途中で例外を送出した場合（パスを構築する際の
		// メモリの不足など）も、書き込めなかったものとして扱い、残りの要求を
		// 処理する。
		if (!replyQuietly(id, *body)) {
			continue;
		}
		if (outcome.session) {
			session_ = std::move(*outcome.session);
		}
		if (outcome.quit) {
			result.quit = true;
			break;
		}
	}
	return result;
}

bool Server::replyQuietly(const std::string &id, const std::string &body) {
	try {
		fault("reply");
		return bridge_.reply(id, body);
	} catch (...) {
		return false;
	}
}

std::optional<std::string> Server::held(const std::string &id, bool &taken) {
	std::optional<std::string> text = bridge_.take(id);
	if (!text) {
		return std::nullopt;
	}
	taken = true;
	fault("held");
	// 削除した直後、実行する前に、呼び出し元が待機しているかを確認する（通信規則「待機標識」）。
	switch (bridge_.waitState(id)) {
	case files::WaitState::Released:
		bridge_.removeWait(id);
		return std::nullopt;
	case files::WaitState::Missing:
		bridge_.reply(id, failure(protocol::kCodeNoWait,
		                          "待機標識（" + id + ".wait）が存在しないので実行しませんでした")
		                      .dump());
		return std::nullopt;
	case files::WaitState::Unknown:
		// 待機しているか否かが不明であるため、存在しない場合と同じく実行しない側に倒す。
		bridge_.reply(id, failure(protocol::kCodeNoWait,
		                          "待機標識（" + id + ".wait）を確認できないので実行しませんでした")
		                      .dump());
		return std::nullopt;
	case files::WaitState::Held:
		break;
	}
	return text;
}

void Server::refuseAll() {
	// 入れ子の回は、ツールの SDK 呼び出しが処理するイベントの中で実行される。例外を外へ送出すると
	// SDK と Vectorworks のフレームを越えて巻き戻るため、ここで捕捉する。
	std::vector<std::string> ids;
	try {
		fault("refuse");
		ids = bridge_.poll();
	} catch (...) {
		// 列挙できなければ、要求は配置したままであり、外の回か次の周期処理が扱う。
		return;
	}
	for (const std::string &id : ids) {
		// 要求ごとに例外を捕捉する（1 件の例外で、残りの要求を拒否せずに外の回へ
		// 残さないように）。取り出した後に例外が送出されても、実行はしていないため、
		// 同じく busy で応答する（応答しなければ、呼び出し元は「実行されたかも
		// しれない」で終了する）。取り出す前ならば、要求は残っているため、外の回か
		// 次の周期処理が扱う。応答を書き込めなければ（replyQuietly）、その要求には
		// 応答しない。
		bool taken = false;
		try {
			if (held(id, taken)) {
				replyQuietly(id, nestedRefusal_);
			}
		} catch (...) {
			if (taken) {
				replyQuietly(id, nestedRefusal_);
			}
		}
	}
}

Server::Outcome Server::answer(const std::string &text, std::span<const Tool> tools,
                               std::int64_t nowNanos, Activity activity, Startup startup,
                               Providers providers) {
	auto respond = [](const Json &response, bool quit = false) {
		Outcome outcome;
		outcome.body = response.dump();
		outcome.quit = quit;
		return outcome;
	};
	std::string reason;
	std::optional<Request> request = readRequest(text, reason);
	if (!request) {
		return respond(failure(protocol::kCodeInvalidRequest, reason));
	}

	const std::string &name = request->tool;
	if (name == protocol::kToolTools) {
		std::optional<Json> list = toolsList(tools, providers, reason);
		if (!list) {
			return respond(failure(protocol::kCodeInternal, reason));
		}
		return respond(success(std::move(*list)));
	}
	if (name == protocol::kToolSessionStart) {
		if (!session_.empty()) {
			return respond(occupied());
		}
		if (!request->session.empty()) {
			return respond(staleSession());
		}
		std::string session = newSession(nowNanos);
		Outcome outcome = respond(success(Json::object({{"session", Json::string(session)}})));
		outcome.session = std::move(session);
		return outcome;
	}
	if (name == protocol::kToolSessionEnd) {
		if (std::optional<Json> refusal = refuseOutsideSession(session_, *request)) {
			return respond(*refusal);
		}
		Outcome outcome = respond(success(Json::object({{"ended", Json::boolean(true)}})));
		outcome.session = std::string();
		return outcome;
	}

	// 他のプラグインのツール（<提供者>.<名前>）は、提供者の記述から探す。本プラグインのツールは
	// 名前に . を含まないので、両者は重ならない。
	const Tool *tool = findTool(tools, name);
	std::vector<ProviderListing> listings;
	const ProviderTool *external = nullptr;
	if (!tool && providers.catalog && name.find('.') != std::string::npos) {
		listings = listProviders(*providers.catalog);
		external = findProviderTool(listings, name);
	}
	std::optional<ToolKind> kind;
	if (tool) {
		kind = tool->kind;
	} else if (external) {
		kind = external->kind;
	}
	// 一覧に無いツールと種類 Read のツールは占有と照合しない（図面を変更しないため、占有している
	// 呼び出し元の作業と混在しない）。
	if (kind && *kind != ToolKind::Read) {
		if (std::optional<Json> refusal = refuseOutsideSession(session_, *request)) {
			return respond(*refusal);
		}
	}
	// 一覧に無いツールは、終了の依頼の処理中も unknown_tool で応答する（SDK を呼び出さない。綴りの
	// 誤りを、呼び出し直せば通過するかのような busy で返さない）。
	if (!kind) {
		return respond(failure(protocol::kCodeUnknownTool, "未知のツールです: " + name));
	}
	// 終了の依頼の処理中は、一覧のツールを全て拒否する（種類 Read と ping も、他のプラグインの
	// ツールも）。終了の呼び出しの途中で、ツールに SDK を呼び出させないため。SDK を呼び出さない
	// 3 つのツール（上の @tools・@session_start・@session_end）は応答する。占有との照合が先。
	if (activity == Activity::Quitting) {
		return respond(failure(protocol::kCodeBusy,
		                       "Vectorworks に終了を依頼している最中なので実行しませんでした"));
	}
	// Vectorworks 自身のモーダルのダイアログの最中も同様に拒否する（ダイアログの最中にツールが
	// 図面を変更・終了を依頼すると、異常終了する・依頼が失われる。#183・#189）。ダイアログは
	// CLI の dialog で確認し、押せる（vw2026・vw2025 のいずれも）。
	if (activity == Activity::Modal) {
		return respond(
		    failure(protocol::kCodeBusy,
			        "Vectorworks がモーダルのダイアログを表示しているので実行しませんでした"
			        "（CLI の dialog list で確認できます）"));
	}

	ToolReply reply;
	if (tool) {
		const ToolContext context{inSession(), startup};
		reply = runTool(tool->name, [&](ToolStatus &status) {
			return tool->run(request->args, context, status);
		});
	} else if (providers.link) {
		reply = runTool(name, [&](ToolStatus &status) {
			return callProviderTool(*providers.link, *external, request->args, status);
		});
	} else {
		reply.response = failure(protocol::kCodeInternal,
		                         "他のプラグインのツールを呼び出す手段がありません: " + name,
		                         Json::object({{"reason", Json::string("provider_unavailable")}}));
	}
	// ツールは既に実行したため、ここで例外が送出されると、実行した要求に internal で応答することに
	// なる（回避できない。応答を書き出すための確保のみが残る）。
	return respond(reply.response, reply.quit);
}

}
