# ios-reup

Automatically renew your own development-signed iPhone apps from a Mac. Give it
the signed app you installed once. A per-user launchd job checks expiry hourly,
asks Xcode for fresh profiles, re-signs a copy and installs it over Wi-Fi or USB.
Your app's source checkout and build tools can stay offline.

Experimental. Tested on Apple Silicon with Xcode 27.3 and an iPhone app with one
WidgetKit extension. The signing and wireless update workflow was demonstrated
on a physical device. The Go scheduler's due-install path has simulated coverage.
Keep a current app-data backup. An in-place update can interrupt a running app.

## Quick start

For agent-assisted setup, follow [AGENTS.md](AGENTS.md) to check prerequisites,
enroll the installed build and verify the first scheduled check.

Use a Mac with full Xcode selected, a signed-in developer account, a working
development identity in the login Keychain and a paired iPhone with Developer
Mode enabled. Install your app once with Xcode. Enable wireless connectivity
and confirm the device appears when disconnected from USB.

Build with Go 1.23 or later. Task is optional.

```sh
go build -trimpath -o bin/ios-reup ./cmd/ios-reup
xcrun devicectl list devices
bin/ios-reup add "/path/to/Your.app" DEVICE_UDID
bin/ios-reup check
bin/ios-reup enable
bin/ios-reup status
```

Use the exact trusted device build you installed. The phone exposes a bundle ID,
build number and installation URL. Those cannot prove that a local binary is the
same one. The local copy supplies the expiration dates. Never enroll an untrusted
download. Repeat add for each app or phone. Enabling the agent authorizes
automatic in-place installs for all enrolled apps, including later additions.
The agent copies the executable into Application Support. Run enable again after
upgrading the tool.

## When will it run?

The agent checks at login and 17 minutes past each hour. It starts trying when
the earliest profile has 72 hours left, including app extensions. This is day
four of a seven-day profile. Checks outside that window skip Xcode and the phone.
Leave the Mac signed in and awake with internet access and the paired phone
reachable during that window. A guest network or VPN may isolate devices. One
short session each week can miss the deadline. USB works as a fallback.

A failed phone query or install is retried on the next check. A verified pending
copy can be reused. The phone may need unlocking, and Xcode may require renewed
account access. Check the log for persistent failures. The agent does not launch
apps or bypass device locks. If signing expires, try a run with the phone unlocked
and connected. If needed use Xcode for a normal in-place update and re-enroll.

| Command | Purpose |
| --- | --- |
| `status` | Show agent state, local enrollment keys and deadlines |
| `check` | Inspect signatures and check the paired phone without installing |
| `prepare` | Rehearse profile issuance and signing now without installing. Uses Xcode and temporarily moves matching profiles |
| `run` | Run the due-only check immediately, including installation when due |
| `disable` | Unload and remove the login job, keeping enrolled copies |
| `forget KEY` | Delete one local enrollment and its copies. Leaves the phone untouched |

After a manual deployment the installation URL or build number will normally
change. Automatic installation stops to avoid rolling back the new build.
Use forget with the key printed by status, then add the new signed artifact.
The same recovery applies if installation succeeds but connectivity drops before
confirmation. Preserve the correct signed copy before forgetting the enrollment.

## What gets signed?

1. Verify the signed .app and its .appex targets. Check the exact team, IDs,
   device and development profiles. Use the earliest expiry.
2. Generate an empty Xcode project with one source-free target per identifier.
   Temporarily move matching profiles from Xcode's UserData cache into a private
   holding directory. This prevents reuse of valid but nearly expired profiles.
   Xcode handles account access using automatic signing. Avoid simultaneous
   Xcode signing operations for the same apps. The tool restores displaced
   profiles on return and checks for interrupted operations on the next invocation.
3. Require a later expiry for every target, matching profile entitlements, the
   same certificate and device eligibility. Sign extensions first. Compare
   signed entitlements and SHA-256 digests of signature-stripped executable copies.
4. Recheck the installed app before calling devicectl. Advance the local record
   only after observing a new installation URL. No uninstall is performed.

Currently limited to development profiles with one certificate and exact App
IDs, no symlinks or nested .app bundles. Empty targets cannot reproduce every
capability. Entitlement changes stop the update. The tool cannot renew an expired
signing identity, restore Keychain entries or guarantee your app's data migrations.
[Apple's Personal Team limits](https://developer.apple.com/help/account/basics/about-your-developer-account/)
and [Xcode provisioning behavior](https://developer.apple.com/help/account/provisioning-profiles/edit-download-or-delete-profiles/)
still apply.

## Storage and privacy

The local account owns all state under
`~/Library/Application Support/ios-reup/`. This contains device identifiers,
signed apps and logs. Keep it private. No Apple ID password is collected by
ios-reup. It uses Apple's installed tools and services. The agent is
`~/Library/LaunchAgents/local.ios-reup.hourly.plist`.

Temporary projects, signing scratch files and intermediates are removed after use.
The app directory retains a current copy, one previous generation after a renewal,
and potentially one pending update. These are app binaries, not backups of phone
data. Logs rotate at 256 KiB with one prior file. The tool never clears shared
DerivedData. Xcode can maintain its own caches.

```sh
tail -n 20 "$HOME/Library/Application Support/ios-reup/agent.log"
```

## Development

`task build` builds the CLI. `task test` runs Go tests and vet. Tests use
synthetic profiles and a simulated installation, with no Apple account or
physical phone required.

MIT licensed.
