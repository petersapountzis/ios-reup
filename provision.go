package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"time"
)

// Only identifiers validated during inspection enter the empty project.
func project(ts []target) string {
	var refs, objects strings.Builder
	for n, t := range ts {
		fmt.Fprintf(&refs, "T%d,", n)
		fmt.Fprintf(&objects, `
 T%[1]d = {isa = PBXNativeTarget; name = Target%[1]d; productType = "com.apple.product-type.application"; buildConfigurationList = L%[1]d; buildPhases = (); dependencies = ();};
 L%[1]d = {isa = XCConfigurationList; buildConfigurations = (C%[1]d); defaultConfigurationName = Release;};
 C%[1]d = {isa = XCBuildConfiguration; name = Release; buildSettings = {PRODUCT_BUNDLE_IDENTIFIER = "%[2]s";};};
`, n, t.Info.CFBundleIdentifier)
	}
	return fmt.Sprintf(`// !$*UTF8*$!
{archiveVersion = 1; classes = {}; objectVersion = 56; objects = {
 A = {isa = PBXProject; buildConfigurationList = B; compatibilityVersion = "Xcode 14.0"; mainGroup = C; targets = (%s);};
 B = {isa = XCConfigurationList; buildConfigurations = (F); defaultConfigurationName = Release;};
 C = {isa = PBXGroup; children = (); sourceTree = "<group>";};
 F = {isa = XCBuildConfiguration; name = Release; buildSettings = {SDKROOT = iphoneos; PRODUCT_NAME = "$(TARGET_NAME)"; IPHONEOS_DEPLOYMENT_TARGET = 17.0; GENERATE_INFOPLIST_FILE = YES; CODE_SIGN_STYLE = Automatic; DEVELOPMENT_TEAM = "%s";};};
 %s
}; rootObject = A;}`, refs.String(), ts[0].Profile.TeamIdentifier[0], objects.String())
}

// On interruption keep displaced profiles outside the disposable workspace.
// Never overwrite a file another Xcode process has created.
func restore(cache, hold string) error {
	entries, err := os.ReadDir(hold)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, f := range entries {
		src, dst := join(hold, f.Name()), join(cache, f.Name())
		if err = os.Link(src, dst); err != nil && !os.IsExist(err) {
			return err
		}
		if err = os.Remove(src); err != nil {
			return err
		}
	}
	return os.Remove(hold)
}

func provision(work, device string, ts []target) (err error) {
	proj := join(work, "Profiles.xcodeproj")
	if err = os.Mkdir(proj, 0700); err != nil {
		return err
	}
	if err = os.WriteFile(join(proj, "project.pbxproj"), []byte(project(ts)), 0600); err != nil {
		return err
	}
	files, err := os.ReadDir(cache)
	if err != nil {
		return err
	}
	existing := map[string]bool{}
	for _, f := range files {
		existing[f.Name()] = true
	}
	if err = os.Mkdir(hold, 0700); err != nil {
		return err
	}
	defer func() {
		if e := restore(cache, hold); e != nil {
			err = fmt.Errorf("restore cached profiles from %s: %w", hold, e)
		}
	}()
	for _, f := range files {
		if !f.Type().IsRegular() || !strings.HasSuffix(f.Name(), ".mobileprovision") {
			continue
		}
		path := join(cache, f.Name())
		p, e := readProfile(path)
		if e != nil {
			continue
		}
		for _, t := range ts {
			if p.matches(t.Profile.TeamIdentifier[0], t.Info.CFBundleIdentifier, device) {
				if err = os.Rename(path, join(hold, f.Name())); err != nil {
					return err
				}
				break
			}
		}
	}
	_, err = command("xcodebuild", "-quiet", "-project", proj, "-alltargets", "-configuration", "Release", "-sdk", "iphoneos", "-allowProvisioningUpdates", "SYMROOT="+join(work, "products"), "OBJROOT="+join(work, "objects"), "build")
	// Remove only cache additions byte-identical to this empty project's output.
	for n := range ts {
		path := join(work, "products", "Release-iphoneos", fmt.Sprintf("Target%d.app", n), embedded)
		p, e := readProfile(path)
		if e != nil || !validID.MatchString(p.UUID) {
			continue
		}
		name := strings.ToLower(p.UUID) + ".mobileprovision"
		if existing[name] {
			continue
		}
		a, e := os.ReadFile(path)
		if e != nil {
			continue
		}
		added := join(cache, name)
		b, e := os.ReadFile(added)
		if e == nil && bytes.Equal(a, b) {
			if e = os.Remove(added); e != nil {
				return e
			}
		}
	}
	return err
}

func earliest(ts []target) time.Time {
	expiry := ts[0].Profile.ExpirationDate
	for _, t := range ts[1:] {
		if t.Profile.ExpirationDate.Before(expiry) {
			expiry = t.Profile.ExpirationDate
		}
	}
	return expiry
}

func prepare(dir, device string, ts []target) (time.Time, error) {
	var zero time.Time
	work, err := os.MkdirTemp(dir, "work-")
	if err != nil {
		return zero, err
	}
	defer os.RemoveAll(work)
	if err = provision(work, device, ts); err != nil {
		return zero, err
	}
	dst := join(work, "Candidate.app")
	if err = resign(work, join(dir, "Current.app"), dst, device, ts); err != nil {
		return zero, err
	}
	next, err := inspect(dst, device)
	if err != nil {
		return zero, err
	}
	if len(ts) != len(next) {
		return zero, fmt.Errorf("target count changed")
	}
	for i, t := range ts {
		if next[i].Info != t.Info || next[i].Rel != t.Rel || !compatible(t.Profile, next[i].Profile, device, time.Now()) {
			return zero, fmt.Errorf("verification failed for %s", t.Info.CFBundleIdentifier)
		}
	}
	return earliest(next), os.Rename(dst, join(dir, "Pending.app"))
}
