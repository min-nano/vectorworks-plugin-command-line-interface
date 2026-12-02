#include "core/Interop.h"

#include "core/Protocol.h"

#include <algorithm>
#include <exception>

namespace VwCli::core {

namespace {

bool segmentChar(char c) { return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_'; }

// Envelope は提供者の応答（docs/plugin/interop.md「応答」）を読み取ったもの。
struct Envelope {
	bool ok = false;
	// ok の場合の result（オブジェクト）。
	Json result;
	// 失敗の場合の code（invalid_args・internal）・error・detail（無ければ null）。
	std::string code;
	std::string error;
	Json detail;
};

// readEnvelope は提供者の応答を読み取る。規約に適合しなければ空で、reason に理由を書き込む。
// 未知のキーは無視する（通信規則「互換性」と同じ must-ignore）。
std::optional<Envelope> readEnvelope(const std::string &text, std::string &reason) {
	std::string error;
	std::optional<Json> json = Json::parse(text, protocol::kMaxNestingDepth, &error);
	if (!json) {
		reason = "応答を JSON として読めません（" + error + "）";
		return std::nullopt;
	}
	if (!json->isObject()) {
		reason = "応答がオブジェクトではありません";
		return std::nullopt;
	}
	const Json *ok = json->find("ok");
	if (!ok || !ok->isBool()) {
		reason = "応答の ok が真偽ではありません";
		return std::nullopt;
	}
	Envelope envelope;
	envelope.ok = ok->asBool();
	if (envelope.ok) {
		const Json *result = json->find("result");
		if (!result || !result->isObject()) {
			reason = "応答の result がオブジェクトではありません";
			return std::nullopt;
		}
		envelope.result = *result;
		return envelope;
	}
	const Json *code = json->find("code");
	if (!code || !code->isString() ||
	    (code->asString() != protocol::kCodeInvalidArgs &&
	     code->asString() != protocol::kCodeInternal)) {
		reason = "応答の code が invalid_args・internal のいずれでもありません";
		return std::nullopt;
	}
	const Json *message = json->find("error");
	if (!message || !message->isString()) {
		reason = "応答の error が文字列ではありません";
		return std::nullopt;
	}
	envelope.code = code->asString();
	envelope.error = message->asString();
	if (const Json *detail = json->find("detail")) {
		if (!detail->isObject()) {
			reason = "応答の detail がオブジェクトではありません";
			return std::nullopt;
		}
		envelope.detail = *detail;
	}
	return envelope;
}

std::string requestText(std::string_view tool, const Json *args) {
	Json request = Json::object({{"tool", Json::string(std::string(tool))}});
	if (args) {
		request.set("args", *args);
	}
	return request.dump();
}

std::optional<ToolKind> kindOf(const std::string &name) {
	if (name == protocol::kKindRead) {
		return ToolKind::Read;
	}
	if (name == protocol::kKindWrite) {
		return ToolKind::Write;
	}
	if (name == protocol::kKindApp) {
		return ToolKind::App;
	}
	return std::nullopt;
}

ProviderListing invalid(std::string error) {
	ProviderListing listing;
	listing.state = ProviderState::Invalid;
	listing.error = std::move(error);
	return listing;
}

// readTools は一覧の result を読み取る。規約に適合しなければ Invalid を返す。
ProviderListing readTools(const Json &result) {
	const Json *tools = result.find("tools");
	if (!tools || !tools->isArray()) {
		return invalid("一覧の tools が配列ではありません");
	}
	ProviderListing listing;
	listing.state = ProviderState::Listed;
	std::vector<std::string> seen;
	for (const Json &entry : tools->items()) {
		const Json *name = entry.find("name");
		const Json *description = entry.find("description");
		const Json *schema = entry.find("inputSchema");
		if (!name || !name->isString() || !validToolName(name->asString())) {
			return invalid(
			    "一覧に name が綴り [a-z0-9_]+(\\.[a-z0-9_]+)* を満たさないツールがあります");
		}
		const std::string &toolName = name->asString();
		if (std::ranges::find(seen, toolName) != seen.end()) {
			return invalid("一覧に同じ名前のツールが 2 つあります: " + toolName);
		}
		seen.push_back(toolName);
		if (!description || !description->isString()) {
			return invalid("ツール " + toolName + " の description が文字列ではありません");
		}
		if (!schema || !schema->isObject()) {
			return invalid("ツール " + toolName + " の inputSchema がオブジェクトではありません");
		}
		// kind を示さないツールは write とする（図面を変更するかを判別できないため。
		// docs/design.md「他のプラグインのツール」）。read・write・app 以外を示したものは掲載しない
		// （未知の値を既定値に読み替えない。通信規則「互換性」）。
		ToolKind kind = ToolKind::Write;
		if (const Json *kindJson = entry.find("kind")) {
			if (!kindJson->isString()) {
				return invalid("ツール " + toolName + " の kind が文字列ではありません");
			}
			std::optional<ToolKind> known = kindOf(kindJson->asString());
			if (!known) {
				continue;
			}
			kind = *known;
		}
		listing.tools.push_back(ProviderTool{toolName, description->asString(), *schema, kind});
	}
	return listing;
}

}

bool validProviderName(std::string_view name) {
	return !name.empty() && std::ranges::all_of(name, segmentChar);
}

bool validToolName(std::string_view name) {
	bool segmentStart = true;
	for (char c : name) {
		if (c == '.') {
			if (segmentStart) {
				return false;
			}
			segmentStart = true;
		} else if (segmentChar(c)) {
			segmentStart = false;
		} else {
			return false;
		}
	}
	return !segmentStart;
}

std::string routineName(std::string_view provider) {
	return std::string(kRoutinePrefix) + std::string(provider);
}

std::string_view providerStateName(ProviderState state) {
	switch (state) {
	case ProviderState::Listed:
		return "listed";
	case ProviderState::Absent:
		return "absent";
	case ProviderState::Invalid:
		return "invalid";
	case ProviderState::Busy:
		return "busy";
	}
	return "invalid";
}

ProviderListing listProvider(ProviderLink &link, std::string_view provider) {
	try {
		std::optional<std::string> text =
		    link.call(routineName(provider), requestText(kProviderTools, nullptr));
		if (!text) {
			return ProviderListing{};
		}
		std::string reason;
		std::optional<Envelope> envelope = readEnvelope(*text, reason);
		if (!envelope) {
			return invalid(reason);
		}
		if (!envelope->ok) {
			return invalid("一覧の問い合わせが失敗しました（" + envelope->code + ": " +
			               envelope->error + "）");
		}
		return readTools(envelope->result);
	} catch (const std::exception &exception) {
		return invalid(std::string("一覧の問い合わせの中で例外が起きました: ") + exception.what());
	} catch (...) {
		return invalid("一覧の問い合わせの中で例外が起きました");
	}
}

std::optional<ProviderTarget> providerTarget(std::string_view name,
                                             std::span<const std::string_view> providers) {
	std::size_t dot = name.find('.');
	if (dot == std::string_view::npos || !validToolName(name)) {
		return std::nullopt;
	}
	std::string_view provider = name.substr(0, dot);
	if (std::ranges::find(providers, provider) == providers.end()) {
		return std::nullopt;
	}
	return ProviderTarget{provider, name.substr(dot + 1)};
}

Json callProvider(ProviderLink &link, std::string_view provider, std::string_view tool,
                  const Json &args, ToolStatus &status) {
	auto fail = [&](std::string message, std::string_view reason) {
		status.code = ErrorCode::Internal;
		status.message = std::move(message);
		status.detail = Json::object({{"reason", Json::string(std::string(reason))}});
		return Json();
	};
	std::optional<std::string> text = link.call(routineName(provider), requestText(tool, &args));
	if (!text) {
		return fail("提供者 " + std::string(provider) + " を呼び出せませんでした",
		            "provider_unavailable");
	}
	std::string reason;
	std::optional<Envelope> envelope = readEnvelope(*text, reason);
	if (!envelope) {
		return fail("提供者 " + std::string(provider) + " の" + reason,
		            "provider_invalid_response");
	}
	if (envelope->ok) {
		return std::move(envelope->result);
	}
	status.code =
	    envelope->code == protocol::kCodeInvalidArgs ? ErrorCode::InvalidArgs : ErrorCode::Internal;
	status.message = std::move(envelope->error);
	status.detail = std::move(envelope->detail);
	return Json();
}

}
