package main

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"

	"howett.net/plist"
)

var join = filepath.Join
var validID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]*(\.[a-zA-Z0-9-]+)*$`)

var command = runTool

func runTool(tool string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	binary := "/usr/bin/" + tool
	if tool == "launchctl" {
		binary = "/bin/launchctl"
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(string(b))
		}
		if len(msg) > 600 {
			msg = msg[len(msg)-600:]
		}
		return nil, fmt.Errorf("%s: %w %s", tool, err, msg)
	}
	if tool == "codesign" && len(args) > 0 && args[0] == "-dv" {
		return stderr.Bytes(), nil
	}
	return b, nil
}

type profile struct {
	UUID                  string
	TeamIdentifier        []string
	DeveloperCertificates [][]byte
	ProvisionedDevices    []string
	Entitlements          map[string]any
	ExpirationDate        time.Time
}
type info struct{ CFBundleIdentifier, CFBundleVersion, CFBundleExecutable string }
type target struct {
	Rel     string
	Info    info
	Profile profile
}

const embedded = "embedded.mobileprovision"

func readProfile(path string) (profile, error) {
	var p profile
	data, err := command("security", "cms", "-D", "-i", path)
	if err == nil {
		_, err = plist.Unmarshal(data, &p)
	}
	return p, err
}
func (p profile) allows(device string) bool {
	for _, s := range p.ProvisionedDevices {
		if s == device {
			return true
		}
	}
	return false
}
func (p profile) matches(team, id, device string) bool {
	return len(p.TeamIdentifier) == 1 && p.TeamIdentifier[0] == team &&
		p.Entitlements["application-identifier"] == team+"."+id &&
		p.Entitlements["get-task-allow"] == true && p.allows(device)
}
func inspect(app, device string) ([]target, error) {
	if _, err := command("codesign", "--verify", "--strict", "--deep", app); err != nil {
		return nil, err
	}
	var result []target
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
		b, e := os.ReadFile(join(path, "Info.plist"))
		if e != nil {
			return e
		}
		var i info
		if _, e = plist.Unmarshal(b, &i); e != nil {
			return e
		}
		id := i.CFBundleIdentifier
		if !validID.MatchString(id) || seen[id] || i.CFBundleVersion == "" || i.CFBundleExecutable == "" || filepath.Base(i.CFBundleExecutable) != i.CFBundleExecutable {
			return fmt.Errorf("invalid or duplicate target %q", id)
		}
		seen[id] = true
		p, e := readProfile(join(path, embedded))
		if e != nil {
			return e
		}
		if team == "" && len(p.TeamIdentifier) == 1 {
			team = p.TeamIdentifier[0]
		}
		if !validID.MatchString(team) || !p.matches(team, id, device) || len(p.DeveloperCertificates) != 1 {
			return fmt.Errorf("%s needs an exact development profile for this device and one signing certificate", id)
		}
		signature, e := command("codesign", "-dv", path)
		if e != nil {
			return e
		}
		details := "\n" + string(signature) + "\n"
		if !strings.Contains(details, "\nTeamIdentifier="+team+"\n") || !strings.Contains(details, "\nIdentifier="+id+"\n") {
			return fmt.Errorf("signing identity mismatch for %s", id)
		}
		rel, _ := filepath.Rel(app, path)
		result = append(result, target{rel, i, p})
		return nil
	})
	if err == nil && len(result) == 0 {
		err = fmt.Errorf("no app found")
	}
	return result, err
}

func digest(path, scratch string) ([32]byte, error) {
	var result [32]byte
	if _, err := command("ditto", path, scratch); err != nil {
		return result, err
	}
	if _, err := command("codesign", "--remove-signature", scratch); err != nil {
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

func compatible(old, p profile, device string, now time.Time) bool {
	return len(old.DeveloperCertificates) == 1 && reflect.DeepEqual(old.DeveloperCertificates, p.DeveloperCertificates) &&
		reflect.DeepEqual(old.TeamIdentifier, p.TeamIdentifier) && reflect.DeepEqual(old.Entitlements, p.Entitlements) &&
		p.allows(device) && p.ExpirationDate.After(old.ExpirationDate) && p.ExpirationDate.After(now)
}

func resign(work, src, dst, device string, targets []target) error {
	if _, err := command("ditto", src, dst); err != nil {
		return err
	}
	for n := len(targets) - 1; n >= 0; n-- {
		t := targets[n]
		old, next := join(src, t.Rel), join(dst, t.Rel)
		path := join(work, "products", "Release-iphoneos", fmt.Sprintf("Target%d.app", n), embedded)
		p, err := readProfile(path)
		if err != nil {
			return err
		}
		if !compatible(t.Profile, p, device, time.Now()) {
			return fmt.Errorf("%s: incompatible or stale replacement profile", t.Info.CFBundleIdentifier)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err = os.WriteFile(join(next, embedded), b, 0600); err != nil {
			return err
		}
		// codesign selects a Keychain identity by certificate fingerprint.
		fingerprint := fmt.Sprintf("%x", sha1.Sum(p.DeveloperCertificates[0]))
		if _, err = command("codesign", "--force", "--sign", fingerprint, "--timestamp=none", "--preserve-metadata=identifier,entitlements,flags,requirements", "--generate-entitlement-der", next); err != nil {
			return err
		}
		a, err := command("codesign", "-d", "--entitlements", "-", old)
		if err != nil {
			return err
		}
		b, err = command("codesign", "-d", "--entitlements", "-", next)
		if err != nil {
			return err
		}
		if len(a) == 0 || !bytes.Equal(a, b) {
			return fmt.Errorf("signed entitlements changed for %s", t.Info.CFBundleIdentifier)
		}
		exe := t.Info.CFBundleExecutable
		h, err := digest(join(old, exe), join(work, fmt.Sprintf("before%d", n)))
		if err != nil {
			return err
		}
		k, err := digest(join(next, exe), join(work, fmt.Sprintf("after%d", n)))
		if err != nil {
			return err
		}
		if h != k {
			return fmt.Errorf("%s executable changed", exe)
		}
	}
	return nil
}
