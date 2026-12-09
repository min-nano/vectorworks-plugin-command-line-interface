#!/bin/sh
# main のリリースのタグを生成する（docs/plugin/identifiers.md）。リポジトリの直下の VERSION に記述した版を
# 基に、セマンティック バージョニングの形式で付与する。
#
# - VERSION がプレリリース（例 0.1.0-alpha）ならば <VERSION>.<N>（例 0.1.0-alpha.3）。N は VERSION が現在の
#   値になったコミットから HEAD までの、first-parent のコミットの数（そのコミットを含む）。main は
#   マージキューの squash でのみ更新されるため、main のコミットごとに 1 ずつ増え、VERSION を別の値に変更
#   すると 1 に戻る。値を変更しないコミット（空白のみの変更など）は起点にしない。セマンティック
#   バージョニングでは数字の識別子を数値で比較するため、alpha.10 は alpha.9 より新しい。
# - VERSION がプレリリースでない（例 0.1.0）ならば、VERSION がその値になったコミット（N が 1）のみ VERSION を
#   そのまま付与する。それ以降のコミットは同じタグを付与できない（タグは再利用しない。docs/registry.md
#   「名前・タグ・ターゲット」）ため停止する。次の版のプレリリース（例 0.1.1-alpha）へ VERSION を変更する。
# - 生成したタグが別のコミットに既に存在する場合（以前に使用した値へ VERSION を戻した場合など）は停止する。
#
# main の push のビルドがタグを生成し、マージキューのビルドは同じ手順で検査のみを行う（マージの後に main の
# ビルドが停止する変更を、マージの前に止めるため）。N の算出に履歴とタグが必要なため、全てを取得した
# checkout で実行する（fetch-depth: 0）。同じコミットからは同じタグを生成する（ビルドの再実行は同じタグを
# 指す）。
#
#   scripts/main-tag.sh
set -eu

if [ "$(git rev-parse --is-shallow-repository)" = true ]; then
	echo "main-tag.sh: the checkout is shallow; fetch the full history (fetch-depth: 0)" >&2
	exit 1
fi
# value は、コミット $1 の VERSION の値（CR と末尾の改行を除く）。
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
case "$version" in
*-*)
	tag="$version.$n"
	;;
*)
	if [ "$n" -ne 1 ]; then
		echo "main-tag.sh: VERSION $version was released at $(git rev-parse --short=7 "$since");" \
			"change VERSION to the next prerelease (for example 0.1.1-alpha)" >&2
		exit 1
	fi
	tag="$version"
	;;
esac
if existing="$(git rev-parse -q --verify "refs/tags/$tag^{commit}")" &&
	[ "$existing" != "$(git rev-parse HEAD)" ]; then
	echo "main-tag.sh: the tag $tag already points at $(git rev-parse --short=7 "$existing");" \
		"change VERSION to a value not used before" >&2
	exit 1
fi
printf '%s\n' "$tag"
