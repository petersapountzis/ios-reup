package main

import (
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"howett.net/plist"
)

func TestInstallRetryAndExternalUpdate(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	app := installation{"example.app", "1", "file:///old/", true}
	s := state{"phone", app, now.Add(time.Hour)}
	if err := save(dir, s); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Current.app", "Pending.app"} {
		if err := os.Mkdir(join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
		data, err := plist.Marshal(info{"example.app", "1", "Example"}, plist.XMLFormat)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(join(dir, name, "Info.plist"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	saved := command
	t.Cleanup(func() { command = saved })
	attempts := 0
	command = func(tool string, args ...string) ([]byte, error) {
		switch tool {
		case "codesign":
			return []byte("Identifier=example.app\nTeamIdentifier=TEAM\n"), nil
		case "security":
			p := sample(now)
			if args[len(args)-1] == join(dir, "Pending.app", embedded) {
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
			return json.Marshal(map[string]any{"result": map[string]any{"apps": []installation{app}}})
		}
		t.Fatalf("unexpected tool %s", tool)
		return nil, nil
	}
	app.URL = "file:///external/"
	if process(dir, s, "run") == nil || attempts != 0 {
		t.Fatal("overwrote an external install")
	}
	app.URL = s.Installed.URL
	if process(dir, s, "run") == nil || attempts != 1 {
		t.Fatal("missed offline failure")
	}
	if got, e := load(dir); e != nil || got != s {
		t.Fatal("advanced state on failure")
	}
	if e := process(dir, s, "run"); e != nil {
		t.Fatal(e)
	}
	got, e := load(dir)
	if e != nil || got.Installed != app || !got.Expiry.Equal(now.Add(7*24*time.Hour)) || attempts != 2 {
		t.Fatalf("wrong state after retry: %+v", got)
	}
	if e = process(dir, got, "run"); e != nil || attempts != 2 {
		t.Fatal("unexpected repeated installation")
	}
}
