package registry

import (
	"strings"
	"testing"

	"github.com/min-nano/vectorworks-plugin-command-line-interface/cli/internal/edition"
)

// 既定のレジストリは CLI に埋め込むため、読み取れなければ install cli が動作しない。cli の規則は
// latest を固定の場所で、それ以外をタグで指す（docs/registry.md「レジストリ」）。
func TestDefaultRegistry(t *testing.T) {
	def := Default()
	cli, ok := def.Plugins["cli"]
	if !ok || len(def.Plugins) != 1 {
		t.Fatalf("plugins: %v", def.Plugins)
	}
	base := "https://github.com/min-nano/vectorworks-plugin-command-line-interface/releases/"
	for requested, want := range map[string]string{
		"latest":                     base + "latest/download/" + edition.Command + ".json",
		"0.0.0-a1b2c3d":              base + "download/0.0.0-a1b2c3d/" + edition.Command + ".json",
		"dev-feature-x-61-a1b2c3d":   base + "download/dev-feature-x-61-a1b2c3d/" + edition.Command + ".json",
		"latest-but-not-the-keyword": base + "download/latest-but-not-the-keyword/" + edition.Command + ".json",
	} {
		rule, ok := cli.Select(requested)
		if !ok || rule.Location(requested) != want {
			t.Errorf("%s: %v %q", requested, ok, rule.Location(requested))
		}
		if rule.ByTag() != (requested != "latest") {
			t.Errorf("%s: ByTag %v", requested, rule.ByTag())
		}
	}
}

func TestValidName(t *testing.T) {
	for _, name := range []string{"cli", "a", "my-plugin", "a1", strings.Repeat("a", 64), "com10"} {
		if !ValidName(name) {
			t.Errorf("%q should be valid", name)
		}
	}
	for _, name := range []string{"", "-a", "a-", "A", "a_b", "a.b", "a/b", "..", strings.Repeat("a", 65), "con", "nul", "com1", "lpt9", "aux", "prn"} {
		if ValidName(name) {
			t.Errorf("%q should be invalid", name)
		}
	}
}

// タグの先頭を英数字に限るため、. や .. のみのタグが {tag} の置換で上の階層を指さない。
func TestValidTag(t *testing.T) {
	for _, tag := range []string{"latest", "0.0.0-a1b2c3d", "v1.2_3", "A", strings.Repeat("a", 128)} {
		if !ValidTag(tag) {
			t.Errorf("%q should be valid", tag)
		}
	}
	for _, tag := range []string{"", ".", "..", "-a", "_a", ".a", "a/b", `a\b`, "a b", "a@b", "a{tag}", strings.Repeat("a", 129)} {
		if ValidTag(tag) {
			t.Errorf("%q should be invalid", tag)
		}
	}
}

func TestMatch(t *testing.T) {
	for _, c := range []struct {
		pattern, s string
		want       bool
	}{
		{"latest", "latest", true},
		{"latest", "latest2", false},
		{"latest", "Latest", false},
		{"*", "", true},
		{"*", "anything", true},
		{"dev-*", "dev-x", true},
		{"dev-*", "dev-", true},
		{"dev-*", "xdev-", false},
		{"*-rc", "1.0-rc", true},
		{"*-rc", "1.0-rc1", false},
		{"a*b*c", "abc", true},
		{"a*b*c", "a-b-c", true},
		{"a*b*c", "acb", false},
		{"a*a", "a", false},
		{"**", "x", true},
	} {
		if got := match(c.pattern, c.s); got != c.want {
			t.Errorf("match(%q, %q) = %v", c.pattern, c.s, got)
		}
	}
}

// 最初に合致した規則のみを使用する（後ろに合致する規則があっても参照しない）。
func TestSelectFirstMatch(t *testing.T) {
	entry := Entry{Manifests: []Rule{
		{Match: "stable", Path: "https://example.com/stable.json"},
		{Match: "*", Path: "https://example.com/{tag}/" + edition.Command + ".json"},
		{Match: "stable", Path: "https://example.com/never.json"},
	}}
	if rule, _ := entry.Select("stable"); rule.Path != "https://example.com/stable.json" {
		t.Fatal(rule)
	}
	narrow := Entry{Manifests: []Rule{{Match: "v*", Path: "https://example.com/{tag}.json"}}}
	if _, ok := narrow.Select("latest"); ok {
		t.Fatal("no rule should match")
	}
}

// タグの綴りを満たさない文字列には、* の規則も合致しない（match は ValidTag を通過した文字列のみを
// 照合する）。
func TestSelectRefusesInvalidTags(t *testing.T) {
	entry := Entry{Manifests: []Rule{{Match: "*", Path: "https://example.com/{tag}.json"}}}
	for _, requested := range []string{"", "feature/x", "a?b", "[x]", `a\b`, "-x"} {
		if rule, ok := entry.Select(requested); ok {
			t.Errorf("Select(%q) = %+v", requested, rule)
		}
	}
}

func TestParse(t *testing.T) {
	good := `{"registry_version":1,"extra":true,"plugins":{"a":{"manifests":[{"match":"*","path":"https://x/{tag}.json","note":1}]}}}`
	if _, err := Parse([]byte(good), true); err != nil {
		t.Fatalf("unknown fields are ignored: %v", err)
	}
	local := `{"registry_version":1,"plugins":{"a":{"manifests":[{"match":"*","path":"` + fileURL("{tag}.json") + `"}]}}}`
	if _, err := Parse([]byte(local), false); err != nil {
		t.Fatalf("a local registry can refer to a file:// URL: %v", err)
	}
	path := `{"registry_version":1,"plugins":{"a":{"manifests":[{"match":"*","path":"` + absPath("{tag}.json") + `"}]}}}`
	if _, err := Parse([]byte(path), false); err == nil {
		t.Fatal("a path that is not a file:// URL should fail")
	}
	for name, data := range map[string]string{
		"not JSON":            `{`,
		"no version":          `{"plugins":{}}`,
		"unknown version":     `{"registry_version":2,"plugins":{}}`,
		"bad name":            `{"registry_version":1,"plugins":{"A":{"manifests":[{"match":"*","path":"https://x"}]}}}`,
		"no rules":            `{"registry_version":1,"plugins":{"a":{"manifests":[]}}}`,
		"bad match":           `{"registry_version":1,"plugins":{"a":{"manifests":[{"match":"a/b","path":"https://x"}]}}}`,
		"http":                `{"registry_version":1,"plugins":{"a":{"manifests":[{"match":"*","path":"http://x"}]}}}`,
		"relative":            `{"registry_version":1,"plugins":{"a":{"manifests":[{"match":"*","path":"x/{tag}.json"}]}}}`,
		"remote to a file":    local,
		"one bad of two":      `{"registry_version":1,"plugins":{"a":{"manifests":[{"match":"*","path":"https://x"}]},"b":{"manifests":[{"match":"*","path":"ftp://x"}]}}}`,
		"empty URL":           `{"registry_version":1,"plugins":{"a":{"manifests":[{"match":"*","path":"https://"}]}}}`,
		"a string as version": `{"registry_version":"1","plugins":{}}`,
	} {
		if _, err := Parse([]byte(data), true); err == nil {
			t.Errorf("%s: should fail", name)
		}
	}
}

func manifestJSON(asset, sha, hooks string) string {
	return `{"manifest_version":1,"tag":"t1","targets":{"macos-arm64":{"asset":"` + asset + `","sha256":"` + sha + `"` + hooks + `}}}`
}

func TestParseManifest(t *testing.T) {
	sha := strings.Repeat("0a", 32)
	m, err := ParseManifest([]byte(manifestJSON("https://x/a.zip", sha, `,"hooks":{"install":["sh","hooks/install.sh"]}`)), true)
	if err != nil {
		t.Fatal(err)
	}
	asset := m.Targets["macos-arm64"]
	if m.Tag != "t1" || asset.URL != "https://x/a.zip" || asset.SHA256 != sha ||
		strings.Join(asset.Hooks.Install, " ") != "sh hooks/install.sh" || asset.Hooks.Uninstall != nil {
		t.Fatalf("%+v", m)
	}
	if _, err := ParseManifest([]byte(manifestJSON(fileURL("a.zip"), sha, "")), false); err != nil {
		t.Fatalf("a local manifest can refer to a file:// URL: %v", err)
	}
	if _, err := ParseManifest([]byte(manifestJSON(absPath("a.zip"), sha, "")), false); err == nil {
		t.Fatal("a path that is not a file:// URL should fail")
	}
	for name, data := range map[string]string{
		"unknown version": `{"manifest_version":2,"tag":"t1","targets":{}}`,
		"no version":      `{"tag":"t1","targets":{}}`,
		"bad tag":         `{"manifest_version":1,"tag":"..","targets":{}}`,
		"remote to file":  manifestJSON(fileURL("a.zip"), sha, ""),
		"relative asset":  manifestJSON("a.zip", sha, ""),
		"upper sha":       manifestJSON("https://x/a.zip", strings.ToUpper(sha), ""),
		"short sha":       manifestJSON("https://x/a.zip", sha[:63], ""),
		"no sha":          manifestJSON("https://x/a.zip", "", ""),
		"sh without file": manifestJSON("https://x/a.zip", sha, `,"hooks":{"install":["sh"]}`),
		"sh -c":           manifestJSON("https://x/a.zip", sha, `,"hooks":{"install":["sh","-c","rm -rf ~"]}`),
		"dotdot":          manifestJSON("https://x/a.zip", sha, `,"hooks":{"uninstall":["powershell","../x.ps1"]}`),
		"absolute":        manifestJSON("https://x/a.zip", sha, `,"hooks":{"install":["/bin/rm"]}`),
		"backslash":       manifestJSON("https://x/a.zip", sha, `,"hooks":{"install":["sh","hooks\\x.sh"]}`),
		"empty hook":      manifestJSON("https://x/a.zip", sha, `,"hooks":{"install":[]}`),
	} {
		if _, err := ParseManifest([]byte(data), true); err == nil {
			t.Errorf("%s: should fail", name)
		}
	}
}

func TestScript(t *testing.T) {
	for argv, want := range map[string]string{
		"sh hooks/install.sh":            "hooks/install.sh",
		"powershell hooks/install.ps1 x": "hooks/install.ps1",
		"bin/hook --flag":                "bin/hook",
	} {
		got, err := Script(strings.Fields(argv))
		if err != nil || got != want {
			t.Errorf("%s: %q %v", argv, got, err)
		}
	}
	// powershell の .ps1 は大文字でもよい。
	if got, err := Script([]string{"powershell", "hooks/install.PS1"}); err != nil || got != "hooks/install.PS1" {
		t.Errorf("upper case .PS1: %q %v", got, err)
	}
	for _, argv := range []string{"sh", "-x", "sh -c", "sh ../x", "./../x", "/x", "sh /x", "powershell hooks/install.txt",
		"powershell hooks/install"} {
		if _, err := Script(strings.Fields(argv)); err == nil {
			t.Errorf("%s: should fail", argv)
		}
	}
}

func TestCheckRelative(t *testing.T) {
	for _, path := range []string{"a", "a/b", "a/.b", "a..b"} {
		if err := checkRelative(path); err != nil {
			t.Errorf("%q: %v", path, err)
		}
	}
	for _, path := range []string{"", "-a", `a\b`, "/a", "../a", "a/../../b", "a/.."} {
		if err := checkRelative(path); err == nil {
			t.Errorf("%q should be refused", path)
		}
	}
	// zip の項目の名前は - で始まってもよい。
	if err := CheckInside("-a"); err != nil {
		t.Error(err)
	}
}

// 間の部分が見つからなければ合致しない。ローカル環境のレジストリでも相対パスは拒否する。
// 読み取れないマニフェストは拒否する。
func TestRegistryEdges(t *testing.T) {
	if match("a*b*c", "a-x-c") {
		t.Error("a*b*c should not match a-x-c")
	}
	relative := `{"registry_version":1,"plugins":{"a":{"manifests":[{"match":"*","path":"x/{tag}.json"}]}}}`
	if _, err := Parse([]byte(relative), false); err == nil {
		t.Error("a relative path should be refused in a local registry too")
	}
	if _, err := ParseManifest([]byte("{"), false); err == nil {
		t.Error("a broken manifest should be refused")
	}
}

// file:// の URL を、mac・Linux と Windows のパスに変換する。%XX をデコードし、Windows は C: の前の
// / を除去し、ホストのあるものは共有フォルダとする。
func TestFilePath(t *testing.T) {
	for _, c := range []struct {
		ref     string
		windows bool
		want    string
	}{
		{"file:///Users/me/a%20b/r.json", false, "/Users/me/a b/r.json"},
		{"file://localhost/Users/me/r.json", false, "/Users/me/r.json"},
		{"file:///%E3%81%82/r.json", false, "/あ/r.json"},
		{"file:///a,b/r.json", false, "/a,b/r.json"},
		{"file:///C:/Users/me/a%20b/r.json", true, `C:\Users\me\a b\r.json`},
		{"file://server/share/r.json", true, `\\server\share\r.json`},
		{"file://localhost/c:/r.json", true, `c:\r.json`},
	} {
		if got, err := filePath(c.ref, c.windows); err != nil || got != c.want {
			t.Errorf("%s (windows %v): %q %v", c.ref, c.windows, got, err)
		}
	}
	for _, c := range []struct {
		ref     string
		windows bool
	}{
		{"https://x/r.json", false},
		{"file://server/share/r.json", false},
		{"file:r.json", false},
		{"file://localhost", false},
		{"file:///r.json?x=1", false},
		{"file:///r.json?", false},
		{"file:///r.json#x", false},
		{"file:///a%zz", false},
		{"file:///a b/r.json", false},
		{"file:///Users/me/r.json", true},
		{"file:///C:", true},
		{"file:///1:/r.json", true},
	} {
		if got, err := filePath(c.ref, c.windows); err == nil {
			t.Errorf("%s (windows %v) should fail: %q", c.ref, c.windows, got)
		}
	}
	if _, err := FilePath(fileURL("r.json")); err != nil {
		t.Error(err)
	}
}

func TestParseManifestLive(t *testing.T) {
	sha := strings.Repeat("0a", 32)
	hooks := `,"hooks":{"install":["sh","hooks/install.sh"]}`
	live := func(body string) string {
		return manifestJSON("https://x/a.zip", sha, hooks+`,"live":`+body)
	}
	m, err := ParseManifest([]byte(live(`{"shell":"s-1","paths":["Payload.vwpayload","payload/sub"]}`)), true)
	if err != nil {
		t.Fatal(err)
	}
	got := m.Targets["macos-arm64"].Live
	if got == nil || got.Shell != "s-1" || strings.Join(got.Paths, " ") != "Payload.vwpayload payload/sub" {
		t.Fatalf("%+v", got)
	}
	if m, err := ParseManifest([]byte(manifestJSON("https://x/a.zip", sha, hooks)), true); err != nil || m.Targets["macos-arm64"].Live != nil {
		t.Fatalf("a manifest without live: %v", err)
	}
	for name, body := range map[string]string{
		"no shell":          `{"paths":["p"]}`,
		"bad shell":         `{"shell":"-s","paths":["p"]}`,
		"no paths":          `{"shell":"s"}`,
		"empty paths":       `{"shell":"s","paths":[]}`,
		"empty path":        `{"shell":"s","paths":[""]}`,
		"absolute":          `{"shell":"s","paths":["/p"]}`,
		"dotdot":            `{"shell":"s","paths":["a/../p"]}`,
		"dot":               `{"shell":"s","paths":["./p"]}`,
		"trailing dot":      `{"shell":"s","paths":["p."]}`,
		"empty part":        `{"shell":"s","paths":["a//p"]}`,
		"trailing slash":    `{"shell":"s","paths":["p/"]}`,
		"backslash":         `{"shell":"s","paths":["a\\p"]}`,
		"space":             `{"shell":"s","paths":["a p"]}`,
		"twice":             `{"shell":"s","paths":["p","p"]}`,
		"twice in case":     `{"shell":"s","paths":["p","P"]}`,
		"nested":            `{"shell":"s","paths":["a","a/b"]}`,
		"nested in case":    `{"shell":"s","paths":["A/b","a"]}`,
		"hook inside":       `{"shell":"s","paths":["hooks"]}`,
		"hook is the path":  `{"shell":"s","paths":["HOOKS/install.sh"]}`,
		"paths not a list":  `{"shell":"s","paths":"p"}`,
		"shell not a value": `{"shell":1,"paths":["p"]}`,
	} {
		if _, err := ParseManifest([]byte(live(body)), true); err == nil {
			t.Errorf("%s: should fail", name)
		}
	}
	// 正規でない形のスクリプトのパスも、正規化してから live.paths と比べる。
	for _, script := range []string{"./hooks/install.sh", "hooks/./install.sh", "hooks//install.sh"} {
		manifest := manifestJSON("https://x/a.zip", sha, `,"hooks":{"install":["sh","`+script+`"]},"live":{"shell":"s","paths":["hooks"]}`)
		if _, err := ParseManifest([]byte(manifest), true); err == nil {
			t.Errorf("%s in live.paths: should fail", script)
		}
	}
	// 名前の前方が一致するだけのものは、中にあるとみなさない。
	if _, err := ParseManifest([]byte(live(`{"shell":"s","paths":["hooksdata","a","ab"]}`)), true); err != nil {
		t.Errorf("a prefix of a name is not nesting: %v", err)
	}
}

func TestLiveSamePaths(t *testing.T) {
	a := &Live{Shell: "s", Paths: []string{"x", "y"}}
	for paths, want := range map[string]bool{
		"y x": true, "x y": true, "x": false, "x y z": false, "x Y": false,
	} {
		if got := a.SamePaths(&Live{Shell: "s", Paths: strings.Fields(paths)}); got != want {
			t.Errorf("%s: %v", paths, got)
		}
	}
}
