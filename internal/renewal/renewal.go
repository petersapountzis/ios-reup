package renewal

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/petersapountzis/ios-reup/internal/device"
	"github.com/petersapountzis/ios-reup/internal/provisioning"
	"github.com/petersapountzis/ios-reup/internal/signing"
	"github.com/petersapountzis/ios-reup/internal/tool"
)

const window = 72 * time.Hour

type Manager struct {
	Root, Cache, Hold string
	Run               tool.Runner
}

type state struct {
	Device    string
	Installed device.Installation
	Expiry    time.Time
}

func save(dir string, s state) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "state.tmp")
	if err = os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "state.json"))
}

func load(dir string) (state, error) {
	var s state
	b, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err == nil {
		err = json.Unmarshal(b, &s)
	}
	return s, err
}

func (m Manager) Enroll(path, udid string) error {
	if !signing.ValidID(udid) {
		return fmt.Errorf("supply the physical device UDID")
	}
	src, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if !strings.HasSuffix(src, ".app") {
		return fmt.Errorf("expected a signed .app directory")
	}
	dir, err := os.MkdirTemp(m.Root, "enroll-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	dst := filepath.Join(dir, "Current.app")
	if _, err = m.Run("ditto", src, dst); err != nil {
		return err
	}
	ts, err := signing.Inspect(m.Run, dst, udid)
	if err != nil {
		return err
	}
	app, err := device.Lookup(m.Run, udid, ts[0].Info)
	if err != nil {
		return err
	}
	key := app.BundleIdentifier + "_" + udid
	if err = save(dir, state{udid, app, signing.Earliest(ts)}); err != nil {
		return err
	}
	dest := filepath.Join(m.Root, "apps", key)
	if _, err = os.Stat(dest); err == nil {
		return fmt.Errorf("already enrolled, use forget %s before adding a replacement", key)
	}
	if err = os.Rename(dir, dest); err != nil {
		return err
	}
	fmt.Printf("Enrolled %s (%d targets)\n", app.BundleIdentifier, len(ts))
	return nil
}

func (m Manager) unchanged(s state, i signing.Info) error {
	current, err := device.Lookup(m.Run, s.Device, i)
	if err != nil {
		return err
	}
	if current != s.Installed {
		return fmt.Errorf("installation changed outside ios-reup; enroll the latest build before continuing")
	}
	return nil
}

func (m Manager) process(dir string, s state, mode string) error {
	due := !s.Expiry.After(time.Now().Add(window))
	fmt.Printf("%s expires %s, renewal starts %s\n", filepath.Base(dir), s.Expiry.Local().Format(time.RFC3339), s.Expiry.Add(-window).Local().Format(time.RFC3339))
	if mode == "status" || (mode == "run" && !due) {
		return nil
	}
	current := filepath.Join(dir, "Current.app")
	ts, err := signing.Inspect(m.Run, current, s.Device)
	if err != nil {
		return err
	}
	i := ts[0].Info
	if i.CFBundleIdentifier != s.Installed.BundleIdentifier || i.CFBundleVersion != s.Installed.BundleVersion || !signing.Earliest(ts).Equal(s.Expiry) {
		return fmt.Errorf("local baseline changed; re-enroll")
	}
	if mode != "prepare" {
		if err = m.unchanged(s, i); err != nil {
			return err
		}
	}
	if mode == "check" {
		fmt.Println("Signed targets verified and paired phone reachable")
		return nil
	}
	pending := filepath.Join(dir, "Pending.app")
	if _, err = os.Stat(pending); os.IsNotExist(err) {
		if mode == "prepare" {
			defer os.RemoveAll(pending)
		}
		expiry, e := m.prepare(dir, s.Device, ts)
		if e != nil {
			return e
		}
		fmt.Println("Verified replacement through", expiry.UTC())
	}
	next, err := signing.Inspect(m.Run, pending, s.Device)
	if err != nil {
		return err
	}
	if len(ts) != len(next) {
		return fmt.Errorf("pending target count changed")
	}
	expiry := signing.Earliest(next)
	if !expiry.After(time.Now().Add(window)) {
		if err = os.RemoveAll(pending); err != nil {
			return err
		}
		return fmt.Errorf("stale pending copy discarded; retry on next run")
	}
	for n, t := range ts {
		if t.Info != next[n].Info || t.Rel != next[n].Rel || !signing.Compatible(t.Profile, next[n].Profile, s.Device, time.Now()) {
			return fmt.Errorf("pending copy differs from enrolled build")
		}
	}
	if mode == "prepare" {
		fmt.Println("Verified without installation")
		return nil
	}
	if err = m.unchanged(s, i); err != nil {
		return err
	}
	if err = device.Install(m.Run, s.Device, pending); err != nil {
		return err
	}
	installed, err := device.Lookup(m.Run, s.Device, i)
	if err != nil {
		return fmt.Errorf("install returned success, verify phone before re-enrolling: %w", err)
	}
	if installed.URL == s.Installed.URL {
		return fmt.Errorf("could not confirm a new installation URL")
	}
	previous := filepath.Join(dir, "Previous.app")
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

func (m Manager) Each(mode string) error {
	entries, err := os.ReadDir(filepath.Join(m.Root, "apps"))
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
		dir := filepath.Join(m.Root, "apps", e.Name())
		// Serialized access means any workspace still present was interrupted.
		if mode == "run" {
			children, readErr := os.ReadDir(dir)
			if readErr != nil {
				failures = append(failures, readErr)
				continue
			}
			for _, child := range children {
				if child.IsDir() && strings.HasPrefix(child.Name(), "work-") {
					if cleanupErr := os.RemoveAll(filepath.Join(dir, child.Name())); cleanupErr != nil {
						failures = append(failures, cleanupErr)
					}
				}
			}
		}
		s, err := load(dir)
		if err == nil {
			err = m.process(dir, s, mode)
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", e.Name(), err))
		}
	}
	return errors.Join(failures...)
}

func (m Manager) prepare(dir, udid string, ts []signing.Target) (time.Time, error) {
	var zero time.Time
	work, err := os.MkdirTemp(dir, "work-")
	if err != nil {
		return zero, err
	}
	defer os.RemoveAll(work)
	if err = provisioning.Generate(m.Run, m.Cache, m.Hold, work, udid, ts); err != nil {
		return zero, err
	}
	dst := filepath.Join(work, "Candidate.app")
	if err = signing.Resign(m.Run, work, filepath.Join(dir, "Current.app"), dst, udid, ts); err != nil {
		return zero, err
	}
	next, err := signing.Inspect(m.Run, dst, udid)
	if err != nil {
		return zero, err
	}
	if len(ts) != len(next) {
		return zero, fmt.Errorf("target count changed")
	}
	for i, t := range ts {
		if next[i].Info != t.Info || next[i].Rel != t.Rel || !signing.Compatible(t.Profile, next[i].Profile, udid, time.Now()) {
			return zero, fmt.Errorf("verification failed for %s", t.Info.CFBundleIdentifier)
		}
	}
	return signing.Earliest(next), os.Rename(dst, filepath.Join(dir, "Pending.app"))
}

func (m Manager) Forget(key string) error {
	if filepath.Base(key) != key || !strings.Contains(key, "_") {
		return fmt.Errorf("expected enrollment key from status")
	}
	dir := filepath.Join(m.Root, "apps", key)
	if _, err := load(dir); err != nil {
		return err
	}
	return os.RemoveAll(dir)
}
