package renewal

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/petersapountzis/ios-reup/internal/device"
	"github.com/petersapountzis/ios-reup/internal/signing"
	"howett.net/plist"
)

func sample(now time.Time) signing.Profile {
	return signing.Profile{TeamIdentifier: []string{"TEAM"}, DeveloperCertificates: [][]byte{{12}}, ProvisionedDevices: []string{"phone"}, Entitlements: map[string]any{"application-identifier": "TEAM.example.app", "get-task-allow": true}, ExpirationDate: now.Add(time.Hour)}
}

func TestNoEarlyDeviceAccess(t *testing.T) {
	if err := (Manager{}).process(t.TempDir(), state{Expiry: time.Now().Add(4 * 24 * time.Hour)}, "run"); err != nil {
		t.Fatal(err)
	}
}

func TestInstallRetryAndExternalUpdate(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	app := device.Installation{BundleIdentifier: "example.app", BundleVersion: "1", URL: "file:///old/", BuiltByDeveloper: true}
	s := state{"phone", app, now.Add(time.Hour)}
	if err := save(dir, s); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Current.app", "Pending.app"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
		data, err := plist.Marshal(signing.Info{CFBundleIdentifier: "example.app", CFBundleVersion: "1", CFBundleExecutable: "Example"}, plist.XMLFormat)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, name, "Info.plist"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	var m Manager

	attempts := 0
	m.Run = func(tool string, args ...string) ([]byte, error) {
		switch tool {
		case "codesign":
			return []byte("Identifier=example.app\nTeamIdentifier=TEAM\n"), nil
		case "security":
			p := sample(now)
			if args[len(args)-1] == filepath.Join(dir, "Pending.app", signing.Embedded) {
				p.ExpirationDate = now.Add(7 * 24 * time.Hour)
			}
			return plist.Marshal(p, plist.XMLFormat)
		case "xcrun":
			if args[2] == "install" {
				attempts++
				if attempts == 1 {
					return nil, errors.New("phone offline")
				}
				app.URL = "file:///new/"
				return nil, nil
			}
			return json.Marshal(map[string]any{"result": map[string]any{"apps": []device.Installation{app}}})
		}
		t.Fatalf("unexpected tool %s", tool)
		return nil, nil
	}
	app.URL = "file:///external/"
	if m.process(dir, s, "run") == nil || attempts != 0 {
		t.Fatal("overwrote an external install")
	}
	app.URL = s.Installed.URL
	if m.process(dir, s, "run") == nil || attempts != 1 {
		t.Fatal("missed offline failure")
	}
	if got, e := load(dir); e != nil || got != s {
		t.Fatal("advanced state on failure")
	}
	if e := m.process(dir, s, "run"); e != nil {
		t.Fatal(e)
	}
	got, e := load(dir)
	if e != nil || got.Installed != app || !got.Expiry.Equal(now.Add(7*24*time.Hour)) || attempts != 2 {
		t.Fatalf("wrong state after retry: %+v", got)
	}
	if e = m.process(dir, got, "run"); e != nil || attempts != 2 {
		t.Fatal("unexpected repeated installation")
	}
}
