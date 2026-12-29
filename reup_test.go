package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

func sample(now time.Time) profile {
	return profile{TeamIdentifier: []string{"TEAM"}, DeveloperCertificates: [][]byte{{12}}, ProvisionedDevices: []string{"phone"}, Entitlements: map[string]any{"application-identifier": "TEAM.example.app", "get-task-allow": true}, ExpirationDate: now.Add(time.Hour)}
}
func TestRenewal(t *testing.T) {
	now := time.Now()
	old := sample(now)
	if compatible(old, old, "phone", now) {
		t.Fatal("unchanged expiry accepted")
	}
	p := sample(now)
	p.ExpirationDate = now.Add(7 * 24 * time.Hour)
	if !compatible(old, p, "phone", now) {
		t.Fatal("valid profile rejected")
	}
	if compatible(old, p, "other", now) || compatible(old, p, "phone", p.ExpirationDate) {
		t.Fatal("wrong device or expired")
	}
	p.DeveloperCertificates = [][]byte{{99}}
	if compatible(old, p, "phone", now) {
		t.Fatal("certificate drift")
	}
	p.DeveloperCertificates = old.DeveloperCertificates
	p.Entitlements["extra"] = true
	if compatible(old, p, "phone", now) {
		t.Fatal("entitlement drift")
	}
}
func TestProfileScope(t *testing.T) {
	p := sample(time.Now())
	if !p.matches("TEAM", "example.app", "phone") || p.matches("OTHER", "example.app", "phone") || p.matches("TEAM", "example.app.ext", "phone") || p.matches("TEAM", "example.app", "other") {
		t.Fatal("wrong profile scope")
	}
}
func TestNoEarlyDeviceAccess(t *testing.T) {
	if err := process(t.TempDir(), state{Expiry: time.Now().Add(4 * 24 * time.Hour)}, "run"); err != nil {
		t.Fatal(err)
	}
}
func TestProject(t *testing.T) {
	now := time.Now()
	list := []target{{Info: info{CFBundleIdentifier: "example.app"}, Profile: sample(now)}, {Info: info{CFBundleIdentifier: "example.app.share"}, Profile: sample(now)}}
	list[0].Profile.ExpirationDate = now.Add(48 * time.Hour)
	if !earliest(list).Equal(list[1].Profile.ExpirationDate) {
		t.Fatal("extension must determine deadline")
	}
	text := project(list)
	if strings.Count(text, "PBXNativeTarget") != 2 || !strings.Contains(text, "example.app.share") || strings.Contains(text, "PBXSourcesBuildPhase") {
		t.Fatal("wrong project")
	}
	for _, s := range []string{"../app", "example;bad", "x'", "$(TARGET)", "x/evil", ""} {
		if validID.MatchString(s) {
			t.Fatal(s)
		}
	}
}
func TestRecovery(t *testing.T) {
	cache, held := t.TempDir(), t.TempDir()
	for _, path := range []string{join(held, "one"), join(held, "two")} {
		if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(join(cache, "two"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := restore(cache, held); err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(join(cache, "one"))
	b, _ := os.ReadFile(join(cache, "two"))
	if string(a) != "old" || string(b) != "new" {
		t.Fatal("cache recovery failed")
	}
}
