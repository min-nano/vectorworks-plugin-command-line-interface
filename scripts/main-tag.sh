#!/bin/sh
# main のリリースのタグを生成する（docs/plugin/identifiers.md）。リポジトリの直下の VERSION に記述した版を
# 基に、セマンティック バージョニングの形式で付与する。
#
# - VERSION がプレリリース（例 0.1.0-alpha）ならば <VERSION>.<N>（例 0.1.0-alpha.3）。N は VERSION が現在の
#   値になったコミットから HEAD までの、first-parent のコミットの数（そのコミットを含む）。main は
#   マージキューの squash でのみ更新されるため、main のコミットごとに 1 ずつ増え、VERSION を別の値に変更
#   すると 1 に戻る。値を変更しないコミット（空白のみの変更など）は起点にしない。セマンティック
#   バージョニングでは数字の識別子を数値で比較するため、alpha.10 は alpha.9 より新しい。
#   main の待機中の実行は後の push に置き換えられる（ci.yml の concurrency）ため、番号は飛ぶことがある。
# - VERSION がプレリリースでない（例 0.1.0）ならば VERSION をそのまま付与する。そのタグがまだ無ければ、
#   VERSION がその値である間の最初に実行された main のビルドが付与する（VERSION を変更したコミットの実行が
#   置き換えられても、正式な版を失わない）。タグが別のコミットに既に存在すれば停止する（タグは再利用
#   しない。docs/registry.md「名前・タグ・ターゲット」）。次の版のプレリリース（例 0.1.1-alpha）へ VERSION を
#   変更する。
# - プレリリースでも、生成したタグか、同じ VERSION のより大きな番号のタグが、HEAD の子孫ではない別の
#   コミットに既に存在する場合（以前に使用した値へ VERSION を戻した場合など）は停止する。HEAD の子孫に
#   あるもの（古い main のビルドを再実行した場合の、後の main のタグ）は重複としない。
# - タグはレジストリの上限の 128 文字以内とする（docs/registry.md「名前・タグ・ターゲット」）。
#
# main の push のビルドがタグを生成し、マージキューのビルドは引数 --check で検査のみを行う（マージの後に
# main のビルドが停止する変更を、マージの前に止めるため）。--check では、正式な版の VERSION がそのコミット
# より前に既に存在すれば（その版のタグがまだ公開されていなくても）停止する（正式な版は VERSION をその値に
# 変更したコミットのみが持ち、後続の PR は VERSION を次の版のプレリリースへ変更する）。N の算出に履歴とタグが必要なため、全てを取得した
# checkout で実行する（fetch-depth: 0）。同じコミットからは同じタグを生成する（ビルドの再実行は同じタグを
# 指す）。テストは scripts/main-tag_test.sh（build.yml の meta が実行する）。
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
# value は、コミット $1 の VERSION の値（行末の CR と末尾の改行を除く）。
value() {
	git show "$1:VERSION" 2>/dev/null | sed 's/\r$//' || true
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
# elsewhere は、タグ $1 が HEAD とその子孫以外のコミットに存在すれば、その短い sha を出力して成功する。
elsewhere() {
	existing="$(git rev-parse -q --verify "refs/tags/$1^{commit}")" || return 1
	if git merge-base --is-ancestor "$head" "$existing"; then
		return 1
	fi
	git rev-parse --short=7 "$existing"
}
case "$version" in
*-*)
	tag="$version.$n"
	for other in $(git tag -l "$version.*"); do
		m="${other#"$version."}"
		case "$m" in
		'' | *[!0-9]*) continue ;;
		esac
		if [ "$m" -ge "$n" ] && at="$(elsewhere "$other")"; then
			echo "main-tag.sh: the tag $other already points at $at, so $tag would not be the newest;" \
				"change VERSION to a value not used before" >&2
			exit 1
		fi
	done
	;;
*)
	tag="$version"
	if [ "$check" = true ] && [ "$since" != "$head" ]; then
		echo "main-tag.sh: VERSION $version is already set at $(git rev-parse --short=7 "$since");" \
			"change VERSION to the next prerelease (for example 0.1.1-alpha)" >&2
		exit 1
	fi
	if at="$(elsewhere "$tag")"; then
		echo "main-tag.sh: VERSION $version was released at $at;" \
			"change VERSION to the next prerelease (for example 0.1.1-alpha)" >&2
		exit 1
	fi
	;;
esac
if [ "${#tag}" -gt 128 ]; then
	echo "main-tag.sh: the tag $tag is longer than 128 characters; shorten VERSION" >&2
	exit 1
fi
printf '%s\n' "$tag"
