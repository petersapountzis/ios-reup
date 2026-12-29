// ios-reup runs on macOS under the signed-in developer's account.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const window = 72 * time.Hour

var root, cache, hold string

type installation struct {
	BundleIdentifier, BundleVersion, URL string
	BuiltByDeveloper                     bool
}
type state struct {
	Device    string
	Installed installation
	Expiry    time.Time
}

func lookup(device string, i info) (installation, error) {
	var result struct{ Result struct{ Apps []installation } }
	b, err := command("xcrun", "devicectl", "device", "info", "apps", "--timeout", "20", "--device", device, "--filter", "bundleIdentifier == '"+i.CFBundleIdentifier+"'", "--json-output", "-", "--quiet")
	if err != nil {
		return installation{}, err
	}
	if err = json.Unmarshal(b, &result); err != nil {
		return installation{}, err
	}
	if len(result.Result.Apps) != 1 {
		return installation{}, fmt.Errorf("expected one installed development app for %s", i.CFBundleIdentifier)
	}
	a := result.Result.Apps[0]
	if a.BundleIdentifier != i.CFBundleIdentifier || a.BundleVersion != i.CFBundleVersion || a.URL == "" || !a.BuiltByDeveloper {
		return installation{}, fmt.Errorf("installed app does not match this build")
	}
	return a, nil
}
func save(dir string, s state) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := join(dir, "state.tmp")
	if err = os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, join(dir, "state.json"))
}
func load(dir string) (state, error) {
	var s state
	b, err := os.ReadFile(join(dir, "state.json"))
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	return s, err
}
func enroll(path, device string) error {
	if !validID.MatchString(device) {
		return fmt.Errorf("supply the physical device UDID")
	}
	src, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if !strings.HasSuffix(src, ".app") {
		return fmt.Errorf("expected a signed .app directory")
	}
	dir, err := os.MkdirTemp(root, "enroll-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	dst := join(dir, "Current.app")
	if _, err = command("ditto", src, dst); err != nil {
		return err
	}
	ts, err := inspect(dst, device)
	if err != nil {
		return err
	}
	app, err := lookup(device, ts[0].Info)
	if err != nil {
		return err
	}
	key := app.BundleIdentifier + "_" + device
	if err = save(dir, state{device, app, earliest(ts)}); err != nil {
		return err
	}
	dest := join(root, "apps", key)
	if _, err = os.Stat(dest); err == nil {
		return fmt.Errorf("already enrolled, use forget %s before adding a replacement", key)
	}
	if err = os.Rename(dir, dest); err != nil {
		return err
	}
	fmt.Printf("Enrolled %s (%d targets)\n", app.BundleIdentifier, len(ts))
	return nil
}

func unchanged(s state, i info) error {
	current, err := lookup(s.Device, i)
	if err != nil {
		return err
	}
	if current != s.Installed {
		return fmt.Errorf("installation changed outside ios-reup; enroll the latest build before continuing")
	}
	return nil
}

func process(dir string, s state, mode string) error {
	due := !s.Expiry.After(time.Now().Add(window))
	fmt.Printf("%s expires %s, renewal starts %s\n", filepath.Base(dir), s.Expiry.Local().Format(time.RFC3339), s.Expiry.Add(-window).Local().Format(time.RFC3339))
	if mode == "status" || (mode == "run" && !due) {
		return nil
	}
	current := join(dir, "Current.app")
	ts, err := inspect(current, s.Device)
	if err != nil {
		return err
	}
	i := ts[0].Info
	if i.CFBundleIdentifier != s.Installed.BundleIdentifier || i.CFBundleVersion != s.Installed.BundleVersion || !earliest(ts).Equal(s.Expiry) {
		return fmt.Errorf("local baseline changed; re-enroll")
	}
	if mode != "prepare" {
		if err = unchanged(s, i); err != nil {
			return err
		}
	}
	if mode == "check" {
		fmt.Println("Signed targets verified and paired phone reachable")
		return nil
	}
	pending := join(dir, "Pending.app")
	if _, err = os.Stat(pending); os.IsNotExist(err) {
		if mode == "prepare" {
			defer os.RemoveAll(pending)
		}
		expiry, e := prepare(dir, s.Device, ts)
		if e != nil {
			return e
		}
		fmt.Println("Verified replacement through", expiry.UTC())
	}
	next, err := inspect(pending, s.Device)
	if err != nil {
		return err
	}
	if len(ts) != len(next) {
		return fmt.Errorf("pending target count changed")
	}
	expiry := earliest(next)
	if !expiry.After(time.Now().Add(window)) {
		if err = os.RemoveAll(pending); err != nil {
			return err
		}
		return fmt.Errorf("stale pending copy discarded; retry on next run")
	}
	for n, t := range ts {
		if t.Info != next[n].Info || t.Rel != next[n].Rel || !compatible(t.Profile, next[n].Profile, s.Device, time.Now()) {
			return fmt.Errorf("pending copy differs from enrolled build")
		}
	}
	if mode == "prepare" {
		fmt.Println("Verified without installation")
		return nil
	}
	if err = unchanged(s, i); err != nil {
		return err
	}
	if _, err = command("xcrun", "devicectl", "device", "install", "app", "--device", s.Device, "--timeout", "120", pending); err != nil {
		return err
	}
	installed, err := lookup(s.Device, i)
	if err != nil {
		return fmt.Errorf("install returned success, verify phone before re-enrolling: %w", err)
	}
	if installed.URL == s.Installed.URL {
		return fmt.Errorf("could not confirm a new installation URL")
	}
	previous := join(dir, "Previous.app")
	if err = os.RemoveAll(previous); err != nil {
		return err
	}
	if err = os.Rename(current, previous); err != nil {
		return err
	}
	if err = os.Rename(pending, current); err != nil {
		return err
	}
	if err = save(dir, state{s.Device, installed, expiry}); err != nil {
		return err
	}
	fmt.Println("Installed and confirmed", i.CFBundleIdentifier, "through", expiry.UTC())
	return nil
}
func each(mode string) error {
	entries, err := os.ReadDir(join(root, "apps"))
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		fmt.Println("No enrolled apps")
	}
	var failures []error
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := join(root, "apps", e.Name())
		// Serialized access means any workspace still present was interrupted.
		if mode == "run" {
			children, readErr := os.ReadDir(dir)
			if readErr != nil {
				failures = append(failures, readErr)
				continue
			}
			for _, child := range children {
				if child.IsDir() && strings.HasPrefix(child.Name(), "work-") {
					if cleanupErr := os.RemoveAll(join(dir, child.Name())); cleanupErr != nil {
						failures = append(failures, cleanupErr)
					}
				}
			}
		}
		s, err := load(dir)
		if err == nil {
			err = process(dir, s, mode)
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", e.Name(), err))
		}
	}
	return errors.Join(failures...)
}

const usage = `ios-reup add PATH.app DEVICE_UDID   enroll exact installed build
         status                     show renewal windows
         check                      verify signatures and query phone
         prepare                    request and verify profiles without installing
         run                        renew due apps only
         enable | disable           manage hourly login agent
         forget KEY                 remove local enrollment only`

func cli(args []string) error {
	if len(args) == 0 || args[0] == "--help" {
		fmt.Println(usage)
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	root = join(home, "Library", "Application Support", "ios-reup")
	cache = join(home, "Library", "Developer", "Xcode", "UserData", "Provisioning Profiles")
	hold = join(root, "held-profiles")
	if err = os.MkdirAll(join(root, "apps"), 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(join(root, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	flags := syscall.LOCK_EX | syscall.LOCK_NB
	if args[0] == "tick" {
		flags = syscall.LOCK_EX
	}
	if syscall.Flock(int(lock.Fd()), flags) != nil {
		return fmt.Errorf("another ios-reup operation is active")
	}
	if err = restore(cache, hold); err != nil {
		return err
	}
	if len(args) == 3 && args[0] == "add" {
		return enroll(args[1], args[2])
	}
	if len(args) == 2 && args[0] == "forget" {
		key := args[1]
		if filepath.Base(key) != key || !strings.Contains(key, "_") {
			return fmt.Errorf("expected enrollment key from status")
		}
		dir := join(root, "apps", key)
		if _, err = load(dir); err != nil {
			return err
		}
		return os.RemoveAll(dir)
	}
	if len(args) != 1 {
		return errors.New(usage)
	}
	switch args[0] {
	case "status":
		service := fmt.Sprintf("gui/%d/%s", os.Getuid(), label)
		_, e := command("launchctl", "print", service)
		fmt.Println("Hourly agent loaded:", e == nil)
		return each("status")
	case "check", "prepare", "run":
		return each(args[0])
	case "enable", "disable":
		return agent(home, args[0] == "enable")
	case "tick":
		return tick()
	}
	return errors.New(usage)
}
func main() {
	syscall.Umask(0077)
	if err := cli(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
