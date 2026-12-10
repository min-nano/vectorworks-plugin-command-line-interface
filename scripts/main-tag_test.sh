#!/bin/sh
# scripts/main-tag.sh のテスト。一時ディレクトリに git のリポジトリを作成し、main の履歴を模したコミットと
# タグに対して生成するタグを確かめる。外部の枠組みを使用しない。build.yml の meta がタグを生成する前に
# 実行する。
#
#   sh scripts/main-tag_test.sh
set -u

script="$(cd "$(dirname "$0")" && pwd)/main-tag.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
failures=0

# expect は、作業中のリポジトリで main-tag.sh を実行し（$3 以降は引数）、出力（成功した場合）か "error"
# （失敗した場合）が $2 と一致しなければ $1 の名前で失敗を計数する。
expect() {
	name="$1"
	want="$2"
	shift 2
	if got="$(cd "$work/repo" && sh "$script" "$@" 2>/dev/null)"; then
		:
	else
		got=error
	fi
	if [ "$got" != "$want" ]; then
		printf 'FAIL: %s: got [%s], want [%s]\n' "$name" "$got" "$want" >&2
		failures=$((failures + 1))
	fi
}

# commit は VERSION に $1 を書き込んで（$1 が空ならば変更せずに）コミットする。
commit() {
	if [ -n "$1" ]; then
		printf '%s' "$1" >"$work/repo/VERSION"
		git -C "$work/repo" add VERSION
	fi
	git -C "$work/repo" commit -q --allow-empty -m change
}

tag() {
	git -C "$work/repo" tag "$1" "${2:-HEAD}"
}

git init -q "$work/repo"
git -C "$work/repo" config user.email test@example.com
git -C "$work/repo" config user.name test
git -C "$work/repo" config commit.gpgsign false
git -C "$work/repo" config tag.gpgsign false

git -C "$work/repo" commit -q --allow-empty -m root
expect "VERSION が無い" error
commit '0.1.0-alpha
'
expect "VERSION を追加したコミット" 0.1.0-alpha.1
tag 0.1.0-alpha.1
expect "同じコミットの再実行" 0.1.0-alpha.1
commit ''
commit ''
expect "コミットごとに増える" 0.1.0-alpha.3
printf '0.1.0-alpha\r\n' >"$work/repo/VERSION"
git -C "$work/repo" add VERSION
commit ''
expect "値を変更しない書き換え（CRLF）は起点にしない" 0.1.0-alpha.4
git -C "$work/repo" checkout -q -b feature
commit ''
commit ''
git -C "$work/repo" checkout -q -
git -C "$work/repo" merge -q --no-ff -m merge feature
expect "first-parent のみを数える" 0.1.0-alpha.5
tag 0.1.0-alpha.5
tag later HEAD
git -C "$work/repo" checkout -q HEAD~1
expect "古いコミットの再実行は後のタグと重複としない" 0.1.0-alpha.4
tag 0.1.0-alpha.4 later
expect "同じ番号のタグが子孫にあれば停止する" error
git -C "$work/repo" tag -d 0.1.0-alpha.4 later >/dev/null
git -C "$work/repo" checkout -q -
commit '0.2.0-alpha'
expect "別の値に変更すると 1 に戻る" 0.2.0-alpha.1
commit '0.1.0-alpha'
expect "以前の値に戻すと既存のタグと重複する" error
commit '0.1.0'
expect "正式な版" 0.1.0
expect "正式な版を設定したコミットはマージキューの検査を通過する" 0.1.0 --check
commit ''
expect "正式な版のタグがまだ無ければ後のコミットが付与する" 0.1.0
expect "正式な版の後のコミットはマージキューの検査で停止する" error --check
commit '0.1.1-alpha'
expect "正式な版のタグが無いまま VERSION を変更するとマージキューの検査で停止する" error --check
git -C "$work/repo" reset -q --hard HEAD~1
tag 0.1.0 HEAD~1
expect "正式な版のタグが別のコミットにあれば停止する" error
commit '0.1.1-alpha'
expect "次のプレリリース" 0.1.1-alpha.1
expect "正式な版のタグの後は VERSION を変更できる" 0.1.1-alpha.1 --check
expect "不明な引数" error --tag
commit '0.1.1-alpha.01'
expect "先頭が 0 の数字の識別子" error
commit 'v1.0.0'
expect "形式の誤り" error
commit '0.1.1-alpha
0.2.0
'
expect "複数行" error
commit "0.1.1-$(printf '%0123d' 0 | tr 0 a)"
expect "128 文字を超えるタグ" error
commit '0.1.1-beta'
git clone -q --depth 1 "file://$work/repo" "$work/shallow"
mv "$work/repo" "$work/full"
mv "$work/shallow" "$work/repo"
expect "浅い clone" error

if [ "$failures" -ne 0 ]; then
	printf '%s failure(s)\n' "$failures" >&2
	exit 1
fi
echo "main-tag_test.sh: ok"
