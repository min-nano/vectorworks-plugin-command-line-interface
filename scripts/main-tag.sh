#!/bin/sh
# main のリリースのタグを生成する（docs/plugin/identifiers.md）。リポジトリの直下の VERSION に記述した版を
# 基に、セマンティック バージョニングの形式で付与する。
#
# - VERSION がプレリリース（例 0.1.0-alpha）ならば <VERSION>.<N>（例 0.1.0-alpha.3）。N は VERSION が現在の
#   値になったコミットから HEAD までの、first-parent のコミットの数（そのコミットを含む）。main は
#   マージキューの squash でのみ更新されるため、main のコミットごとに 1 ずつ増え、VERSION を別の値に変更
#   すると 1 に戻る。値を変更しないコミット（改行のみの変更）は起点にしない。セマンティック
#   バージョニングでは数字の識別子を数値で比較するため、alpha.10 は alpha.9 より新しい。
#   main の待機中の実行は後の push に置き換えられる（ci.yml の concurrency）ため、番号は飛ぶことがある。
# - VERSION がプレリリースでない（例 0.1.0）ならば VERSION をそのまま付与する。タグが別のコミットに既に
#   存在すれば停止する（タグは再利用しない。docs/registry.md「名前・タグ・ターゲット」）。次の版の
#   プレリリース（例 0.1.1-alpha）へ VERSION を変更する。
# - 生成したタグが別のコミットに既に存在する場合と、同じ VERSION のより大きな番号のタグが HEAD の子孫では
#   ない別のコミットに存在する場合（以前に使用した値へ VERSION を戻した場合など）は停止する。HEAD の子孫に
#   あるもの（古い main のビルドを再実行した場合の、後の main のタグ）は重複としない。
# - タグはレジストリの上限の 128 文字以内とする（docs/registry.md「名前・タグ・ターゲット」）。
#
# main の push のビルドがタグを生成し、マージキューのビルドは引数 --check で検査のみを行う（マージの後に
# main のビルドが停止する変更を、マージの前に止めるため）。--check では、正式な版の VERSION がそのコミット
# より前に既に存在すれば（その版のタグがまだ公開されていなくても）停止する（正式な版は VERSION をその値に
# 変更したコミットのみが持ち、後続の PR は VERSION を次の版のプレリリースへ変更する）。正式な版から
# VERSION を変更するコミットも、その版のタグがまだ無ければ停止する（正式な版を公開しないまま先へ進まない
# ため）。N の算出に履歴とタグが必要なため、全てを取得した checkout で実行する（fetch-depth: 0）。同じ
# コミットからは同じタグを生成する（ビルドの再実行は同じタグを指す）。テストは scripts/main-tag_test.sh
# （build.yml の meta が PR とマージキューで実行する）。
#
#   scripts/main-tag.sh [--check]
set -eu

check=false
case "${1-}" in
'') ;;
--check) check=true ;;
*)
	echo "usage: main-tag.sh [--check]" >&2
	exit 2
	;;
esac

if [ "$(git rev-parse --is-shallow-repository)" = true ]; then
	echo "main-tag.sh: the checkout is shallow; fetch the full history (fetch-depth: 0)" >&2
	exit 1
fi
# value は、コミット $1 の VERSION の値（CR と末尾の改行を除く。BSD の sed は \r を解釈しないため、
# tr で除く）。
value() {
	git show "$1:VERSION" 2>/dev/null | tr -d '\r' || true
}
version="$(value HEAD)"
# 版は <major>.<minor>.<patch> と、任意のプレリリースの識別子（. で区切った英数字と -。数字のみの識別子は
# 先頭に 0 を付けない）のみを許容する（セマンティック バージョニングの規則で、git の ref 名とレジストリの
# タグに使用できる文字に収まる）。1 行のみとする（grep は行ごとに照合するため、行数を先に確かめる）。
number='(0|[1-9][0-9]*)'
identifier='(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)'
if [ "$(printf '%s\n' "$version" | wc -l)" -ne 1 ] ||
	! printf '%s\n' "$version" | grep -Eq "^$number\\.$number\\.$number(-$identifier(\\.$identifier)*)?\$"; then
	echo "main-tag.sh: VERSION \"$version\" is not <major>.<minor>.<patch>[-<prerelease>] on one line" >&2
	exit 1
fi
# VERSION を変更した first-parent のコミットを新しい順に辿り、値が現在と同じである間を遡った最も古い
# コミットを起点とする。
since=""
for commit in $(git log --first-parent --format=%H HEAD -- VERSION); do
	if [ "$(value "$commit")" != "$version" ]; then
		break
	fi
	since="$commit"
done
if [ -z "$since" ]; then
	echo "main-tag.sh: VERSION is not committed" >&2
	exit 1
fi
n=$(($(git rev-list --count --first-parent "$since..HEAD") + 1))
head="$(git rev-parse HEAD)"
# tagged は、タグ $1 が存在すれば、それが指すコミットを出力して成功する。
tagged() {
	git rev-parse -q --verify "refs/tags/$1^{commit}"
}
short() {
	git rev-parse --short=7 "$1"
}
case "$version" in
*-*)
	tag="$version.$n"
	# 同じ VERSION のより大きな番号のタグは、HEAD の子孫（古い main のビルドを再実行した場合の、後の main
	# のタグ）に存在するものは重複としない。
	for other in $(git tag -l "$version.*"); do
		m="${other#"$version."}"
		case "$m" in
		'' | *[!0-9]*) continue ;;
		esac
		if [ "$m" -gt "$n" ] && at="$(tagged "$other")" &&
			! git merge-base --is-ancestor "$head" "$at"; then
			echo "main-tag.sh: the tag $other already points at $(short "$at")," \
				"so $tag would not be the newest; change VERSION to a value not used before" >&2
			exit 1
		fi
	done
	;;
*)
	tag="$version"
	if [ "$check" = true ] && [ "$since" != "$head" ]; then
		echo "main-tag.sh: VERSION $version is already set at $(short "$since");" \
			"change VERSION to the next prerelease (for example 0.1.1-alpha)" >&2
		exit 1
	fi
	;;
esac
if at="$(tagged "$tag")" && [ "$at" != "$head" ]; then
	echo "main-tag.sh: the tag $tag already points at $(short "$at");" \
		"change VERSION to a value not used before" >&2
	exit 1
fi
# 正式な版から VERSION を変更するコミットは、その版のタグが公開されるまでマージキューを通過させない（正式な
# 版のタグは、VERSION をその値に変更したコミットの main のビルドのみが付与するため、その実行が終わる前に
# 後続をマージすると正式な版が公開されないまま残る。その実行が失敗した場合は再実行する）。
previous="$(value "$since^")"
if [ "$check" = true ] && [ "$since" = "$head" ] && [ -n "$previous" ] &&
	case "$previous" in *-*) false ;; *) true ;; esac &&
	! tagged "$previous" >/dev/null; then
	echo "main-tag.sh: VERSION $previous is not released yet; wait for (or re-run) the main build of" \
		"$(short "$since^") before changing VERSION" >&2
	exit 1
fi
if [ "${#tag}" -gt 128 ]; then
	echo "main-tag.sh: the tag $tag is longer than 128 characters; shorten VERSION" >&2
	exit 1
fi
printf '%s\n' "$tag"
