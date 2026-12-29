package provisioning

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/petersapountzis/ios-reup/internal/signing"
	"github.com/petersapountzis/ios-reup/internal/tool"
)

// Only identifiers validated during inspection enter the empty project.
func project(ts []signing.Target) string {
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
func Restore(cache, hold string) error {
	entries, err := os.ReadDir(hold)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, f := range entries {
		src, dst := filepath.Join(hold, f.Name()), filepath.Join(cache, f.Name())
		if err = os.Link(src, dst); err != nil && !os.IsExist(err) {
			return err
		}
		if err = os.Remove(src); err != nil {
			return err
		}
	}
	return os.Remove(hold)
}

func Generate(run tool.Runner, cache, hold, work, device string, ts []signing.Target) (err error) {
	proj := filepath.Join(work, "Profiles.xcodeproj")
	if err = os.Mkdir(proj, 0700); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(proj, "project.pbxproj"), []byte(project(ts)), 0600); err != nil {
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
		if e := Restore(cache, hold); e != nil {
			err = fmt.Errorf("restore cached profiles from %s: %w", hold, e)
		}
	}()
	for _, f := range files {
		if !f.Type().IsRegular() || !strings.HasSuffix(f.Name(), ".mobileprovision") {
			continue
		}
		path := filepath.Join(cache, f.Name())
		p, e := signing.ReadProfile(run, path)
		if e != nil {
			continue
		}
		for _, t := range ts {
			if p.Matches(t.Profile.TeamIdentifier[0], t.Info.CFBundleIdentifier, device) {
				if err = os.Rename(path, filepath.Join(hold, f.Name())); err != nil {
					return err
				}
				break
			}
		}
	}
	_, err = run("xcodebuild", "-quiet", "-project", proj, "-alltargets", "-configuration", "Release", "-sdk", "iphoneos", "-allowProvisioningUpdates", "SYMROOT="+filepath.Join(work, "products"), "OBJROOT="+filepath.Join(work, "objects"), "build")
	// Remove only cache additions byte-identical to this empty project's output.
	for n := range ts {
		path := filepath.Join(work, "products", "Release-iphoneos", fmt.Sprintf("Target%d.app", n), signing.Embedded)
		p, e := signing.ReadProfile(run, path)
		if e != nil || !signing.ValidID(p.UUID) {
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
		added := filepath.Join(cache, name)
		b, e := os.ReadFile(added)
		if e == nil && bytes.Equal(a, b) {
			if e = os.Remove(added); e != nil {
				return e
			}
		}
	}
	return err
}
