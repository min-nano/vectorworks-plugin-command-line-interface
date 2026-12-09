#!/bin/sh
# main のリリースのタグを生成する（docs/plugin/identifiers.md）。リポジトリの直下の VERSION に記述した版を
# 基に、セマンティック バージョニングの形式で付与する。
#
# - VERSION がプレリリース（例 0.1.0-alpha）ならば <VERSION>.<N>（例 0.1.0-alpha.3）。N は VERSION を最後に
#   変更したコミットから HEAD までの、main の first-parent のコミットの数（変更したコミットを含む）。main は
#   マージキューの squash でのみ更新されるため、main のコミットごとに 1 ずつ増え、VERSION を変更すると 1 に
#   戻る。セマンティック バージョニングでは数字の識別子を数値で比較するため、alpha.10 は alpha.9 より新しい。
# - VERSION がプレリリースでない（例 0.1.0）ならば、VERSION を変更したコミット（N が 1）のみ VERSION を
#   そのまま付与する。それ以降のコミットは同じタグを付与できない（タグは再利用しない。docs/registry.md
#   「名前・タグ・ターゲット」）ため停止する。次の版のプレリリース（例 0.1.1-alpha）へ VERSION を変更する。
#
# N の算出に履歴が必要なため、HEAD までの履歴を全て取得した checkout で実行する（fetch-depth: 0）。
# 同じコミットからは同じタグを生成する（ビルドの再実行は同じタグを指す。0.0.0-<短い sha> の頃と同様）。
#
#   scripts/main-tag.sh
set -eu

if [ "$(git rev-parse --is-shallow-repository)" = true ]; then
	echo "main-tag.sh: the checkout is shallow; fetch the full history (fetch-depth: 0)" >&2
	exit 1
fi
version="$(tr -d '\r' <VERSION)"
# 版は <major>.<minor>.<patch> と、任意のプレリリースの識別子（英数字と -。. で区切る）のみを許容する
# （タグとして git の ref 名・レジストリのタグに使用できる文字に限るため）。
if ! printf '%s\n' "$version" | grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$'; then
	echo "main-tag.sh: VERSION \"$version\" is not <major>.<minor>.<patch>[-<prerelease>]" >&2
	exit 1
fi
changed="$(git log -1 --first-parent --format=%H -- VERSION)"
if [ -z "$changed" ]; then
	echo "main-tag.sh: VERSION is not committed" >&2
	exit 1
fi
n=$(($(git rev-list --count --first-parent "$changed..HEAD") + 1))
case "$version" in
*-*)
	printf '%s.%s\n' "$version" "$n"
	;;
*)
	if [ "$n" -ne 1 ]; then
		echo "main-tag.sh: VERSION $version was released at $(git rev-parse --short=7 "$changed");" \
			"change VERSION to the next prerelease (for example 0.1.1-alpha)" >&2
		exit 1
	fi
	printf '%s\n' "$version"
	;;
esac
