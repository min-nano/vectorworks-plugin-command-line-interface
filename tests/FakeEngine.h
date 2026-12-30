#pragma once

// 擬似 ScriptEngine（Python のエンジンと undo の記録の代替）。run_script と一般注記のツールの
// テストが共に使用する。

#include "FakeDocuments.h"

#include "core/ScriptTools.h"

#include <deque>
#include <functional>
#include <stdexcept>
#include <string>
#include <string_view>
#include <vector>

namespace VwCli::test {

// FakeEngine は Python のエンジンと undo の記録を模倣し、呼び出した順を docs.calls に記録する
// （前面の切り替えと undo の記録・実行の順を 1 つの列で検証するため）。
class FakeEngine : public core::ScriptEngine {
public:
	explicit FakeEngine(FakeDocuments &docs) : docs_(docs) {}

	core::EngineRun output;
	// 実行ごとの結果（先頭から順に使用する）。空になれば output を返す。
	std::deque<core::EngineRun> outputs;
	bool runThrows = false;
	// undo の記録を閉じる呼び出しが例外を送出する。
	bool endUndoThrows = false;
	std::string errorPath;
	// 実行の間に呼び出す（Error Output を書き換える場合など）。
	std::function<void()> duringRun;
	// 最後に実行した包み。
	std::string wrapped;
	// 実行した全ての包み（実行した順）。
	std::vector<std::string> sources;

	core::EngineRun run(const std::string &source) override {
		docs_.calls.emplace_back("run");
		wrapped = source;
		sources.push_back(source);
		if (duringRun) {
			duringRun();
		}
		if (runThrows) {
			throw std::runtime_error("no python");
		}
		if (!outputs.empty()) {
			core::EngineRun next = outputs.front();
			outputs.pop_front();
			return next;
		}
		return output;
	}
	void beginUndo(std::string_view name) override {
		docs_.calls.push_back("undo " + std::string(name));
	}
	void endUndo() override {
		docs_.calls.emplace_back("end undo");
		if (endUndoThrows) {
			throw std::logic_error("cannot end the undo event");
		}
	}
	std::string errorOutputPath() override { return errorPath; }

private:
	FakeDocuments &docs_;
};

}
