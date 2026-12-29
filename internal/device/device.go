package device

import (
	"encoding/json"
	"fmt"

	"github.com/petersapountzis/ios-reup/internal/signing"
	"github.com/petersapountzis/ios-reup/internal/tool"
)

type Installation struct {
	BundleIdentifier, BundleVersion, URL string
	BuiltByDeveloper                     bool
}

func Lookup(run tool.Runner, device string, i signing.Info) (Installation, error) {
	var result struct{ Result struct{ Apps []Installation } }
	b, err := run("xcrun", "devicectl", "device", "info", "apps", "--timeout", "20", "--device", device, "--filter", "bundleIdentifier == '"+i.CFBundleIdentifier+"'", "--json-output", "-", "--quiet")
	if err != nil {
		return Installation{}, err
	}
	if err = json.Unmarshal(b, &result); err != nil {
		return Installation{}, err
	}
	if len(result.Result.Apps) != 1 {
		return Installation{}, fmt.Errorf("expected one installed development app for %s", i.CFBundleIdentifier)
	}
	a := result.Result.Apps[0]
	if a.BundleIdentifier != i.CFBundleIdentifier || a.BundleVersion != i.CFBundleVersion || a.URL == "" || !a.BuiltByDeveloper {
		return Installation{}, fmt.Errorf("installed app does not match this build")
	}
	return a, nil
}

func Install(run tool.Runner, device, path string) error {
	_, err := run("xcrun", "devicectl", "device", "install", "app", "--device", device, "--timeout", "120", path)
	return err
}
