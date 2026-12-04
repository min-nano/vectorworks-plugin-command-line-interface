package registry

import (
	"os"
	"path/filepath"
	"testing"
)

// min-nano のレジストリ（リポジトリの registry/vw2026.json・vw2025.json。docs/registry.md
// 「min-nano のレジストリ」）は、main にマージした時点で利用者が直接読む。CLI と同じ読み方で読めること
// と、既定のレジストリの名前と重ならないこと（重なると既定のレジストリが優先され、黙って使用されない）
// を、マージする前に検証する。版ごとの CLI は自身の版のファイルのみを読むが、どちらの版のテストでも
// 両方を検証する。
func TestPublishedRegistries(t *testing.T) {
	for _, edition := range []string{"vw2026", "vw2025"} {
		t.Run(edition, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "..", "registry", edition+".json"))
			if err != nil {
				t.Fatal(err)
			}
			published, err := Parse(data, true)
			if err != nil {
				t.Fatalf("registry/%s.json: %v", edition, err)
			}
			defaults, err := os.ReadFile("default-" + edition + ".json")
			if err != nil {
				t.Fatal(err)
			}
			def, err := Parse(defaults, false)
			if err != nil {
				t.Fatal(err)
			}
			for name := range published.Plugins {
				if _, ok := def.Plugins[name]; ok {
					t.Errorf("registry/%s.json: %s is in the default registry, which wins", edition, name)
				}
			}
		})
	}
}
