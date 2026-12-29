# Installing and operating ios-reup

Use these steps when asked to set up automatic renewal on a Mac. Run commands
as the logged-in developer in their GUI session. Never use sudo. The CLI runs
once for setup. macOS runs subsequent checks without an open terminal or Xcode window.

## 1. Check the Mac and the target

If a checkout is missing, clone it once. Otherwise use the existing checkout
and preserve any uncommitted work.

```sh
git clone https://github.com/petersapountzis/ios-reup.git
cd ios-reup
```

Run the following from the repository root.

```sh
go version
xcode-select -p
xcodebuild -version
xcrun --find devicectl
security find-identity -v -p codesigning
xcrun devicectl list devices
```

- Use Go 1.23 or newer and full Xcode. If only Command Line Tools are
  selected, have the user select full Xcode in Xcode Settings → Locations.
- Use the intended physical iPhone's **UDID**. Ignore simulators. If the
  phone is missing, pair over USB, trust the Mac, enable Developer Mode and
  confirm it remains reachable after disconnecting the cable.
- The developer must be signed into Xcode with a valid Apple Development
  signing identity and private key in the login Keychain. Leave Apple account
  prompts and device passcodes to the user. Never collect credentials.
- Keep device identifiers, account details, logs, profiles and .app files out
  of commits and public reports.

## 2. Build and inspect existing state

```sh
go test ./...
go vet ./...
go build -trimpath -o bin/ios-reup ./cmd/ios-reup
bin/ios-reup status
```

With go-task installed, `task test` and `task build` run the same checks and build.
If the requested bundle ID and device already appear, skip enrollment. If the
agent is already loaded and no upgrade was requested, skip enable as well.
`No enrolled apps` means there is nothing to renew even if the agent is loaded.

## 3. Enroll a new app only if needed

Find the exact trusted development-signed .app installed on the phone, usually
under Build/Products/Release-iphoneos or Debug-iphoneos in the app's DerivedData.
If no app is installed yet, use its normal Xcode deployment workflow first.
A simulator build, .ipa, .xcodeproj or source directory cannot be enrolled.
If the exact build is uncertain, ask which artifact was installed. Matching
bundle ID and build number alone cannot prove identical code.

Replace both placeholders before running these commands.

```sh
APP="/absolute/path/to/Example.app"
UDID="physical-device-UDID"
codesign --verify --deep --strict "$APP"
plutil -extract CFBundleIdentifier raw "$APP/Info.plist"
bin/ios-reup add "$APP" "$UDID"
```

Add copies the app into private local storage and queries the installed build.
An enabled agent automatically covers new enrollments. Keep a current app-data
backup before allowing automatic updates. The signed copy contains no phone data.

## 4. Verify and enable

```sh
bin/ios-reup check
```

Expect signature verification and phone reachability for every enrollment.
If offline, unlock the phone and try USB. Resolve any build mismatch before
enabling. Do not use `run` as a diagnostic. It can install due apps.

When automatic updates are requested, run the following once. Repeat on
upgrade to refresh the agent's separate executable. Enabling starts a check
immediately and can install any due enrollment.

```sh
bin/ios-reup enable
```

Verify both the login job and the enrolled app. Allow a few seconds for the
first check to finish, longer if renewal is due.

```sh
bin/ios-reup status
launchctl print "gui/$(id -u)/local.ios-reup.hourly" | grep -E 'runs =|last exit code|Minute'
tail -n 10 "$HOME/Library/Application Support/ios-reup/agent.log"
```

Success means the agent is loaded, the expected enrollment has a deadline,
and the latest completed check exited 0 with `Check complete`. The agent
normally exits between runs. It checks at login and 17 minutes past each hour.
Report the local renewal window and expiry. A successful check before the
72-hour window does not establish that a scheduled installation has occurred.

## Recovery and maintenance

- `bin/ios-reup disable` stops the login job and retains enrollments.
- `bin/ios-reup prepare` requests profiles and tests signing for all enrolled
  apps without installing. It temporarily moves matching cached profiles.
  Use only for a requested signing rehearsal and avoid concurrent Xcode builds.
- If a manual deployment changed the phone's installation, keep the new
  signed artifact outside ios-reup storage. For a requested replacement, use
  `bin/ios-reup forget "KEY"` with the exact key from status, then repeat add
  and check. Forget deletes local copies for that key. Never uninstall the
  phone app, revoke certificates or clear the entire Xcode profile cache.
- If a device cannot be reached, the hourly job retries. Leave the Mac
  signed in and awake with internet access and the phone reachable by Wi-Fi
  or USB during the renewal window. See [README.md](README.md) for limitations.
