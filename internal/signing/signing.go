package signing

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/petersapountzis/ios-reup/internal/tool"
	"howett.net/plist"
)

var validID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]*(\.[a-zA-Z0-9-]+)*$`)

func ValidID(id string) bool { return validID.MatchString(id) }

type Profile struct {
	UUID                  string
	TeamIdentifier        []string
	DeveloperCertificates [][]byte
	ProvisionedDevices    []string
	Entitlements          map[string]any
	ExpirationDate        time.Time
}

type Info struct{ CFBundleIdentifier, CFBundleVersion, CFBundleExecutable string }

type Target struct {
	Rel     string
	Info    Info
	Profile Profile
}

const Embedded = "embedded.mobileprovision"

func ReadProfile(run tool.Runner, path string) (Profile, error) {
	var p Profile
	data, err := run("security", "cms", "-D", "-i", path)
	if err == nil {
		_, err = plist.Unmarshal(data, &p)
	}
	return p, err
}

func (p Profile) allows(device string) bool {
	for _, s := range p.ProvisionedDevices {
		if s == device {
			return true
		}
	}
	return false
}

func (p Profile) Matches(team, id, device string) bool {
	return len(p.TeamIdentifier) == 1 && p.TeamIdentifier[0] == team &&
		p.Entitlements["application-identifier"] == team+"."+id &&
		p.Entitlements["get-task-allow"] == true && p.allows(device)
}

func Inspect(run tool.Runner, app, device string) ([]Target, error) {
	if _, err := run("codesign", "--verify", "--strict", "--deep", app); err != nil {
		return nil, err
	}
	var result []Target
	seen := map[string]bool{}
	team := ""
	err := filepath.WalkDir(app, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlinks unsupported: %s", path)
		}
		if !d.IsDir() {
			return nil
		}
		if path != app && strings.HasSuffix(path, ".app") {
			return fmt.Errorf("nested apps unsupported")
		}
		if path != app && !strings.HasSuffix(path, ".appex") {
			return nil
		}
		b, e := os.ReadFile(filepath.Join(path, "Info.plist"))
		if e != nil {
			return e
		}
		var i Info
		if _, e = plist.Unmarshal(b, &i); e != nil {
			return e
		}
		id := i.CFBundleIdentifier
		if !ValidID(id) || seen[id] || i.CFBundleVersion == "" || i.CFBundleExecutable == "" || filepath.Base(i.CFBundleExecutable) != i.CFBundleExecutable {
			return fmt.Errorf("invalid or duplicate target %q", id)
		}
		seen[id] = true
		p, e := ReadProfile(run, filepath.Join(path, Embedded))
		if e != nil {
			return e
		}
		if team == "" && len(p.TeamIdentifier) == 1 {
			team = p.TeamIdentifier[0]
		}
		if !ValidID(team) || !p.Matches(team, id, device) || len(p.DeveloperCertificates) != 1 {
			return fmt.Errorf("%s needs an exact development profile for this device and one signing certificate", id)
		}
		signature, e := run("codesign", "-dv", path)
		if e != nil {
			return e
		}
		details := "\n" + string(signature) + "\n"
		if !strings.Contains(details, "\nTeamIdentifier="+team+"\n") || !strings.Contains(details, "\nIdentifier="+id+"\n") {
			return fmt.Errorf("signing identity mismatch for %s", id)
		}
		rel, _ := filepath.Rel(app, path)
		result = append(result, Target{rel, i, p})
		return nil
	})
	if err == nil && len(result) == 0 {
		err = fmt.Errorf("no app found")
	}
	return result, err
}

func digest(run tool.Runner, path, scratch string) ([32]byte, error) {
	var result [32]byte
	if _, err := run("ditto", path, scratch); err != nil {
		return result, err
	}
	if _, err := run("codesign", "--remove-signature", scratch); err != nil {
		return result, err
	}
	f, err := os.Open(scratch)
	if err != nil {
		return result, err
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	copy(result[:], h.Sum(nil))
	return result, err
}

func Compatible(old, p Profile, device string, now time.Time) bool {
	return len(old.DeveloperCertificates) == 1 && reflect.DeepEqual(old.DeveloperCertificates, p.DeveloperCertificates) &&
		reflect.DeepEqual(old.TeamIdentifier, p.TeamIdentifier) && reflect.DeepEqual(old.Entitlements, p.Entitlements) &&
		p.allows(device) && p.ExpirationDate.After(old.ExpirationDate) && p.ExpirationDate.After(now)
}

func Resign(run tool.Runner, work, src, dst, device string, targets []Target) error {
	if _, err := run("ditto", src, dst); err != nil {
		return err
	}
	for n := len(targets) - 1; n >= 0; n-- {
		t := targets[n]
		old, next := filepath.Join(src, t.Rel), filepath.Join(dst, t.Rel)
		path := filepath.Join(work, "products", "Release-iphoneos", fmt.Sprintf("Target%d.app", n), Embedded)
		p, err := ReadProfile(run, path)
		if err != nil {
			return err
		}
		if !Compatible(t.Profile, p, device, time.Now()) {
			return fmt.Errorf("%s: incompatible or stale replacement profile", t.Info.CFBundleIdentifier)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(next, Embedded), b, 0600); err != nil {
			return err
		}
		// codesign selects a Keychain identity by certificate fingerprint.
		fingerprint := fmt.Sprintf("%x", sha1.Sum(p.DeveloperCertificates[0]))
		if _, err = run("codesign", "--force", "--sign", fingerprint, "--timestamp=none", "--preserve-metadata=identifier,entitlements,flags,requirements", "--generate-entitlement-der", next); err != nil {
			return err
		}
		a, err := run("codesign", "-d", "--entitlements", "-", old)
		if err != nil {
			return err
		}
		b, err = run("codesign", "-d", "--entitlements", "-", next)
		if err != nil {
			return err
		}
		if len(a) == 0 || !bytes.Equal(a, b) {
			return fmt.Errorf("signed entitlements changed for %s", t.Info.CFBundleIdentifier)
		}
		exe := t.Info.CFBundleExecutable
		h, err := digest(run, filepath.Join(old, exe), filepath.Join(work, fmt.Sprintf("before%d", n)))
		if err != nil {
			return err
		}
		k, err := digest(run, filepath.Join(next, exe), filepath.Join(work, fmt.Sprintf("after%d", n)))
		if err != nil {
			return err
		}
		if h != k {
			return fmt.Errorf("%s executable changed", exe)
		}
	}
	return nil
}

func Earliest(ts []Target) time.Time {
	expiry := ts[0].Profile.ExpirationDate
	for _, t := range ts[1:] {
		if t.Profile.ExpirationDate.Before(expiry) {
			expiry = t.Profile.ExpirationDate
		}
	}
	return expiry
}
