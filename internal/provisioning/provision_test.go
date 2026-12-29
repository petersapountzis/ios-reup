package provisioning

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/petersapountzis/ios-reup/internal/signing"
)

func sample(now time.Time) signing.Profile {
	return signing.Profile{TeamIdentifier: []string{"TEAM"}, DeveloperCertificates: [][]byte{{12}}, ProvisionedDevices: []string{"phone"}, Entitlements: map[string]any{"application-identifier": "TEAM.example.app", "get-task-allow": true}, ExpirationDate: now.Add(time.Hour)}
}

func TestProject(t *testing.T) {
	now := time.Now()
	list := []signing.Target{{Info: signing.Info{CFBundleIdentifier: "example.app"}, Profile: sample(now)}, {Info: signing.Info{CFBundleIdentifier: "example.app.share"}, Profile: sample(now)}}
	list[0].Profile.ExpirationDate = now.Add(48 * time.Hour)
	if !signing.Earliest(list).Equal(list[1].Profile.ExpirationDate) {
		t.Fatal("extension must determine deadline")
	}
	text := project(list)
	if strings.Count(text, "PBXNativeTarget") != 2 || !strings.Contains(text, "example.app.share") || strings.Contains(text, "PBXSourcesBuildPhase") {
		t.Fatal("wrong project")
	}
	for _, s := range []string{"../app", "example;bad", "x'", "$(TARGET)", "x/evil", ""} {
		if signing.ValidID(s) {
			t.Fatal(s)
		}
	}
}

func TestRecovery(t *testing.T) {
	cache, held := t.TempDir(), t.TempDir()
	for _, path := range []string{filepath.Join(held, "one"), filepath.Join(held, "two")} {
		if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cache, "two"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Restore(cache, held); err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(filepath.Join(cache, "one"))
	b, _ := os.ReadFile(filepath.Join(cache, "two"))
	if string(a) != "old" || string(b) != "new" {
		t.Fatal("cache recovery failed")
	}
}
