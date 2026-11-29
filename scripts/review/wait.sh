#!/usr/bin/env bash
# 自動レビュー（docs/review.md）の前に、PR の head に対する他のワークフロー（テスト・ビルド・整形・
# 検査）の完了を待機する。
#
# テストが失敗する変更をレビューしても、修正した後に再度レビューすることになるため、全てのワーク
# フローが成功してからレビューする。テストは複数のワークフローに分かれており、ワークフローを跨ぐ
# needs は記述できないため、ここで Actions の API から実行の状況を取得する。
#
# 対象は、HEAD_SHA に対する pull_request のイベントの実行の内、このワークフロー（review.yml）と
# EXCLUDE（空白で区切ったワークフローのパス。実行のパスに @<ref> が付く場合は、その前の部分で比較する）
# 以外のものである。PR が閉じられた場合に実行される
# cleanup-dev-release.yml は、テストではなく、再オープンした PR の同じ head にも残るため除く。同じ commit を
# 指す別の PR の実行は、この PR の結果ではないため、実行に PR が関連付けられていればその番号を含むものの
# みとし、関連付けられていなければ head のブランチが一致するもののみとする。但し、同じブランチから別の
# ベースへの PR が複数ある場合は区別できない（GitHub は head が一致する全ての PR を実行に関連付ける）。
# 同じワークフローの実行が複数ある場合（再実行・再オープン）は、最も新しいものを用いる。
# ready_for_review では他のワークフローは起動しないため、直前の push の実行を参照する。
#
# 待機の間に PR の head が変化した場合は moved とする（新しい head の実行がレビューする）。実行の作成を
# 待機するため、GRACE 秒が経過するまでは、全てが完了していても passed としない（実行が 1 つも見つから
# ない場合も同様）。
#
# 環境変数: GH_TOKEN・PR・HEAD_SHA（必須）、EXCLUDE・INTERVAL（秒。既定は 30）・LIMIT（秒。既定は 5400）・
# GRACE（秒。既定は 120）
#
# 結果は GITHUB_OUTPUT に result として渡す。
#
#   passed   全て成功した（success・skipped・neutral）
#   failed   失敗したものがある（名前を注記に出力する）
#   moved    PR の head が変化した
#   timeout  LIMIT 秒を経過しても完了しなかった
set -euo pipefail

: "${PR:?PR (the pull request number) is required}"
: "${HEAD_SHA:?HEAD_SHA (the head of the pull request) is required}"
repo="${GITHUB_REPOSITORY:?}"
run_id="${GITHUB_RUN_ID:?}"
interval="${INTERVAL:-30}"
limit="${LIMIT:-5400}"
grace="${GRACE:-120}"
exclude="$(jq -cn --arg paths "${EXCLUDE:-}" '$paths | split(" ") | map(select(. != ""))')"

result() {
	echo "result=$1"
	if [ -n "${GITHUB_OUTPUT:-}" ]; then
		echo "result=$1" >>"$GITHUB_OUTPUT"
	fi
	exit 0
}

# PR の head が HEAD_SHA から変化していれば moved として終了する。head のブランチの名前を branch に
# 格納する（同じ commit を指す別の PR の実行を除くため）。
# 取得に失敗した場合はコード 1 で戻る。
check_head() {
	head="$(gh api "repos/$repo/pulls/$PR" --jq '.head.sha + " " + .head.ref')" || return 1
	current="${head%% *}"
	branch="${head#* }"
	if [ "$current" != "$HEAD_SHA" ]; then
		echo "::notice::the head of PR #${PR} moved from ${HEAD_SHA} to ${current};" \
			"the run for the new head reviews it"
		result moved
	fi
}

# このワークフローの ID（対象から除く）。一時的な失敗では停止せず、取得し直す。
started="$(date +%s)"
until workflow_id="$(gh api "repos/$repo/actions/runs/$run_id" --jq .workflow_id)"; do
	if [ $(($(date +%s) - started)) -ge "$limit" ]; then
		echo "::error::could not get the workflow of this run within ${limit}s"
		result timeout
	fi
	echo "::warning::could not get the workflow of this run; retrying in ${interval}s"
	sleep "$interval"
done

# GitHub の API の一時的な失敗では停止せず、次の間隔で取得し直す（最長 90 分の待機の間の 1 回の失敗で、
# レビューを中止しないため）。LIMIT 秒を経過した場合は timeout とする。
retry_later() {
	echo "::warning::could not get the state from the GitHub API; retrying in ${interval}s"
	if [ $(($(date +%s) - started)) -ge "$limit" ]; then
		echo "::error::workflows for ${HEAD_SHA} did not complete within ${limit}s"
		result timeout
	fi
	sleep "$interval"
}

while true; do
	if ! check_head; then
		retry_later
		continue
	fi

	# ワークフローごとに最も新しい実行を 1 つずつ取り出し、名前・状態・結論を 1 行ずつ出力する。
	if ! runs="$(gh api --paginate "repos/$repo/actions/runs?head_sha=$HEAD_SHA&event=pull_request&per_page=100" |
		jq -s -r --argjson self "$workflow_id" --argjson exclude "$exclude" --arg branch "$branch" \
			--argjson pr "$PR" \
			'[.[].workflow_runs[]
				| select(.workflow_id != $self
					and (if (.pull_requests // []) != [] then any(.pull_requests[]; .number == $pr)
						else .head_branch == $branch end)
					and ((.path // "") | split("@")[0] | IN($exclude[]) | not))]
			| group_by(.workflow_id) | map(max_by(.created_at))[]
			| "\(.name)\t\(.status)\t\(.conclusion // "")"')"; then
		retry_later
		continue
	fi
	# runs が空の場合も <<< は空の 1 行を渡すため、空の行（NF が 0）は除く。
	pending="$(awk -F '\t' 'NF && $2 != "completed" { print "  " $1 " (" $2 ")" }' <<<"$runs")"
	elapsed=$(($(date +%s) - started))

	# 全ての実行が作成される前に完了と判断しないよう、GRACE 秒が経過するまでは完了としない（早く終了した
	# ワークフローのみが見えている間に、他のワークフローの実行が作成されていないことがあるため）。
	# 完了して成功しなかったものがあれば、他の完了を待たずに failed とする（遅いワークフローの完了まで
	# 待機して、同じ PR の後の実行を待たせないため）。GRACE 秒の経過は待つ（head の確認のため）。
	failed="$(awk -F '\t' '$2 == "completed" && $3 != "success" && $3 != "skipped" && $3 != "neutral" { print $1 " (" $3 ")" }' <<<"$runs")"
	if [ -n "$failed" ] && [ "$elapsed" -ge "$grace" ]; then
		pending=""
	fi
	if [ -n "$runs" ] && [ -z "$pending" ] && [ "$elapsed" -ge "$grace" ]; then
		if [ -n "$failed" ]; then
			# 取得の間に push された場合、古い head の実行は取り消される（cancelled）。失敗ではなく
			# moved とするため、head を確認し直す（確認に失敗した場合は、次の間隔で取得し直す）。
			if ! check_head; then
				retry_later
				continue
			fi
			echo "::notice::workflows for ${HEAD_SHA} did not succeed:" \
				"$(paste -sd ',' <<<"$failed"); the review is skipped"
			result failed
		fi
		echo "all workflows for ${HEAD_SHA} succeeded:"
		cut -f 1 <<<"$runs"
		result passed
	fi
	if [ -z "$runs" ] && [ "$elapsed" -ge "$grace" ]; then
		echo "::warning::no other workflow runs for ${HEAD_SHA} after ${grace}s; reviewing anyway"
		result passed
	fi
	if [ "$elapsed" -ge "$limit" ]; then
		echo "::error::workflows for ${HEAD_SHA} did not complete within ${limit}s"
		result timeout
	fi
	if [ -n "$runs" ] && [ -z "$pending" ]; then
		echo "all workflows completed; waiting until ${grace}s have passed for runs not created yet (${elapsed}s)"
	else
		echo "waiting for workflows (${elapsed}s):"
		printf '%s\n' "${pending:-  (none yet)}"
	fi
	sleep "$interval"
done
